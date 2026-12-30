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
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/platform"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Settings is the administration of the platform settings (FP-9, ADR-0027).
type Settings struct {
	store      *k8s.Store
	auth       *auth.Service
	oidc       *auth.OIDCConfig
	baseDomain string
	log        *slog.Logger
}

// NewSettings returns the settings API; oidc holds the Helm values, nil without OIDC.
func NewSettings(store *k8s.Store, authn *auth.Service, oidc *auth.OIDCConfig, baseDomain string, log *slog.Logger) *Settings {
	return &Settings{store: store, auth: authn, oidc: oidc, baseDomain: baseDomain, log: log}
}

// Register adds the routes; every one needs a session of an admin (FP9-F-22).
func (s *Settings) Register(mux *http.ServeMux) {
	admin := func(h http.HandlerFunc) http.Handler { return s.auth.RequireSession(auth.RequireAdmin(h)) }
	mux.Handle("GET /api/admin/settings", admin(s.get))
	mux.Handle("PATCH /api/admin/settings", admin(s.update))
	mux.Handle("POST /api/admin/settings/oidc/test", admin(s.testOIDC))
}

// Setting is one setting: the value that applies, the Helm value, and whether it was changed here.
type Setting[T any] struct {
	Value   T    `json:"value"`
	Helm    T    `json:"helm"`
	Changed bool `json:"changed"`
}

// ContainerDefaults are the resources of containers without their own (FP9-F-23).
type ContainerDefaults struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

func containerDefaults(d idev1alpha1.ContainerDefaults) ContainerDefaults {
	return ContainerDefaults{CPU: d.CPU.String(), Memory: d.Memory.String()}
}

// SettingsResponse answers GET and PATCH /api/admin/settings.
type SettingsResponse struct {
	// Version is sent back with a change; it is empty while nothing was ever changed (FP9-F-24).
	Version            string                     `json:"version"`
	UserLimits         Setting[LimitsValues]      `json:"userLimits"`
	EgressBlockedCIDRs Setting[[]string]          `json:"egressBlockedCIDRs"`
	ContainerDefaults  Setting[ContainerDefaults] `json:"containerDefaults"`
	OIDC               OIDCSetting                `json:"oidc"`
}

func (s *Settings) response(ctx context.Context, values platform.Values, ps *idev1alpha1.PlatformSettings) (SettingsResponse, error) {
	helm := s.store.Defaults
	r := SettingsResponse{
		UserLimits: Setting[LimitsValues]{Value: limitsValues(values.UserLimits), Helm: limitsValues(helm.UserLimits)},
		EgressBlockedCIDRs: Setting[[]string]{
			Value: platform.CIDRStrings(values.BlockedCIDRs), Helm: platform.CIDRStrings(helm.BlockedCIDRs)},
		ContainerDefaults: Setting[ContainerDefaults]{
			Value: containerDefaults(values.ContainerDefaults), Helm: containerDefaults(helm.ContainerDefaults)},
	}
	var oidc *idev1alpha1.OIDCSettings
	if ps != nil {
		oidc = ps.Spec.OIDC
		r.Version = ps.ResourceVersion
		r.UserLimits.Changed = ps.Spec.UserLimits != nil
		r.EgressBlockedCIDRs.Changed = ps.Spec.Egress != nil
		r.ContainerDefaults.Changed = ps.Spec.ContainerDefaults != nil
	}
	var err error
	r.OIDC, err = s.oidcSetting(ctx, oidc)
	return r, err
}

