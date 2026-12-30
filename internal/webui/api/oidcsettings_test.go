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

package api

import (
	"encoding/pem"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

const oidcTestPath = settingsPath + "/oidc/test"

// newProvider starts a provider with a discovery document and returns its issuer and CA.
func newProvider(t *testing.T) (issuer, ca string) {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth",
			"token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys", "scopes_supported": []string{"openid", "groups"},
			"code_challenge_methods_supported": []string{"S256"}})
	})
	return srv.URL, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

// oidcBody is the field oidc of a change with more or other fields.
func oidcBody(issuer, ca string, more map[string]any) map[string]any {
	oidc := map[string]any{"enabled": true, "issuer": issuer, "clientId": "ide", "caCertificate": ca}
	maps.Copy(oidc, more)
	return map[string]any{"oidc": oidc}
}

// clientSecrets returns the stored OIDC client secrets by the name of their Secret.
func (e *env) clientSecrets() map[string]string {
	e.t.Helper()
	list := &corev1.SecretList{}
	if err := e.store.Client.List(e.t.Context(), list, client.InNamespace(testSystemNS)); err != nil {
		e.t.Fatal(err)
	}
	secrets := map[string]string{}
	for i := range list.Items {
		if naming.IsOIDCClientSecret(list.Items[i].Name) {
			secrets[list.Items[i].Name] = string(list.Items[i].Data["client-secret"])
		}
	}
	return secrets
}

