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
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"k8s.io/apimachinery/pkg/util/validation"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Bounds of the CRD.
const (
	maxIssuerLength   = 2048
	maxClientIDLength = 256
	maxOIDCNameLength = 60
	maxScopes         = 20
	maxScopeLength    = 128
	maxClaimLength    = 256
	maxSignUpEntries  = 100
)

// Defaults of empty fields, as in the Helm values.
const (
	defaultOIDCName    = "Single sign-on"
	defaultGroupsClaim = "groups"
)

// OIDCValues are the OIDC settings without the client secret (FP17-F-01, FP17-F-06).
type OIDCValues struct {
	Enabled        bool     `json:"enabled"`
	Issuer         string   `json:"issuer"`
	ClientID       string   `json:"clientId"`
	DisplayName    string   `json:"displayName"`
	Scopes         []string `json:"scopes"`
	GroupsClaim    string   `json:"groupsClaim"`
	AllowedDomains []string `json:"allowedDomains"`
	AllowedGroups  []string `json:"allowedGroups"`
	// CACertificate is public, so the form can show it.
	CACertificate string `json:"caCertificate"`
}

// OIDCUser is a user of an identity provider, for the preview of a change (FP17-F-15).
type OIDCUser struct {
	Username string `json:"username"`
	Issuer   string `json:"issuer"`
}

// OIDCSetting is the setting with what the page needs around it.
type OIDCSetting struct {
	Setting[OIDCValues]
	// ClientSecretSet says whether a client secret is stored for the issuer; it is never sent.
	ClientSecretSet bool `json:"clientSecretSet"`
	// RedirectURI is to be registered at the provider.
	RedirectURI string `json:"redirectUri"`
	// Users are the enabled users of any provider.
	Users []OIDCUser `json:"users"`
	// LocalAdmin says whether an enabled admin can sign in with a password (FP17-F-16).
	LocalAdmin bool `json:"localAdmin"`
}

func oidcValues(enabled bool, c auth.OIDCConfig) OIDCValues {
	list := func(l []string) []string { return append([]string{}, l...) }
	return OIDCValues{Enabled: enabled, Issuer: c.Issuer, ClientID: c.ClientID, DisplayName: c.DisplayName,
		Scopes: list(c.Scopes), GroupsClaim: c.GroupsClaim, AllowedDomains: list(c.AllowedDomains),
		AllowedGroups: list(c.AllowedGroups), CACertificate: c.CACertificate}
}

// helmOIDC returns the OIDC settings of the Helm values.
func (s *Settings) helmOIDC() OIDCValues {
	if s.oidc == nil {
		return oidcValues(false, auth.OIDCConfig{DisplayName: defaultOIDCName, GroupsClaim: defaultGroupsClaim})
	}
	return oidcValues(true, *s.oidc)
}

// currentOIDC returns the OIDC settings that apply: those of the UI or the Helm values.
func (s *Settings) currentOIDC(set *idev1alpha1.OIDCSettings) OIDCValues {
	if set == nil {
		return s.helmOIDC()
	}
	return oidcValues(set.Enabled, auth.OIDCConfigFrom(set))
}

// oidcSetting adds what the page needs to preview a change.
func (s *Settings) oidcSetting(ctx context.Context, set *idev1alpha1.OIDCSettings) (OIDCSetting, error) {
	r := OIDCSetting{
		Value: s.currentOIDC(set), Helm: s.helmOIDC(), Changed: set != nil,
		RedirectURI: auth.OIDCRedirectURL(s.baseDomain), Users: []OIDCUser{},
		ClientSecretSet: set == nil && s.oidc != nil,
	}
	if set != nil {
		_, err := s.store.OIDCClientSecret(ctx, set.ClientSecretRef)
		if err != nil && !errors.Is(err, k8s.ErrNotFound) {
			return r, err
		}
		r.ClientSecretSet = err == nil
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return r, err
	}
	for i := range users {
		u := &users[i]
		switch {
		case u.Spec.Disabled:
		case u.Spec.Auth.OIDC != nil:
			issuer := u.Spec.Auth.OIDC.Issuer
			if auth.SameIssuer(issuer, r.Value.Issuer) {
				issuer = r.Value.Issuer
			}
			r.Users = append(r.Users, OIDCUser{Username: u.Name, Issuer: issuer})
		case u.Spec.Role == idev1alpha1.RoleAdmin:
			r.LocalAdmin = true
		}
	}
	slices.SortFunc(r.Users, func(a, b OIDCUser) int { return strings.Compare(a.Username, b.Username) })
	return r, nil
}

