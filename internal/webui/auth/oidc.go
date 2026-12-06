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
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// OIDCConfig configures sign-in through an OpenID Connect provider (FP4-F-03).
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// DisplayName is the provider's name on the sign-in button.
	DisplayName string
	// GroupsClaim names the ID token claim with the user's groups, used for AllowedGroups.
	GroupsClaim string
	// AllowedDomains and AllowedGroups restrict self sign-up (FP4-F-05): a new user needs a
	// verified email in one of the domains or one of the groups; both empty allows everyone.
	AllowedDomains []string
	AllowedGroups  []string
	// HTTPClient talks to the provider, e.g. with an extra CA; nil uses the default client.
	HTTPClient *http.Client
}

// oidcClient discovers the provider lazily, so the web UI starts while the provider is down.
type oidcClient struct {
	cfg         OIDCConfig
	redirectURL string

	mu       sync.Mutex
	provider *oidc.Provider
}

func newOIDCClient(cfg OIDCConfig, baseDomain string) *oidcClient {
	return &oidcClient{cfg: cfg, redirectURL: schemeHTTPS + "://" + naming.AppHost(baseDomain) + "/auth/oidc/callback"}
}

func (c *oidcClient) context(ctx context.Context) context.Context {
	if c.cfg.HTTPClient != nil {
		return oidc.ClientContext(ctx, c.cfg.HTTPClient)
	}
	return ctx
}

// setup returns the OAuth2 configuration and the ID token verifier, discovering the provider on
// first use.
func (c *oidcClient) setup(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.provider == nil {
		p, err := oidc.NewProvider(c.context(ctx), c.cfg.Issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("discovering the OIDC provider %s: %w", c.cfg.Issuer, err)
		}
		c.provider = p
	}
	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	if c.cfg.GroupsClaim != "" && len(c.cfg.AllowedGroups) > 0 {
		scopes = append(scopes, c.cfg.GroupsClaim)
	}
	oauth := &oauth2.Config{
		ClientID: c.cfg.ClientID, ClientSecret: c.cfg.ClientSecret, RedirectURL: c.redirectURL,
		Endpoint: c.provider.Endpoint(), Scopes: scopes,
	}
	return oauth, c.provider.Verifier(&oidc.Config{ClientID: c.cfg.ClientID}), nil
}

// oidcState is kept in a short-lived cookie between the redirect to the provider and the callback.
type oidcState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Next     string `json:"next"`
}