// wantSecret checks that value is the only stored client secret and the one in use; "" for none.
func (e *env) wantSecret(value string) {
	e.t.Helper()
	_, ps, err := e.store.Settings(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	secrets := e.clientSecrets()
	if value == "" {
		if len(secrets) != 0 {
			e.t.Errorf("%d client secrets are left", len(secrets))
		}
		return
	}
	if ref := ps.Spec.OIDC.ClientSecretRef; len(secrets) != 1 || ref == nil || secrets[ref.Name] != value {
		e.t.Errorf("client secrets = %v with the reference %v, want only %q", secrets, ref, value)
	}
}

// TestOIDCSettingsSecret_FP17_F_05_F_06 follows the client secret through changes: kept, replaced,
// asked for again with another issuer, and removed with a reset. It never appears in an answer or
// in the log.
func TestOIDCSettingsSecret_FP17_F_05_F_06(t *testing.T) {
	e := newSettingsEnv(t)
	issuer, ca := newProvider(t)
	other, otherCA := newProvider(t)

	// The secret of Helm belongs to another issuer.
	e.changeSettings("", http.StatusUnprocessableEntity, oidcBody(issuer, ca, nil))
	e.wantSecret("")
	got := e.changeSettings("", http.StatusOK, oidcBody(issuer, ca, map[string]any{"clientSecret": "first-secret"}))
	if o := got.OIDC; !o.Changed || !o.ClientSecretSet || o.Value.Issuer != issuer || o.Helm.Issuer != testOIDC.Issuer ||
		o.Value.DisplayName != defaultOIDCName || o.Value.GroupsClaim != defaultGroupsClaim {
		t.Errorf("oidc = %+v", o)
	}
	e.wantSecret("first-secret")
	got = e.changeSettings(got.Version, http.StatusOK, oidcBody(issuer, ca, map[string]any{"displayName": "Login"}))
	e.wantSecret("first-secret")
	got = e.changeSettings(got.Version, http.StatusOK, oidcBody(issuer, ca, map[string]any{"clientSecret": "second-secret"}))
	e.wantSecret("second-secret")

	e.changeSettings(got.Version, http.StatusUnprocessableEntity, oidcBody(other, otherCA, nil))
	e.wantSecret("second-secret")
	got = e.changeSettings(got.Version, http.StatusOK, oidcBody(other, otherCA, map[string]any{"clientSecret": "third-secret"}))
	e.wantSecret("third-secret")
	// Turning it off keeps settings and secret (FP17-F-02).
	got = e.changeSettings(got.Version, http.StatusOK, oidcBody(other, otherCA, map[string]any{"enabled": false}))
	if got.OIDC.Value.Enabled || got.OIDC.Value.Issuer != other || !got.OIDC.ClientSecretSet {
		t.Errorf("turned off = %+v", got.OIDC)
	}
	e.wantSecret("third-secret")
	// Another change does not touch it.
	got = e.changeSettings(got.Version, http.StatusOK, map[string]any{"userLimits": map[string]any{"workspaces": 3}})
	e.wantSecret("third-secret")
	got = e.changeSettings(got.Version, http.StatusOK, map[string]any{"oidc": nil})
	if got.OIDC.Changed || got.OIDC.Value.Issuer != testOIDC.Issuer || !got.OIDC.ClientSecretSet || !got.UserLimits.Changed {
		t.Errorf("reset = %+v", got)
	}
	e.wantSecret("")

	body := e.do("root", http.MethodGet, settingsPath, nil).Body.String()
	for _, text := range []string{"first-secret", "second-secret", "third-secret", testOIDC.ClientSecret} {
		if strings.Contains(e.logs.String(), text) || strings.Contains(body, text) {
			t.Errorf("%q is in the log or an answer", text)
		}
	}
}

// TestOIDCSettingsFromHelm_FP17_F_02_F_06: a change of the Helm settings takes over their secret.
func TestOIDCSettingsFromHelm_FP17_F_02_F_06(t *testing.T) {
	e := newSettingsEnv(t)
	got := e.changeSettings("", http.StatusOK, oidcBody(testOIDC.Issuer, "", map[string]any{"enabled": false}))
	if got.OIDC.Value.Enabled || !got.OIDC.Helm.Enabled || !got.OIDC.ClientSecretSet {
		t.Errorf("Helm settings turned off = %+v", got.OIDC)
	}
	e.wantSecret(testOIDC.ClientSecret)
	// https://idp.test does not exist: turning it on again tests it (FP17-F-12).
	e.changeSettings(got.Version, http.StatusUnprocessableEntity, oidcBody(testOIDC.Issuer, "", nil))
	e.wantSecret(testOIDC.ClientSecret)
}

// TestOIDCSettingsConflict_FP17_F_05_F_18: a change based on an outdated version leaves nothing behind.
func TestOIDCSettingsConflict_FP17_F_05_F_18(t *testing.T) {
	e := newSettingsEnv(t)
	issuer, ca := newProvider(t)
	first := e.changeSettings("", http.StatusOK, oidcBody(issuer, ca, map[string]any{"clientSecret": "first-secret"}))
	e.changeSettings(first.Version, http.StatusOK, map[string]any{"userLimits": map[string]any{}})
	e.changeSettings(first.Version, http.StatusConflict, oidcBody(issuer, ca, map[string]any{"clientSecret": "late-secret"}))
	e.wantSecret("first-secret")

	// Another admin saves between reading and saving.
	_, ps, err := e.store.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := &Settings{store: e.store}
	change, err := s.prepareOIDC(t.Context(), optional(`{"clientSecret":"lost-secret"}`), &ps.Spec)
	if err != nil || len(e.clientSecrets()) != 2 {
		t.Fatalf("prepareOIDC = %v with %d secrets", err, len(e.clientSecrets()))
	}
	s.finish(t.Context(), change, false)
	e.wantSecret("first-secret")
}

func TestOIDCSettingsRefused_FP17_F_01_F_12(t *testing.T) {
	e := newSettingsEnv(t)
	issuer, ca := newProvider(t)
	for want, fields := range map[string]map[string]any{
		"https:// URL":               {"issuer": strings.Replace(issuer, "https", "http", 1)},
		"enter the issuer":           {"issuer": " "},
		"enter the client ID":        {"clientId": ""},
		"enter the client secret":    {"clientSecret": ""},
		"private CA":                 {"caCertificate": ""},
		"CA certificate":             {"caCertificate": "-----BEGIN NONSENSE-----"},
		"is not a scope":             {"scopes": []string{"email profile"}},
		"is not an email domain":     {"allowedDomains": []string{"@example.org"}},
		"a group needs":              {"allowedGroups": []string{""}},
		"the name may have":          {"displayName": strings.Repeat("x", 61)},
		"cannot be found":            {"issuer": "https://idp.invalid"},
		"unknown field or a wrong t": {"clientSecret": 5, "clientSecretRef": "x"},
	} {
		body := oidcBody(issuer, ca, map[string]any{"clientSecret": "some-secret"})
		maps.Copy(body["oidc"].(map[string]any), fields)
		body["version"] = ""
		rec := e.do("root", http.MethodPatch, settingsPath, body)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%v = %d %s, want %q", fields, rec.Code, rec.Body, want)
		}
	}
	if _, ps, err := e.store.Settings(t.Context()); ps != nil || err != nil {
		t.Errorf("a refused change was saved: %+v, %v", ps, err)
	}
	e.wantSecret("")
}