// UpdateOIDCRequest is the field oidc of PATCH /api/admin/settings.
type UpdateOIDCRequest struct {
	OIDCValues
	// ClientSecret is empty to keep the stored one, which needs the same issuer (FP17-F-06).
	ClientSecret string `json:"clientSecret"`
}

// normalize trims and checks the values; the error is for people.
func (v *OIDCValues) normalize() error {
	v.Issuer, v.ClientID = strings.TrimSpace(v.Issuer), strings.TrimSpace(v.ClientID)
	v.DisplayName, v.GroupsClaim = strings.TrimSpace(v.DisplayName), strings.TrimSpace(v.GroupsClaim)
	if v.DisplayName == "" {
		v.DisplayName = defaultOIDCName
	}
	if v.GroupsClaim == "" {
		v.GroupsClaim = defaultGroupsClaim
	}
	if v.Issuer != "" {
		if err := checkIssuer(v.Issuer); err != nil {
			return err
		}
	}
	switch {
	case v.Enabled && v.Issuer == "":
		return errors.New("enter the issuer URL to turn the sign-in on")
	case v.Enabled && v.ClientID == "":
		return errors.New("enter the client ID to turn the sign-in on")
	case len(v.ClientID) > maxClientIDLength || strings.ContainsFunc(v.ClientID, unicode.IsControl):
		return fmt.Errorf("the client ID may have at most %d characters", maxClientIDLength)
	case len([]rune(v.DisplayName)) > maxOIDCNameLength || strings.ContainsFunc(v.DisplayName, unicode.IsControl):
		return fmt.Errorf("the name may have at most %d characters", maxOIDCNameLength)
	case len(v.GroupsClaim) > maxClaimLength:
		return fmt.Errorf("the groups claim may have at most %d characters", maxClaimLength)
	case len(v.Scopes) > maxScopes:
		return fmt.Errorf("at most %d scopes are possible", maxScopes)
	}
	for _, scope := range v.Scopes {
		if scope == "" || len(scope) > maxScopeLength || strings.ContainsFunc(scope, notScopeChar) {
			return fmt.Errorf("%q is not a scope, e.g. email", scope)
		}
	}
	for i, d := range v.AllowedDomains {
		v.AllowedDomains[i] = strings.ToLower(strings.TrimSpace(d))
		if len(validation.IsDNS1123Subdomain(v.AllowedDomains[i])) > 0 {
			return fmt.Errorf("%q is not an email domain, e.g. example.org", d)
		}
	}
	for i, g := range v.AllowedGroups {
		v.AllowedGroups[i] = strings.TrimSpace(g)
		if v.AllowedGroups[i] == "" || len(g) > maxClaimLength {
			return fmt.Errorf("a group needs 1 to %d characters", maxClaimLength)
		}
	}
	if len(v.AllowedDomains) > maxSignUpEntries || len(v.AllowedGroups) > maxSignUpEntries {
		return fmt.Errorf("at most %d domains and %d groups are possible", maxSignUpEntries, maxSignUpEntries)
	}
	ca, err := backup.NormalizeCA(v.CACertificate)
	if err != nil {
		return fmt.Errorf("the %w", err)
	}
	v.CACertificate = ca
	return nil
}

// notScopeChar matches what RFC 6749 does not allow in a scope.
func notScopeChar(r rune) bool { return r <= ' ' || r > '~' || r == '"' || r == '\\' || r == ',' }

func checkIssuer(issuer string) error {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		len(issuer) > maxIssuerLength {
		return errors.New("the issuer must be an https:// URL, e.g. https://login.example.org/realms/main")
	}
	return nil
}

// oidcChange is a prepared change of the OIDC settings with the Secrets to clean up.
type oidcChange struct {
	// created is unused if the settings cannot be saved, replaced once they are.
	created, replaced *idev1alpha1.SecretReference
}

// invalidOIDCError is a value of the request that cannot be saved.
type invalidOIDCError struct{ error }