// onboarding is kept in a cookie until a new OIDC user has picked a username (FP4-F-04).
type onboarding struct {
	Issuer      string `json:"iss"`
	Subject     string `json:"sub"`
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"name,omitempty"`
	Preferred   string `json:"pref,omitempty"`
	Next        string `json:"next"`
}

func (s *Service) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	next, err := ParseCallbackPath(r.URL.Query().Get("next"))
	if err != nil {
		next = "/"
	}
	oauth, _, err := s.oidc.setup(r.Context())
	if err != nil {
		s.log.Error("OIDC sign-in unavailable", "error", err)
		s.page(w, http.StatusBadGateway, "Sign-in unavailable", "The identity provider cannot be reached; try again later.")
		return
	}
	st := oidcState{Verifier: oauth2.GenerateVerifier(), Next: next}
	if st.State, err = RandomString(24); err == nil {
		st.Nonce, err = RandomString(24)
	}
	if err != nil {
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}
	value, err := s.codec.Seal(PurposeOIDCState, st, s.now().Add(OIDCStateTTL))
	if err != nil {
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}
	setCookie(w, CookieOIDC, value, OIDCStateTTL)
	http.Redirect(w, r, oauth.AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier)), http.StatusFound)
}

// idClaims are the ID token claims the web UI reads.
type idClaims struct {
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
	Name          string `json:"name"`
	Preferred     string `json:"preferred_username"`
}

func (s *Service) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var st oidcState
	c, err := r.Cookie(CookieOIDC)
	if err != nil || s.codec.Open(PurposeOIDCState, c.Value, s.now(), &st) != nil ||
		subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		s.page(w, http.StatusBadRequest, "Sign-in expired", "The sign-in took too long or was started elsewhere; please sign in again.")
		return
	}
	clearCookie(w, CookieOIDC)
	if e := q.Get("error"); e != "" {
		s.log.Info("OIDC provider refused the sign-in", "error", e)
		s.page(w, http.StatusUnauthorized, "Sign-in refused", "The identity provider did not sign you in.")
		return
	}
	ctx := s.oidc.context(r.Context())
	oauth, verifier, err := s.oidc.setup(ctx)
	if err != nil {
		s.log.Error("OIDC sign-in unavailable", "error", err)
		s.page(w, http.StatusBadGateway, "Sign-in unavailable", "The identity provider cannot be reached; try again later.")
		return
	}
	tok, err := oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		s.log.Warn("OIDC code exchange failed", "error", err)
		s.page(w, http.StatusUnauthorized, "Sign-in failed", "The sign-in could not be completed; please try again.")
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	idToken, err := verifier.Verify(ctx, rawID)
	if err != nil || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(st.Nonce)) != 1 {
		s.log.Warn("OIDC ID token rejected", "error", err)
		s.page(w, http.StatusUnauthorized, "Sign-in failed", "The identity provider's answer was not valid.")
		return
	}
	var claims idClaims
	var all map[string]any
	if err := idToken.Claims(&claims); err != nil || idToken.Claims(&all) != nil {
		s.page(w, http.StatusUnauthorized, "Sign-in failed", "The identity provider's answer was not valid.")
		return
	}

	// FP4-F-06: the identity is linked by issuer and subject only, never by email.
	user, err := s.store.UserByOIDC(r.Context(), idToken.Issuer, idToken.Subject)
	switch {
	case err == nil:
		s.finishOIDC(w, r, user, st.Next)
		return
	case !errors.Is(err, k8s.ErrNotFound):
		s.log.Error("Looking up an OIDC user", "error", err)
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}

	if !s.signUpAllowed(claims, all) {
		s.log.Info("OIDC self sign-up refused", "issuer", idToken.Issuer, "subject", idToken.Subject)
		s.page(w, http.StatusForbidden, "Sign-up not allowed",
			"Your account is not allowed to sign up here. Ask an admin for access.")
		return
	}
	value, err := s.codec.Seal(PurposeOnboarding, onboarding{
		Issuer: idToken.Issuer, Subject: idToken.Subject, Email: claims.Email,
		DisplayName: claims.Name, Preferred: claims.Preferred, Next: st.Next,
	}, s.now().Add(OnboardingTTL))
	if err != nil {
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}
	setCookie(w, CookieOnboarding, value, OnboardingTTL)
	http.Redirect(w, r, "/onboarding", http.StatusFound)
}

// finishOIDC signs in a known OIDC user.
func (s *Service) finishOIDC(w http.ResponseWriter, r *http.Request, user *idev1alpha1.WorkspaceUser, next string) {
	if user.Spec.Disabled {
		s.page(w, http.StatusForbidden, "User disabled", "This user is disabled; ask an admin.")
		return
	}
	if _, err := s.startSession(w, user); err != nil {
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}
	s.recordLogin(r, user)
	s.log.Info("Signed in", "user", user.Name, "method", "oidc")
	http.Redirect(w, r, next, http.StatusFound)
}

// signUpAllowed checks the self sign-up restriction (FP4-F-05): a verified email in an allowed
// domain, or membership in an allowed group. Without restrictions everyone may sign up.
func (s *Service) signUpAllowed(claims idClaims, all map[string]any) bool {
	cfg := s.oidc.cfg
	if len(cfg.AllowedDomains) == 0 && len(cfg.AllowedGroups) == 0 {
		return true
	}
	if verified(claims.EmailVerified) {
		if _, domain, ok := strings.Cut(strings.ToLower(claims.Email), "@"); ok && slices.Contains(cfg.AllowedDomains, domain) {
			return true
		}
	}
	for _, g := range groups(all[cfg.GroupsClaim]) {
		if slices.Contains(cfg.AllowedGroups, g) {
			return true
		}
	}
	return false
}

// verified reads email_verified, which some providers send as a string.
func verified(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	}
	return false
}

// groups reads a groups claim: a list of strings or a single string.
func groups(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, g := range v {
			if s, ok := g.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// OnboardingResponse is the body of GET /api/onboarding.
type OnboardingResponse struct {
	ProposedUsername string `json:"proposedUsername"`
	Email            string `json:"email,omitempty"`
	DisplayName      string `json:"displayName,omitempty"`
}

func (s *Service) onboardingState(r *http.Request) (onboarding, bool) {
	var ob onboarding
	c, err := r.Cookie(CookieOnboarding)
	if err != nil || s.codec.Open(PurposeOnboarding, c.Value, s.now(), &ob) != nil {
		return onboarding{}, false
	}
	return ob, true
}

func (s *Service) handleOnboardingInfo(w http.ResponseWriter, r *http.Request) {
	ob, ok := s.onboardingState(r)
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, httpx.CodeUnauthenticated, "the sign-up expired; sign in again")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, OnboardingResponse{
		ProposedUsername: s.proposeFreeUsername(r.Context(), ob), Email: ob.Email, DisplayName: ob.DisplayName,
	})
}

// proposeFreeUsername proposes a username from the email (or the preferred username) that is not
// taken yet, adding a digit if needed (FP4-F-04).
func (s *Service) proposeFreeUsername(ctx context.Context, ob onboarding) string {
	source := ob.Email
	if source == "" {
		source = ob.Preferred
	}
	base := naming.ProposeUsername(source)
	for i := 1; i < 10; i++ {
		candidate := base
		if i > 1 {
			candidate = base[:min(len(base), naming.MaxUsernameLength-1)] + strconv.Itoa(i)
		}
		if _, err := s.store.GetUser(ctx, candidate); errors.Is(err, k8s.ErrNotFound) {
			return candidate
		}
	}
	return base
}

// OnboardingRequest is the body of POST /api/onboarding.
type OnboardingRequest struct {
	Username string `json:"username"`
}

// OnboardingResult is the body of a successful POST /api/onboarding.
type OnboardingResult struct {
	Me   MeResponse `json:"me"`
	Next string     `json:"next"`
}

// handleOnboarding creates the WorkspaceUser of a new OIDC user with the chosen username
// (FP4-F-04); the username is immutable afterwards.
func (s *Service) handleOnboarding(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeCSRF, "the request comes from an unknown origin")
		return
	}
	ob, ok := s.onboardingState(r)
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, httpx.CodeUnauthenticated, "the sign-up expired; sign in again")
		return
	}
	var req OnboardingRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	if err := naming.ValidateNewUsername(req.Username); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, strings.TrimPrefix(err.Error(), naming.ErrInvalidName.Error()+": "))
		return
	}

	// A double submit or a second tab may have linked the identity already.
	user, err := s.store.UserByOIDC(r.Context(), ob.Issuer, ob.Subject)
	if errors.Is(err, k8s.ErrNotFound) {
		user = &idev1alpha1.WorkspaceUser{
			Name: req.Username,
			Spec: idev1alpha1.WorkspaceUserSpec{
				DisplayName: ob.DisplayName, Email: ob.Email, Role: idev1alpha1.RoleUser,
				Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthOIDC,
					OIDC: &idev1alpha1.OIDCAuth{Issuer: ob.Issuer, Subject: ob.Subject}},
			},
		}
		err = s.store.CreateUser(r.Context(), user)
		if apierrors.IsAlreadyExists(err) {
			httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the username "+req.Username+" is taken; choose another")
			return
		}
		if err == nil {
			s.log.Info("User signed up", "user", user.Name, "method", "oidc")
		}
	}
	if err != nil {
		s.internalError(w, "creating the user", err)
		return
	}
	if user.Spec.Disabled {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "this user is disabled; ask an admin")
		return
	}
	sess, err := s.startSession(w, user)
	if err != nil {
		s.internalError(w, "starting a session", err)
		return
	}
	clearCookie(w, CookieOnboarding)
	s.recordLogin(r, user)
	httpx.WriteJSON(w, http.StatusOK, OnboardingResult{Me: me(user, sess), Next: ob.Next})
}
