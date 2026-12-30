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
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	idpClientID     = "ide-workspaces"
	idpClientSecret = "test-client-secret"
)

// fakeIDP is a minimal OpenID Connect provider: discovery, keys and a token endpoint that checks
// the client secret and PKCE. The test grants codes directly instead of a sign-in page.
type fakeIDP struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu     sync.Mutex
	grants map[string]idpGrant
}

type idpGrant struct {
	claims    map[string]any
	challenge string
}

var b64 = base64.RawURLEncoding

func newFakeIDP(t *testing.T) *fakeIDP { return startFakeIDP(t, httptest.NewServer) }

// startFakeIDP starts the provider with plain HTTP or, like real ones, with TLS.
func startFakeIDP(t *testing.T, start func(http.Handler) *httptest.Server) *fakeIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIDP{t: t, key: key, grants: map[string]idpGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/auth", "token_endpoint": p.srv.URL + "/token",
			"jwks_uri": p.srv.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64.EncodeToString(key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", p.handleToken)
	p.srv = start(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeIDP) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != idpClientID || secret != idpClientSecret {
		httpx.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	p.mu.Lock()
	g, ok := p.grants[r.PostForm.Get("code")]
	delete(p.grants, r.PostForm.Get("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || b64.EncodeToString(sum[:]) != g.challenge {
		httpx.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": "access", "token_type": "Bearer", "expires_in": 300, "id_token": p.sign(g.claims),
	})
}

func (p *fakeIDP) sign(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	payload, err := json.Marshal(claims)
	if err != nil {
		p.t.Fatal(err)
	}
	input := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		p.t.Fatal(err)
	}
	return input + "." + b64.EncodeToString(sig)
}

func (p *fakeIDP) config() *OIDCConfig {
	return &OIDCConfig{Issuer: p.srv.URL, ClientID: idpClientID, ClientSecret: idpClientSecret,
		DisplayName: "Test IdP", GroupsClaim: "groups"}
}

// claims returns ID token claims of subject; the ID token's own times use the real clock, which
// the verifier checks.
func (p *fakeIDP) claims(subject string, extra map[string]any) map[string]any {
	c := map[string]any{
		"iss": p.srv.URL, "aud": idpClientID, "sub": subject,
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(),
	}
	maps.Copy(c, extra)
	return c
}

// signIn runs the browser's side of an OIDC sign-in with the given ID token claims and returns the
// response of the callback. A nonce in claims replaces the one of the request.
func (p *fakeIDP) signIn(e *env, claims map[string]any, next string) *httptest.ResponseRecorder {
	p.t.Helper()
	return e.serve(p.callback(e, claims, next))
}

// callback starts a sign-in and returns the request that comes back from the provider.
func (p *fakeIDP) callback(e *env, claims map[string]any, next string) *http.Request {
	p.t.Helper()
	rec := e.serve(e.appRequest(http.MethodGet, "/auth/oidc/login?"+url.Values{"next": {next}}.Encode(), nil, ""))
	if rec.Code != http.StatusFound {
		p.t.Fatalf("login = %d: %s", rec.Code, rec.Body)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		p.t.Fatal(err)
	}
	q := loc.Query()
	if loc.Path != "/auth" || q.Get("client_id") != idpClientID || q.Get("code_challenge_method") != "S256" ||
		q.Get("redirect_uri") != "https://app."+testBase+"/auth/oidc/callback" || q.Get("nonce") == "" {
		p.t.Fatalf("authorization URL = %s", loc)
	}
	if _, ok := claims["nonce"]; !ok {
		claims["nonce"] = q.Get("nonce")
	}
	code, err := RandomString(12)
	if err != nil {
		p.t.Fatal(err)
	}
	p.mu.Lock()
	p.grants[code] = idpGrant{claims: claims, challenge: q.Get("code_challenge")}
	p.mu.Unlock()
	cb := url.Values{"code": {code}, "state": {q.Get("state")}}
	return e.appRequest(http.MethodGet, "/auth/oidc/callback?"+cb.Encode(), nil, "", responseCookie(rec, CookieOIDC))
}

func TestOIDCCallback_FP4_F_03(t *testing.T) {
	const next = "/workspaces"
	tests := []struct {
		name           string
		domains        []string
		groups         []string
		subject        string
		extra          map[string]any
		wantStatus     int
		wantLocation   string // "" for a page
		wantSession    bool
		wantOnboarding bool
	}{
		{name: "known user", subject: "dave-sub", wantStatus: http.StatusFound, wantLocation: next, wantSession: true},
		{name: "known user with a changed email", subject: "dave-sub", extra: map[string]any{"email": "new@else.test"},
			wantStatus: http.StatusFound, wantLocation: next, wantSession: true},
		// FP4-F-06: an email never links an identity.
		{name: "other subject with a known email", subject: "intruder",
			extra:      map[string]any{"email": "dave@example.test", "email_verified": true},
			wantStatus: http.StatusFound, wantLocation: "/onboarding", wantOnboarding: true},
		{name: "known user, disabled", subject: "erin-sub", wantStatus: http.StatusForbidden},
		{name: "new user, no restrictions", subject: "new", extra: map[string]any{"email": "new@anywhere.test"},
			wantStatus: http.StatusFound, wantLocation: "/onboarding", wantOnboarding: true},
		{name: "new user, verified email in allowed domain", domains: []string{"corp.test"}, subject: "new",
			extra:      map[string]any{"email": "New@Corp.test", "email_verified": true},
			wantStatus: http.StatusFound, wantLocation: "/onboarding", wantOnboarding: true},
		{name: "new user, email_verified as string", domains: []string{"corp.test"}, subject: "new",
			extra:      map[string]any{"email": "new@corp.test", "email_verified": "true"},
			wantStatus: http.StatusFound, wantLocation: "/onboarding", wantOnboarding: true},
		{name: "new user, unverified email in allowed domain", domains: []string{"corp.test"}, subject: "new",
			extra: map[string]any{"email": "new@corp.test", "email_verified": false}, wantStatus: http.StatusForbidden},
		{name: "new user, other domain", domains: []string{"corp.test"}, subject: "new",
			extra:      map[string]any{"email": "new@corp.test.evil.test", "email_verified": true},
			wantStatus: http.StatusForbidden},
		{name: "new user in allowed group", domains: []string{"corp.test"}, groups: []string{"developers"}, subject: "new",
			extra:      map[string]any{"email": "new@else.test", "groups": []string{"staff", "developers"}},
			wantStatus: http.StatusFound, wantLocation: "/onboarding", wantOnboarding: true},
		{name: "new user in other groups", groups: []string{"developers"}, subject: "new",
			extra: map[string]any{"groups": "staff"}, wantStatus: http.StatusForbidden},
		{name: "wrong nonce", subject: "dave-sub", extra: map[string]any{"nonce": "replayed"},
			wantStatus: http.StatusUnauthorized},
		{name: "wrong audience", subject: "dave-sub", extra: map[string]any{"aud": "other-client"},
			wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := newFakeIDP(t)
			cfg := idp.config()
			cfg.AllowedDomains, cfg.AllowedGroups = tt.domains, tt.groups
			e := newEnv(t, cfg, oidcUser("dave", idp.srv.URL, "dave-sub"), disabled(oidcUser("erin", idp.srv.URL, "erin-sub")))

			rec := idp.signIn(e, idp.claims(tt.subject, tt.extra), next)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if loc := rec.Header().Get("Location"); loc != tt.wantLocation {
				t.Errorf("Location = %q, want %q", loc, tt.wantLocation)
			}
			if got := responseCookie(rec, CookieSession) != nil; got != tt.wantSession {
				t.Errorf("session cookie set = %v, want %v", got, tt.wantSession)
			}
			if got := responseCookie(rec, CookieOnboarding) != nil; got != tt.wantOnboarding {
				t.Errorf("onboarding cookie set = %v, want %v", got, tt.wantOnboarding)
			}
			if c := responseCookie(rec, CookieOIDC); c == nil || c.MaxAge >= 0 {
				t.Errorf("the state cookie is not cleared: %+v", c)
			}
			if tt.wantSession {
				if u := e.user("dave"); u.Status.LastLogin == nil || u.Spec.Email != "dave@example.test" {
					t.Errorf("dave = %+v, want lastLogin set and the email unchanged", u)
				}
			}
		})
	}
}

