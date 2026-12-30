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
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

// ca returns the certificate of a TLS test server as PEM.
func ca(srv *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

// settings are OIDC settings of the UI for the provider.
func (p *fakeIDP) settings() *idev1alpha1.OIDCSettings {
	s := &idev1alpha1.OIDCSettings{Enabled: true, Issuer: p.srv.URL, ClientID: idpClientID, DisplayName: "From the UI",
		GroupsClaim: "groups"}
	if p.srv.Certificate() != nil {
		s.CACertificate = ca(p.srv)
	}
	return s
}

// setOIDC saves OIDC settings as the settings API does, nil to go back to the Helm values.
func (e *env) setOIDC(set *idev1alpha1.OIDCSettings, secret string) {
	e.t.Helper()
	_, ps, err := e.store.Settings(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	if ps == nil {
		ps = &idev1alpha1.PlatformSettings{Name: idev1alpha1.PlatformSettingsName}
	}
	if secret != "" {
		if set.ClientSecretRef, err = e.store.CreateOIDCClientSecret(e.t.Context(), secret); err != nil {
			e.t.Fatal(err)
		}
	}
	ps.Spec.OIDC = set
	if err := e.store.SaveSettings(e.t.Context(), ps); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) get(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return e.serve(e.appRequest(http.MethodGet, path, nil, "", cookies...))
}

// TestOIDCFromTheUI_FP17_F_01_F_07: settings of the UI win over Helm, reach every replica without a
// restart, and go away with a reset.
func TestOIDCFromTheUI_FP17_F_01_F_07(t *testing.T) {
	idp := startFakeIDP(t, httptest.NewTLSServer)
	helm := &OIDCConfig{Issuer: "https://helm.test", ClientID: "helm", DisplayName: "From Helm"}
	e := newEnv(t, helm, oidcUser("dave", idp.srv.URL, "dave-sub"))
	other := newReplica(t, helm, e.c)
	check := func(want string) {
		t.Helper()
		for _, replica := range []*env{e, other} {
			got := decode[ConfigResponse](t, replica.get("/api/auth/config"))
			if got.OIDCName != want || got.OIDC != (want != "") {
				t.Errorf("config = %+v, want %q", got, want)
			}
		}
	}
	check("From Helm")
	e.setOIDC(idp.settings(), idpClientSecret)
	check("From the UI")
	for _, replica := range []*env{e, other} {
		rec := idp.signIn(replica, idp.claims("dave-sub", nil), "/")
		if rec.Code != http.StatusFound || responseCookie(rec, CookieSession) == nil {
			t.Errorf("sign-in with the settings of the UI = %d %s", rec.Code, rec.Body)
		}
	}
	off := idp.settings()
	off.Enabled = false
	e.setOIDC(off, "")
	check("")
	for _, path := range []string{"/auth/oidc/login", "/auth/oidc/callback?state=x&code=x"} {
		if rec := other.get(path); rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s while OIDC is off = %d", path, rec.Code)
		}
	}
	e.setOIDC(nil, "")
	check("From Helm")
}

// TestOIDCNewClientSecret_FP17_F_05: a corrected client secret works at once.
func TestOIDCNewClientSecret_FP17_F_05(t *testing.T) {
	idp := newFakeIDP(t)
	e := newEnv(t, nil, oidcUser("dave", idp.srv.URL, "dave-sub"))
	e.setOIDC(idp.settings(), "wrong")
	if rec := idp.signIn(e, idp.claims("dave-sub", nil), "/"); rec.Code != http.StatusUnauthorized {
		t.Errorf("sign-in with a wrong client secret = %d", rec.Code)
	}
	e.setOIDC(idp.settings(), idpClientSecret)
	if rec := idp.signIn(e, idp.claims("dave-sub", nil), "/"); rec.Code != http.StatusFound {
		t.Errorf("sign-in with the new client secret = %d", rec.Code)
	}
}

// TestOIDCSessions_FP17_F_08: sessions, workspace cookies and callback tokens of OIDC users are
// valid only while OIDC is on with their issuer; local users are never affected.
func TestOIDCSessions_FP17_F_08(t *testing.T) {
	idp := newFakeIDP(t)
	dave := oidcUser("dave", idp.srv.URL, "dave-sub")
	dave.Spec.Role = idev1alpha1.RoleAdmin
	e := newEnv(t, nil, append(standardObjects(), dave)...)
	check := func(state string, valid bool) {
		t.Helper()
		for user, want := range map[string]bool{"dave": valid, "alice": true} {
			if got := e.get("/api/test", e.sessionCookie(user, testNow)).Code == http.StatusOK; got != want {
				t.Errorf("%s: session of %s valid = %v, want %v", state, user, got, want)
			}
			if got := authz(e, backendHost, "/", e.workspaceCookie(user, backendHost, testNow)).Code == http.StatusOK; got != want {
				t.Errorf("%s: workspace cookie of %s valid = %v, want %v", state, user, got, want)
			}
			token, err := e.svc.codec.Seal(PurposeCallback, callbackToken{User: user, Host: backendHost, IssuedAt: testNow.Unix()},
				testNow.Add(CallbackTTL))
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			e.svc.AuthzHandler().ServeHTTP(rec, callbackRequest(backendHost, token, "/"))
			if got := responseCookie(rec, CookieWorkspace) != nil; got != want {
				t.Errorf("%s: callback token of %s valid = %v, want %v", state, user, got, want)
			}
		}
	}
	check("never set", false)
	e.setOIDC(idp.settings(), idpClientSecret)
	check("on", true)
	client := idp.settings()
	client.ClientID = "other-client"
	e.setOIDC(client, "")
	check("other client", true)
	off := idp.settings()
	off.Enabled = false
	e.setOIDC(off, "")
	check("off", false)
	moved := idp.settings()
	moved.Issuer = "https://new-idp.test"
	e.setOIDC(moved, "")
	check("other issuer", false)
	e.setOIDC(idp.settings(), "")
	check("back again", true)
}

// TestOIDCChangeDuringSignIn_FP17_F_09: a sign-in or sign-up started for another provider or
// client is refused.
func TestOIDCChangeDuringSignIn_FP17_F_09(t *testing.T) {
	changes := map[string]struct {
		change func(*idev1alpha1.OIDCSettings)
		// signIn and signUp are the wanted statuses.
		signIn, signUp int
	}{
		"other name":   {func(s *idev1alpha1.OIDCSettings) { s.DisplayName = "Renamed" }, http.StatusFound, http.StatusOK},
		"other client": {func(s *idev1alpha1.OIDCSettings) { s.ClientID = "x" }, http.StatusBadRequest, http.StatusUnauthorized},
		"other issuer": {func(s *idev1alpha1.OIDCSettings) { s.Issuer = "https://x.test" }, http.StatusBadRequest, http.StatusUnauthorized},
		"off":          {func(s *idev1alpha1.OIDCSettings) { s.Enabled = false }, http.StatusNotFound, http.StatusUnauthorized},
	}
	for name, tt := range changes {
		t.Run(name, func(t *testing.T) {
			idp := newFakeIDP(t)
			e := newEnv(t, nil, oidcUser("dave", idp.srv.URL, "dave-sub"))
			e.setOIDC(idp.settings(), idpClientSecret)
			signUp := responseCookie(idp.signIn(e, idp.claims("new-sub", nil), "/"), CookieOnboarding)
			signIn := idp.callback(e, idp.claims("dave-sub", nil), "/")
			set := idp.settings()
			tt.change(set)
			e.setOIDC(set, idpClientSecret)

			rec := e.serve(signIn)
			if rec.Code != tt.signIn || (responseCookie(rec, CookieSession) != nil) != (tt.signIn == http.StatusFound) {
				t.Errorf("callback = %d, want %d", rec.Code, tt.signIn)
			}
			rec = e.serve(e.appRequest(http.MethodPost, "/api/onboarding", OnboardingRequest{Username: "newbie"}, "", signUp))
			if rec.Code != tt.signUp {
				t.Errorf("sign-up = %d, want %d: %s", rec.Code, tt.signUp, rec.Body)
			}
		})
	}
}

func TestOIDCScopes_FP17_F_03(t *testing.T) {
	for _, tt := range []struct {
		cfg  OIDCConfig
		want string
	}{
		{OIDCConfig{GroupsClaim: "groups"}, "openid email profile"},
		{OIDCConfig{GroupsClaim: "groups", AllowedGroups: []string{"dev"}}, "openid email profile groups"},
		{OIDCConfig{GroupsClaim: "realm_access.roles", AllowedGroups: []string{"dev"}}, "openid email profile"},
		{OIDCConfig{GroupsClaim: "https://corp.test/groups", AllowedGroups: []string{"dev"}}, "openid email profile"},
		{OIDCConfig{Scopes: []string{"email", "openid"}, GroupsClaim: "groups", AllowedGroups: []string{"dev"}}, "openid email"},
	} {
		if got := strings.Join(tt.cfg.scopes(), " "); got != tt.want {
			t.Errorf("scopes of %+v = %q, want %q", tt.cfg, got, tt.want)
		}
	}
}

func TestOIDCGroupsClaim_FP17_F_03(t *testing.T) {
	all := map[string]any{
		"groups":                   []any{"staff"},
		"realm_access":             map[string]any{"roles": []any{"dev"}},
		"https://corp.test/groups": []any{"admins"},
	}
	for name, want := range map[string][]string{
		"groups": {"staff"}, "realm_access.roles": {"dev"}, "https://corp.test/groups": {"admins"},
		"realm_access.other": nil, "groups.roles": nil, "missing": nil,
	} {
		if got := groups(claim(all, name)); !slices.Equal(got, want) {
			t.Errorf("groups of %q = %v, want %v", name, got, want)
		}
	}
}

func TestSameIssuer_FP17_F_08(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"https://idp.test", "https://idp.test", true},
		{"https://idp.test", "https://idp.test/", false},
		{"https://accounts.google.com", "accounts.google.com", true},
		{"https://idp.test", "", false},
	} {
		if got := SameIssuer(tt.a, tt.b); got != tt.want {
			t.Errorf("SameIssuer(%q, %q) = %v", tt.a, tt.b, got)
		}
	}
}