func (s *Settings) get(w http.ResponseWriter, r *http.Request) {
	values, ps, err := s.store.Settings(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, s.log, "reading the settings", err)
		return
	}
	resp, err := s.response(r.Context(), values, ps)
	if err != nil {
		httpx.WriteKubeError(w, s.log, "reading the settings", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// UpdateSettingsRequest is the body of PATCH /api/admin/settings: settings left out stay
// unchanged, null resets one to its Helm value (FP9-F-22).
type UpdateSettingsRequest struct {
	Version            string   `json:"version"`
	UserLimits         optional `json:"userLimits,omitempty"`
	EgressBlockedCIDRs optional `json:"egressBlockedCIDRs,omitempty"`
	ContainerDefaults  optional `json:"containerDefaults,omitempty"`
	// OIDC is an UpdateOIDCRequest or null (FP-17).
	OIDC optional `json:"oidc,omitempty"`
}

// apply writes the request into the spec, except OIDC (prepareOIDC); the error is for people.
func (req *UpdateSettingsRequest) apply(spec *idev1alpha1.PlatformSettingsSpec) error {
	if req.UserLimits != nil {
		l, err := req.UserLimits.limits()
		if err != nil {
			return err
		}
		spec.UserLimits = l
	}
	if req.EgressBlockedCIDRs != nil {
		var list []string
		ok, err := req.EgressBlockedCIDRs.decode(&list)
		if err != nil {
			return fmt.Errorf("the blocked networks must be a list of IP ranges")
		}
		spec.Egress = nil
		if ok {
			if err := checkCIDRs(list); err != nil {
				return err
			}
			spec.Egress = &idev1alpha1.EgressSettings{BlockedCIDRs: list}
		}
	}
	if req.ContainerDefaults != nil {
		var d ContainerDefaults
		ok, err := req.ContainerDefaults.decode(&d)
		if err != nil {
			return fmt.Errorf(`the container defaults need "cpu" and "memory" as quantities, e.g. "500m" and "512Mi"`)
		}
		spec.ContainerDefaults = nil
		if ok {
			parsed, err := platform.ParseContainerDefaults(d.CPU, d.Memory)
			if err != nil {
				return fmt.Errorf("the container defaults are not valid: %w", err)
			}
			spec.ContainerDefaults = &parsed
		}
	}
	return nil
}

// checkCIDRs refuses what the CRD would refuse, with a message that names the entry (FP9-F-20). A
// range with host bits is refused instead of widened, so nobody blocks more than they typed.
func checkCIDRs(list []string) error {
	if len(list) > platform.MaxBlockedCIDRs {
		return fmt.Errorf("at most %d networks can be blocked", platform.MaxBlockedCIDRs)
	}
	seen := map[string]bool{}
	for _, entry := range list {
		parsed, err := platform.ParseCIDRs([]string{entry})
		switch {
		case err != nil:
			return err
		case len(parsed) == 0:
			return fmt.Errorf("a network is empty; enter an IP range, e.g. 10.0.0.0/8")
		case parsed[0].String() != entry:
			return fmt.Errorf("write %s instead of %q", parsed[0], entry)
		case seen[entry]:
			return fmt.Errorf("%s is in the list twice", entry)
		}
		seen[entry] = true
	}
	return nil
}

const outdatedSettings = "the settings were changed in the meantime; reload the page and try again"

func (s *Settings) update(w http.ResponseWriter, r *http.Request) {
	var req UpdateSettingsRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	if req.UserLimits == nil && req.EgressBlockedCIDRs == nil && req.ContainerDefaults == nil && req.OIDC == nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "there is nothing to change")
		return
	}
	const what = "changing the settings"
	before, ps, err := s.store.Settings(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, s.log, what, err)
		return
	}
	if ps == nil {
		ps = &idev1alpha1.PlatformSettings{Name: idev1alpha1.PlatformSettingsName}
	}
	if req.Version != ps.ResourceVersion {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, outdatedSettings)
		return
	}
	oidcBefore := ps.Spec.OIDC
	if err := req.apply(&ps.Spec); err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, err.Error())
		return
	}
	after, err := s.store.Defaults.With(ps)
	if err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, err.Error())
		return
	}
	change, err := s.prepareOIDC(r.Context(), req.OIDC, &ps.Spec)
	if invalid, ok := errors.AsType[invalidOIDCError](err); ok {
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, invalid.Error())
		return
	} else if err != nil {
		httpx.WriteKubeError(w, s.log, what, err)
		return
	}
	err = s.store.SaveSettings(r.Context(), ps)
	s.finish(r.Context(), change, err == nil)
	if apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, outdatedSettings)
		return
	} else if err != nil {
		httpx.WriteKubeError(w, s.log, what, err)
		return
	}
	s.audit(r, &req, before, after)
	if req.OIDC != nil {
		s.auditOIDC(r, s.currentOIDC(oidcBefore), s.currentOIDC(ps.Spec.OIDC), change, ps.Spec.OIDC == nil)
	}
	resp, err := s.response(r.Context(), after, ps)
	if err != nil {
		httpx.WriteKubeError(w, s.log, "reading the settings after the change", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// audit logs every setting of the request except OIDC with its old and new value (FP9-F-24).
func (s *Settings) audit(r *http.Request, req *UpdateSettingsRequest, before, after platform.Values) {
	for _, c := range []struct {
		name     string
		sent     optional
		old, new any
	}{
		{"userLimits", req.UserLimits, limitsValues(before.UserLimits), limitsValues(after.UserLimits)},
		{"egressBlockedCIDRs", req.EgressBlockedCIDRs, platform.CIDRStrings(before.BlockedCIDRs), platform.CIDRStrings(after.BlockedCIDRs)},
		{"containerDefaults", req.ContainerDefaults, containerDefaults(before.ContainerDefaults), containerDefaults(after.ContainerDefaults)},
	} {
		if c.sent != nil {
			s.logChange(r, c.name, c.old, c.new, string(c.sent) == jsonNull)
		}
	}
}

func (s *Settings) logChange(r *http.Request, setting string, before, after any, reset bool, more ...any) {
	p, _ := auth.PrincipalFrom(r.Context())
	s.log.With(more...).Info("Setting changed", logKeyAudit, true, "admin", p.User.Name, "setting", setting,
		"old", jsonText(before), "new", jsonText(after), "reset", reset)
}