func TestOIDCCallbackState_FP4_F_03(t *testing.T) {
	idp := newFakeIDP(t)
	e := newEnv(t, idp.config(), oidcUser("dave", idp.srv.URL, "dave-sub"))
	rec := e.serve(e.appRequest(http.MethodGet, "/auth/oidc/login", nil, ""))
	state := responseCookie(rec, CookieOIDC)
	loc, _ := url.Parse(rec.Header().Get("Location"))

	for name, req := range map[string]*http.Request{
		"no state cookie": e.appRequest(http.MethodGet, "/auth/oidc/callback?code=x&state="+loc.Query().Get("state"), nil, ""),
		"other state":     e.appRequest(http.MethodGet, "/auth/oidc/callback?code=x&state=forged", nil, "", state),
	} {
		if rec := e.serve(req); rec.Code != http.StatusBadRequest || responseCookie(rec, CookieSession) != nil {
			t.Errorf("%s = %d", name, rec.Code)
		}
	}
	e.now = e.now.Add(OIDCStateTTL + time.Second)
	req := e.appRequest(http.MethodGet, "/auth/oidc/callback?code=x&state="+loc.Query().Get("state"), nil, "", state)
	if rec := e.serve(req); rec.Code != http.StatusBadRequest {
		t.Errorf("expired state = %d", rec.Code)
	}
}

func TestOIDCProviderDown(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	e := newEnv(t, &OIDCConfig{Issuer: down.URL, ClientID: idpClientID})
	if rec := e.serve(e.appRequest(http.MethodGet, "/auth/oidc/login", nil, "")); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}