// TestDiscover_FP17_F_11_F_13 covers the test of a provider and its messages, which never quote the
// answer of the address.
func TestDiscover_FP17_F_11_F_13(t *testing.T) {
	const secretText = "internal-page-content"
	idp := startFakeIDP(t, httptest.NewTLSServer)
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	const doc = "/.well-known/openid-configuration"
	mux.HandleFunc("GET /missing"+doc, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, secretText, http.StatusNotFound)
	})
	mux.HandleFunc("GET /html"+doc, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>" + secretText)) //nolint:gosec // a constant
	})
	mux.HandleFunc("GET /long"+doc, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"` + strings.Repeat("a", 2*maxProviderBytes) + `"}`)) //nolint:gosec // a constant
	})
	mux.HandleFunc("GET /moved"+doc, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/html"+doc, http.StatusFound) //nolint:gosec // a test server
	})
	mux.HandleFunc("GET /other"+doc, func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"issuer": srv.URL + "/other/"})
	})
	mux.HandleFunc("GET /plain"+doc, func(w http.ResponseWriter, _ *http.Request) {
		//nolint:gosec // addresses, no credentials
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"issuer": srv.URL + "/plain", "jwks_uri": srv.URL,
			"authorization_endpoint": srv.URL, "token_endpoint": "http://token.test"})
	})
	down := httptest.NewTLSServer(mux)
	down.Close()

	got, err := Discover(t.Context(), idp.srv.URL, ca(idp.srv))
	if err != nil || got.Issuer != idp.srv.URL || got.Scopes == nil || got.PKCE == nil {
		t.Fatalf("Discover = %+v, %v", got, err)
	}
	for _, tt := range []struct{ issuer, ca, want string }{
		{idp.srv.URL, "", "for a private CA enter its CA certificate"},
		{idp.srv.URL, "no certificate", "holds no PEM certificate"},
		{srv.URL + "/missing", ca(srv), "(status 404)"},
		{srv.URL + "/html", ca(srv), "is no discovery document"},
		{srv.URL + "/long", ca(srv), "is no discovery document"},
		{srv.URL + "/moved", ca(srv), "without https"},
		{srv.URL + "/other", ca(srv), "including a final /"},
		{srv.URL + "/plain", ca(srv), "lacks the https addresses"},
		{down.URL, "", "cannot be reached"},
		{"https://idp.invalid", "", "cannot be found"},
	} {
		_, err := Discover(t.Context(), tt.issuer, tt.ca)
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), secretText) || len(err.Error()) > 1000 {
			t.Errorf("Discover(%s) = %v, want %q", tt.issuer, err, tt.want)
		}
	}
}
