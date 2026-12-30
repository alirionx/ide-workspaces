/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Cookie names. The __Host- prefix makes browsers refuse a Domain attribute, so a cookie stays on
// the host that set it (ADR-0002, hard rule 6).
const (
	CookieSession    = "__Host-ide-session"
	CookieWorkspace  = "__Host-ide-workspace"
	CookieOIDC       = "__Host-ide-oidc"
	CookieOnboarding = "__Host-ide-onboarding"
)

// Lifetimes of sessions, cookies and tokens.
const (
	SessionTTL       = 12 * time.Hour
	WorkspaceTTL     = 12 * time.Hour
	CallbackTTL      = 60 * time.Second
	OIDCStateTTL     = 10 * time.Minute
	OnboardingTTL    = 15 * time.Minute
	csrfTokenBytes   = 24
	headerCSRF       = "X-CSRF-Token"
	callbackPath     = "/.ide-auth/callback"
	workspaceAuthURL = "/auth/workspace"
)

// Sign-in limits (FP4-F-14): attempts per client address, failures per username.
const (
	ipAttempts       = 20
	ipWindow         = time.Minute
	userFailures     = 10
	userWindow       = 15 * time.Minute
	limiterSweepTime = time.Hour
)

// Config configures the authentication of the web UI.
type Config struct {
	// BaseDomain of the app and workspace hosts.
	BaseDomain string
	// ExtraOrigins are accepted in the Origin header besides https://app.<base domain>, e.g. the
	// Vite dev server in development.
	ExtraOrigins []string
	// OIDC is the provider of the Helm values, nil without one (FP4-F-03); the settings of the UI
	// win over it (FP17-F-01).
	OIDC *OIDCConfig
}

// Session is the content of the app session cookie (FP4-F-08).
type Session struct {
	User     string `json:"u"`
	IssuedAt int64  `json:"iat"`
	CSRF     string `json:"csrf"`
}

// Service implements sign-in, sessions and workspace access.
type Service struct {
	cfg   Config
	store *k8s.Store
	codec *Codec
	log   *slog.Logger
	now   func() time.Time

	ipLimiter   *Limiter
	userLimiter *Limiter
	dummyHash   string

	// oidc is the provider that applies, built from oidcSettings, nil for the Helm values; read it
	// with currentOIDC.
	oidcMu       sync.Mutex
	oidc         *oidcClient
	oidcSettings *idev1alpha1.OIDCSettings
}

// NewService returns the authentication service.
func NewService(cfg Config, store *k8s.Store, codec *Codec, log *slog.Logger) (*Service, error) {
	dummy, err := RandomString(16)
	if err != nil {
		return nil, err
	}
	dummyHash, err := HashPassword(dummy)
	if err != nil {
		return nil, err
	}
	s := &Service{
		cfg: cfg, store: store, codec: codec, log: log, now: time.Now,
		ipLimiter:   NewLimiter(ipAttempts, ipWindow),
		userLimiter: NewLimiter(userFailures, userWindow),
		dummyHash:   dummyHash,
	}
	s.oidc = s.helmOIDC()
	return s, nil
}

// SetClock replaces the clock; for tests.
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// AppOrigin is the origin of the app.
func (s *Service) AppOrigin() string {
	return schemeHTTPS + "://" + naming.AppHost(s.cfg.BaseDomain)
}

// principalKey is the context key of the signed-in user.
type principalKey struct{}

// Principal is the signed-in user of a request.
type Principal struct {
	User    *idev1alpha1.WorkspaceUser
	Session Session
}

// PrincipalFrom returns the signed-in user of a request that passed RequireSession.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// WithPrincipal returns a context carrying p; for tests of handlers behind RequireSession.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// errNoSession covers every reason a session cookie is not accepted.
var errNoSession = errors.New("not signed in")

// sessionValid reports whether a session, cookie or callback token issued at iat is still valid
// for the user: the user is enabled, an OIDC user's provider is still in use (FP17-F-08), and the
// value was issued after sessionsValidAfter (FP4-F-11) and not before the user was created, so a
// value of a deleted user does not carry over to a new user of the same name (FP6-F-05).
func (s *Service) sessionValid(ctx context.Context, user *idev1alpha1.WorkspaceUser, iat int64) bool {
	if user.Spec.Disabled || iat < user.CreationTimestamp.Unix() || !s.providerAllows(ctx, user) {
		return false
	}
	sva := user.Status.SessionsValidAfter
	return sva == nil || iat >= sva.Unix()
}

// issuedAt returns the issue time of a new session, cookie or callback token: now, or the user's
// creation time or sessionsValidAfter if one of them lies ahead (clock skew to the API server;
// sessionsValidAfter is rounded up to the next second when set, see revokeSessions).
func (s *Service) issuedAt(user *idev1alpha1.WorkspaceUser) int64 {
	iat := max(s.now().Unix(), user.CreationTimestamp.Unix())
	if sva := user.Status.SessionsValidAfter; sva != nil && sva.Unix() > iat {
		iat = sva.Unix()
	}
	return iat
}