func TestOnboarding_FP4_F_04(t *testing.T) {
	const issuer = "https://idp.test"
	cookie := func(e *env, ob onboarding) *http.Cookie {
		v, err := e.svc.codec.Seal(PurposeOnboarding, ob, e.now.Add(OnboardingTTL))
		if err != nil {
			t.Fatal(err)
		}
		return requestCookie(CookieOnboarding, v)
	}
	newcomer := onboarding{Issuer: issuer, Subject: "new-sub", Email: "Alice.Smith@corp.test", DisplayName: "Alice Smith",
		Next: "/workspaces", Client: issuer + "\n" + idpClientID}
	cfg := &OIDCConfig{Issuer: issuer, ClientID: idpClientID}

	t.Run("proposal avoids taken names", func(t *testing.T) {
		e := newEnv(t, cfg, oidcUser("alicesmith", issuer, "other"))
		rec := e.serve(e.appRequest(http.MethodGet, "/api/onboarding", nil, "", cookie(e, newcomer)))
		got := decode[OnboardingResponse](t, rec)
		if rec.Code != http.StatusOK || got.ProposedUsername != "alicesmith2" || got.Email != newcomer.Email {
			t.Errorf("GET = %d %+v", rec.Code, got)
		}
		if rec := e.serve(e.appRequest(http.MethodGet, "/api/onboarding", nil, "")); rec.Code != http.StatusUnauthorized {
			t.Errorf("without cookie = %d", rec.Code)
		}
	})

	tests := []struct {
		name       string
		username   string
		origin     string
		expired    bool
		wantStatus int
		wantUser   string
	}{
		{name: "chosen username", username: "asmith", wantStatus: http.StatusOK, wantUser: "asmith"},
		{name: "taken username", username: "bob", wantStatus: http.StatusConflict},
		{name: "reserved username", username: "admin", wantStatus: http.StatusBadRequest},
		{name: "invalid username", username: "Alice-Smith", wantStatus: http.StatusBadRequest},
		{name: "foreign origin", username: "asmith", origin: "https://evil.test", wantStatus: http.StatusForbidden},
		{name: "expired sign-up", username: "asmith", expired: true, wantStatus: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, cfg, standardObjects()...)
			c := cookie(e, newcomer)
			if tt.expired {
				e.now = e.now.Add(OnboardingTTL + time.Second)
			}
			req := e.appRequest(http.MethodPost, "/api/onboarding", OnboardingRequest{Username: tt.username}, "", c)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := e.serve(req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantUser == "" {
				if _, err := e.store.UserByOIDC(t.Context(), issuer, "new-sub"); err != k8s.ErrNotFound {
					t.Errorf("a refused sign-up created a user: %v", err)
				}
				return
			}
			got := decode[OnboardingResult](t, rec)
			if got.Me.Username != tt.wantUser || got.Me.AuthType != "oidc" || got.Next != "/workspaces" {
				t.Errorf("result = %+v", got)
			}
			u := e.user(tt.wantUser)
			if u.Spec.Role != idev1alpha1.RoleUser || u.Spec.Auth.OIDC == nil || u.Spec.Auth.OIDC.Subject != "new-sub" ||
				u.Spec.Auth.OIDC.Issuer != issuer || u.Spec.Email != newcomer.Email {
				t.Errorf("created user = %+v", u.Spec)
			}
			if responseCookie(rec, CookieSession) == nil {
				t.Error("no session cookie")
			}
			if ob := responseCookie(rec, CookieOnboarding); ob == nil || ob.MaxAge >= 0 {
				t.Error("the onboarding cookie is not cleared")
			}
			// A double submit with another name signs in the user created first.
			again := e.serve(e.appRequest(http.MethodPost, "/api/onboarding", OnboardingRequest{Username: "other"}, "", c))
			if again.Code != http.StatusOK || decode[OnboardingResult](t, again).Me.Username != tt.wantUser {
				t.Errorf("double submit = %d %s", again.Code, again.Body)
			}
		})
	}
}

func TestOIDCSignUpFlow_FP4_F_04(t *testing.T) {
	idp := newFakeIDP(t)
	e := newEnv(t, idp.config())
	extra := map[string]any{"email": "frank@corp.test", "name": "Frank"}

	rec := idp.signIn(e, idp.claims("frank-sub", extra), "/")
	if rec.Header().Get("Location") != "/onboarding" {
		t.Fatalf("first sign-in = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = e.serve(e.appRequest(http.MethodPost, "/api/onboarding", OnboardingRequest{Username: "frank"}, "",
		responseCookie(rec, CookieOnboarding)))
	if rec.Code != http.StatusOK {
		t.Fatalf("onboarding = %d %s", rec.Code, rec.Body)
	}
	// The next sign-in skips the onboarding.
	rec = idp.signIn(e, idp.claims("frank-sub", extra), "/")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" || responseCookie(rec, CookieSession) == nil {
		t.Fatalf("second sign-in = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