// TestOIDCSettingsPreview_FP17_F_15_F_16: the page learns whom a change signs out and whether an
// admin with a password is left.
func TestOIDCSettingsPreview_FP17_F_15_F_16(t *testing.T) {
	e := newSettingsEnv(t)
	for name, issuer := range map[string]string{"dave": testOIDC.Issuer, "carl": "https://old.test", "gone": testOIDC.Issuer} {
		u := user(name, idev1alpha1.RoleAdmin)
		u.ResourceVersion = ""
		u.Spec.Auth = idev1alpha1.UserAuth{Type: idev1alpha1.AuthOIDC, OIDC: &idev1alpha1.OIDCAuth{Issuer: issuer, Subject: name}}
		u.Spec.Disabled = name == "gone"
		if err := e.store.Client.Create(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	got := decodeBody[SettingsResponse](t, e.do("root", http.MethodGet, settingsPath, nil)).OIDC
	if len(got.Users) != 2 || got.Users[0] != (OIDCUser{"carl", "https://old.test"}) || got.Users[1] != (OIDCUser{"dave", testOIDC.Issuer}) {
		t.Errorf("users = %+v", got.Users)
	}
	if !got.LocalAdmin || got.RedirectURI != "https://app."+testBase+"/auth/oidc/callback" {
		t.Errorf("oidc = %+v", got)
	}
}

func TestOIDCSettingsAudit_FP17_F_18(t *testing.T) {
	e := newSettingsEnv(t)
	issuer, ca := newProvider(t)
	got := e.changeSettings("", http.StatusOK, oidcBody(issuer, ca, map[string]any{"clientSecret": "first-secret"}))
	e.changeSettings(got.Version, http.StatusOK, oidcBody(issuer, ca, map[string]any{"displayName": "Login"}))
	logs := e.logs.String()
	for _, want := range []string{`"admin":"root","setting":"oidc"`, `"clientSecretReplaced":true`, `"clientSecretReplaced":false`, `sha256:`,
		`"old":"{\"displayName\":\"Single sign-on\"}","new":"{\"displayName\":\"Login\"}","reset":false`} {
		if !strings.Contains(logs, want) {
			t.Errorf("the audit log lacks %s:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "BEGIN CERTIFICATE") {
		t.Error("the CA certificate is in the log")
	}
}

func TestOIDCTest_FP17_F_11(t *testing.T) {
	e := newSettingsEnv(t)
	issuer, ca := newProvider(t)
	body := TestOIDCRequest{Issuer: issuer, CACertificate: ca}
	for actor, want := range map[string]int{"": http.StatusUnauthorized, "alice": http.StatusForbidden, "root": http.StatusOK} {
		if rec := e.do(actor, http.MethodPost, oidcTestPath, body); rec.Code != want {
			t.Errorf("as %q = %d, want %d", actor, rec.Code, want)
		}
	}
	got := decodeBody[TestOIDCResponse](t, e.do("root", http.MethodPost, oidcTestPath, body))
	if !got.OK || got.Discovery == nil || got.Issuer != issuer || len(got.Scopes) != 2 || got.PKCE[0] != "S256" || got.Claims == nil {
		t.Errorf("test = %+v", got)
	}
	got = decodeBody[TestOIDCResponse](t, e.do("root", http.MethodPost, oidcTestPath, TestOIDCRequest{Issuer: issuer}))
	if got.OK || !strings.Contains(got.Message, "CA certificate") {
		t.Errorf("test without the CA = %+v", got)
	}
	for _, bad := range []TestOIDCRequest{{}, {Issuer: "http://idp.test"}, {Issuer: issuer, CACertificate: "x"}} {
		if rec := e.do("root", http.MethodPost, oidcTestPath, bad); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%+v = %d", bad, rec.Code)
		}
	}
}