// prepareOIDC writes the requested OIDC settings into spec. It tests a provider that is turned on
// or changed (FP17-F-12) and stores a new client secret; the caller saves spec and calls finish.
func (s *Settings) prepareOIDC(ctx context.Context, req optional, spec *idev1alpha1.PlatformSettingsSpec) (oidcChange, error) {
	var change oidcChange
	if req == nil {
		return change, nil
	}
	old := spec.OIDC
	var oldRef *idev1alpha1.SecretReference
	if old != nil {
		oldRef = old.ClientSecretRef
	}
	var in UpdateOIDCRequest
	ok, err := req.decode(&in)
	if err != nil {
		// The decoder's message may quote the input, which holds the secret.
		return change, invalidOIDCError{errors.New("the OIDC settings have an unknown field or a wrong type")}
	}
	if !ok {
		spec.OIDC, change.replaced = nil, oldRef
		return change, nil
	}
	if err := in.normalize(); err != nil {
		return change, invalidOIDCError{err}
	}

	// A stored secret goes only to the issuer it was entered for (ADR-0028).
	secret, ref := in.ClientSecret, (*idev1alpha1.SecretReference)(nil)
	if secret == "" && old != nil && old.Issuer == in.Issuer {
		if _, err := s.store.OIDCClientSecret(ctx, oldRef); err == nil {
			ref = oldRef
		} else if !errors.Is(err, k8s.ErrNotFound) {
			return change, err
		}
	}
	if secret == "" && ref == nil && s.oidc != nil && s.oidc.Issuer == in.Issuer {
		secret = s.oidc.ClientSecret
	}
	if in.Enabled && secret == "" && ref == nil {
		return change, invalidOIDCError{errors.New("enter the client secret; a stored one is only kept for the same issuer")}
	}

	if before := s.currentOIDC(old); in.Enabled &&
		(!before.Enabled || before.Issuer != in.Issuer || before.CACertificate != in.CACertificate) {
		if _, err := auth.Discover(ctx, in.Issuer, in.CACertificate); err != nil {
			return change, invalidOIDCError{err}
		}
	}

	if secret != "" {
		if ref, err = s.store.CreateOIDCClientSecret(ctx, secret); err != nil {
			return change, err
		}
		change.created = ref
	}
	if oldRef != nil && (ref == nil || ref.Name != oldRef.Name) {
		change.replaced = oldRef
	}
	spec.OIDC = &idev1alpha1.OIDCSettings{
		Enabled: in.Enabled, Issuer: in.Issuer, ClientID: in.ClientID, ClientSecretRef: ref,
		DisplayName: in.DisplayName, Scopes: in.Scopes, GroupsClaim: in.GroupsClaim,
		AllowedDomains: in.AllowedDomains, AllowedGroups: in.AllowedGroups, CACertificate: in.CACertificate,
	}
	return change, nil
}

// finish removes the Secret that is no longer used: the old one after saving, otherwise the new one
// (FP17-F-05). The request may be over by then.
func (s *Settings) finish(ctx context.Context, change oidcChange, saved bool) {
	ref := change.created
	if saved {
		ref = change.replaced
	}
	if err := s.store.DeleteOIDCClientSecret(context.WithoutCancel(ctx), ref); err != nil {
		s.log.Warn("An unused OIDC client secret could not be deleted", "secret", ref.Name, "error", err)
	}
}

// auditOIDC logs a change of the OIDC settings; the client secret only as replaced (FP17-F-18).
func (s *Settings) auditOIDC(r *http.Request, before, after OIDCValues, change oidcChange, reset bool) {
	oldValues, newValues := changedOIDC(before, after)
	s.logChange(r, "oidc", oldValues, newValues, reset, "clientSecretReplaced", change.created != nil)
}

// changedOIDC returns only the fields that differ.
func changedOIDC(before, after OIDCValues) (oldValues, newValues map[string]any) {
	fields := func(v OIDCValues) map[string]any {
		m := map[string]any{}
		b, err := json.Marshal(v)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil {
			m["error"] = err.Error()
		}
		return m
	}
	oldValues, newValues = fields(before), fields(after)
	for k, v := range oldValues {
		if reflect.DeepEqual(v, newValues[k]) {
			delete(oldValues, k)
			delete(newValues, k)
		}
	}
	// Certificates would fill the log; their hash tells which one it was.
	const ca = "caCertificate"
	for _, m := range []map[string]any{oldValues, newValues} {
		if pem, ok := m[ca].(string); ok && pem != "" {
			m[ca] = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(pem)))
		}
	}
	return oldValues, newValues
}

// TestOIDCRequest is the body of POST /api/admin/settings/oidc/test.
type TestOIDCRequest struct {
	Issuer        string `json:"issuer"`
	CACertificate string `json:"caCertificate"`
}

// TestOIDCResponse tells what the provider offers, or why it cannot be used (FP17-F-11).
type TestOIDCResponse struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	*auth.Discovery
}

func (s *Settings) testOIDC(w http.ResponseWriter, r *http.Request) {
	var req TestOIDCRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	v := OIDCValues{Issuer: req.Issuer, CACertificate: req.CACertificate}
	err := v.normalize()
	if err == nil {
		err = checkIssuer(v.Issuer)
	}
	if err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, err.Error())
		return
	}
	d, err := auth.Discover(r.Context(), v.Issuer, v.CACertificate)
	if err != nil {
		httpx.WriteJSON(w, http.StatusOK, TestOIDCResponse{Message: err.Error()})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, TestOIDCResponse{OK: true, Discovery: d})
}