// session returns the valid session of a request with its user.
func (s *Service) session(r *http.Request) (Principal, error) {
	c, err := r.Cookie(CookieSession)
	if err != nil {
		return Principal{}, errNoSession
	}
	var sess Session
	if err := s.codec.Open(PurposeSession, c.Value, s.now(), &sess); err != nil {
		return Principal{}, errNoSession
	}
	user, err := s.store.GetUser(r.Context(), sess.User)
	if err != nil {
		if errors.Is(err, k8s.ErrNotFound) {
			return Principal{}, errNoSession
		}
		return Principal{}, err
	}
	if !s.sessionValid(r.Context(), user, sess.IssuedAt) {
		return Principal{}, errNoSession
	}
	return Principal{User: user, Session: sess}, nil
}

// startSession sets a new app session cookie for the user.
func (s *Service) startSession(w http.ResponseWriter, user *idev1alpha1.WorkspaceUser) (Session, error) {
	csrf, err := RandomString(csrfTokenBytes)
	if err != nil {
		return Session{}, err
	}
	sess := Session{User: user.Name, IssuedAt: s.issuedAt(user), CSRF: csrf}
	value, err := s.codec.Seal(PurposeSession, sess, s.now().Add(SessionTTL))
	if err != nil {
		return Session{}, err
	}
	setCookie(w, CookieSession, value, SessionTTL)
	return sess, nil
}

// RevokeSessions ends every session and workspace cookie of the user and applies mutate to the
// status in the same patch; for the user administration (FP4-F-11, FP4-F-12).
func (s *Service) RevokeSessions(ctx context.Context, user *idev1alpha1.WorkspaceUser, mutate func(*idev1alpha1.WorkspaceUserStatus)) error {
	return s.revokeSessions(ctx, user, mutate)
}

// revokeSessions sets sessionsValidAfter to the next full second, which ends every session and
// workspace cookie issued so far (FP4-F-11). Status timestamps have a resolution of one second;
// rounding up makes sure nothing issued within the current second survives, and issuedAt dates
// new sessions to that second.
func (s *Service) revokeSessions(ctx context.Context, user *idev1alpha1.WorkspaceUser, mutate func(*idev1alpha1.WorkspaceUserStatus)) error {
	validAfter := s.now().Truncate(time.Second).Add(time.Second)
	return s.store.PatchUserStatus(ctx, user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.SessionsValidAfter = k8s.Now(validAfter)
		if mutate != nil {
			mutate(st)
		}
	})
}

// RequireSession lets only requests with a valid session through. Writes also need the CSRF token
// of the session and an allowed Origin (NF-03). While a password change is due, only the paths in
// RequireImageMaintainer lets only admins and image maintainers through (FP11-F-01); it must
// run behind RequireSession.
func RequireImageMaintainer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFrom(r.Context())
		if !ok || (p.User.Spec.Role != idev1alpha1.RoleAdmin && p.User.Spec.Role != idev1alpha1.RoleImageMaintainer) {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "only admins and image maintainers may do this")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// passwordChangeAllowed are reachable (FP4-F-02).
func (s *Service) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.session(r)
		if err != nil {
			if !errors.Is(err, errNoSession) {
				s.log.Error("Reading the session's user", "error", err)
				httpx.WriteError(w, http.StatusInternalServerError, httpx.CodeInternal, "the session could not be checked")
				return
			}
			clearCookie(w, CookieSession)
			httpx.WriteError(w, http.StatusUnauthorized, httpx.CodeUnauthenticated, "not signed in")
			return
		}
		if !safeMethod(r.Method) {
			if !s.originAllowed(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get(headerCSRF)), []byte(p.Session.CSRF)) != 1 {
				httpx.WriteError(w, http.StatusForbidden, httpx.CodeCSRF, "the request lacks a valid CSRF token or origin; reload the page")
				return
			}
		}
		if p.User.Status.MustChangePassword && !slices.Contains(passwordChangeAllowed, r.URL.Path) {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodePasswordChangeRequired, "change your password first")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

// SessionValid reports whether the request's session is still valid, e.g. for a long-lived event
// stream that must end after "sign out everywhere" or disabling (FP5-F-10).
func (s *Service) SessionValid(r *http.Request) bool {
	_, ok := s.SessionPrincipal(r)
	return ok
}

// SessionPrincipal returns the signed-in user of a request as it is now, e.g. for an admin's event
// stream that must end when the user loses the admin role (FP8-F-02).
func (s *Service) SessionPrincipal(r *http.Request) (Principal, bool) {
	p, err := s.session(r)
	return p, err == nil
}

// RequireAdmin lets only admins through; it must run behind RequireSession.
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFrom(r.Context())
		if !ok || p.User.Spec.Role != idev1alpha1.RoleAdmin {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "only admins may do this")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// passwordChangeAllowed are the API paths a user who must change the password can still reach.
var passwordChangeAllowed = []string{"/api/me", "/api/auth/password", "/api/auth/logout", "/api/auth/logout-everywhere"}

// originAllowed checks the Origin header of a write: it must be the app's origin or an extra
// origin. Browsers send Origin with every cross-origin request and with same-origin writes.
func (s *Service) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin != "" && (origin == s.AppOrigin() || slices.Contains(s.cfg.ExtraOrigins, origin))
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// clientAddress returns the address sign-in limits count against: the last X-Forwarded-For entry,
// which the Gateway appends, or the peer address.
func clientAddress(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// setCookie sets a host-only __Host- cookie: Secure, HttpOnly, SameSite=Lax, Path=/ and never a
// Domain attribute (hard rule 6).
func setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: int(ttl.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
