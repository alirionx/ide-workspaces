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
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/platform"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

var testOIDC = &auth.OIDCConfig{Issuer: "https://idp.test", ClientID: "ide", ClientSecret: "top-secret",
	DisplayName: "Test IdP", AllowedDomains: []string{"example.test"}}

func userLimits(workspaces int32, cpu, memory, storage string) *idev1alpha1.UserLimits {
	l := &idev1alpha1.UserLimits{}
	if workspaces >= 0 {
		l.Workspaces = &workspaces
	}
	for text, field := range map[*string]**resource.Quantity{&cpu: &l.CPU, &memory: &l.Memory, &storage: &l.Storage} {
		if *text != "" {
			*field = new(q(*text))
		}
	}
	return l
}

func (e *env) setLimits(name string, l *idev1alpha1.UserLimits) {
	e.t.Helper()
	if err := e.store.PatchUser(e.t.Context(), e.user(name), func(u *idev1alpha1.WorkspaceUser) { u.Spec.Limits = l }); err != nil {
		e.t.Fatal(err)
	}
}

// TestUserLimits_FP9_F_09 covers every check. alice has four running workspaces with 1 CPU, 2Gi and
// 10Gi each; api can grow, eve has a retained volume of 30Gi.
func TestUserLimits_FP9_F_09(t *testing.T) {
	create := CreateWorkspaceRequest{Name: "web", Template: "base"}
	const web, alicesAPI = "/api/workspaces", "/api/workspaces/api"
	for _, tt := range []struct {
		name, actor, method, path string
		body                      any
		// owner has the limits; stopped is a workspace of alice stopped before.
		owner, stopped string
		limits         *idev1alpha1.UserLimits
		// want is a part of the refusal, empty when the request passes.
		want string
	}{
		{name: "create within the limits", actor: "alice", method: http.MethodPost, path: web, body: create,
			owner: "alice", limits: userLimits(5, "5", "10Gi", "50Gi")},
		{name: "one workspace too many", actor: "alice", method: http.MethodPost, path: web, body: create,
			owner: "alice", limits: userLimits(4, "", "", ""), want: "the limit of 4 workspaces is reached"},
		{name: "no workspaces at all", actor: "bob", method: http.MethodPost, path: web, body: create,
			owner: "bob", limits: userLimits(0, "", "", ""), want: "the limit of 0 workspaces"},
		{name: "create above the CPU limit", actor: "alice", method: http.MethodPost, path: web, body: create,
			owner: "alice", limits: userLimits(-1, "4500m", "", ""), want: "CPU limit is 4500m, running workspaces use 4, and 1 more"},
		{name: "preview above the memory limit", actor: "alice", method: http.MethodPost, path: web + "?dryRun=true", body: create,
			owner: "alice", limits: userLimits(-1, "", "9Gi", ""), want: "memory limit is 9Gi"},
		{name: "create above the storage limit", actor: "alice", method: http.MethodPost, path: web, body: create,
			owner: "alice", limits: userLimits(-1, "", "", "45Gi"), want: "storage limit is 45Gi, home volumes use 40Gi, and 10Gi more"},
		{name: "retained volumes count", actor: "eve", method: http.MethodPost, path: web, body: create,
			owner: "eve", limits: userLimits(-1, "", "", "35Gi"), want: "(30Gi of it retained volumes)"},
		{name: "a reused volume counts once", actor: "eve", method: http.MethodPost, path: web,
			body: CreateWorkspaceRequest{Name: "old", Template: "base", AdoptVolume: true}, owner: "eve", limits: userLimits(-1, "", "", "30Gi")},
		{name: "start above the CPU limit", actor: "alice", method: http.MethodPatch, path: alicesAPI, stopped: "api",
			body: UpdateWorkspaceRequest{Running: new(true)}, owner: "alice", limits: userLimits(-1, "3", "", ""), want: "CPU limit"},
		{name: "start within the limits", actor: "alice", method: http.MethodPatch, path: alicesAPI, stopped: "api",
			body: UpdateWorkspaceRequest{Running: new(true)}, owner: "alice", limits: userLimits(0, "4", "8Gi", "1Gi")},
		{name: "restart above a lowered limit", actor: "alice", method: http.MethodPost, path: alicesAPI + "/restart",
			owner: "alice", limits: userLimits(-1, "3", "", ""), want: "CPU limit"},
		{name: "restart at the limit", actor: "alice", method: http.MethodPost, path: alicesAPI + "/restart",
			owner: "alice", limits: userLimits(0, "4", "8Gi", "1Gi")},
		{name: "stop above every limit", actor: "alice", method: http.MethodPatch, path: alicesAPI,
			body: UpdateWorkspaceRequest{Running: new(false)}, owner: "alice", limits: userLimits(0, "1", "1Gi", "1Gi")},
		{name: "delete above every limit", actor: "alice", method: http.MethodDelete, path: alicesAPI,
			owner: "alice", limits: userLimits(0, "1", "1Gi", "1Gi")},
		{name: "a change that touches no limit", actor: "alice", method: http.MethodPatch, path: alicesAPI,
			body: UpdateWorkspaceRequest{IdleTimeoutMinutes: new(int32(30))}, owner: "alice", limits: userLimits(0, "1", "1Gi", "1Gi")},
		{name: "more memory for a running workspace", actor: "alice", method: http.MethodPatch, path: alicesAPI,
			body: UpdateWorkspaceRequest{Memory: new("4Gi")}, owner: "alice", limits: userLimits(-1, "", "9Gi", ""),
			want: "memory limit is 9Gi, running workspaces use 6Gi, and 4Gi more"},
		{name: "more memory for a stopped workspace", actor: "alice", method: http.MethodPatch, path: alicesAPI, stopped: "api",
			body: UpdateWorkspaceRequest{Memory: new("4Gi")}, owner: "alice", limits: userLimits(-1, "", "9Gi", "")},
		{name: "a new image for a running workspace", actor: "alice", method: http.MethodPatch, path: alicesAPI,
			body: UpdateWorkspaceRequest{Image: new(baseImage)}, owner: "alice", limits: userLimits(-1, "3", "", ""), want: "CPU limit"},
		{name: "growing beyond the storage limit", actor: "alice", method: http.MethodPatch, path: alicesAPI + "?dryRun=true", stopped: "api",
			body: UpdateWorkspaceRequest{Storage: new("20Gi")}, owner: "alice", limits: userLimits(-1, "", "", "45Gi"),
			want: "storage limit is 45Gi, home volumes use 40Gi, and 10Gi more"},
		{name: "growing within the storage limit", actor: "alice", method: http.MethodPatch, path: alicesAPI,
			body: UpdateWorkspaceRequest{Storage: new("15Gi")}, owner: "alice", limits: userLimits(0, "9", "20Gi", "45Gi")},
		{name: "an admin acts for the owner", actor: "root", method: http.MethodPost, path: "/api/admin/users/alice/workspaces", body: create,
			owner: "alice", limits: userLimits(4, "", "", ""), want: "the limit of 4 workspaces"},
		{name: "an admin restarts for the owner", actor: "root", method: http.MethodPost, path: "/api/admin/users/alice/workspaces/api/restart",
			owner: "alice", limits: userLimits(-1, "3", "", ""), want: "CPU limit"},
		{name: "the admin's own limits do not count there", actor: "root", method: http.MethodPost, path: "/api/admin/users/alice/workspaces",
			body: create, owner: "root", limits: userLimits(0, "", "", "")},
		{name: "an empty block lifts the default", actor: "alice", method: http.MethodPost, path: web, body: create,
			owner: "alice", limits: &idev1alpha1.UserLimits{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := newWorkspaceEnv(t)
			if tt.stopped != "" {
				ws := e.workspace("alice", tt.stopped)
				ws.Spec.Running = false
				if err := e.store.Client.Update(t.Context(), ws); err != nil {
					t.Fatal(err)
				}
			}
			// The namespace of alice, for the checks of admin routes.
			alice := e.user("alice")
			if err := e.store.PatchUserStatus(t.Context(), alice, readyNamespace); err != nil {
				t.Fatal(err)
			}
			e.store.Defaults.UserLimits = *userLimits(1, "", "", "")
			if tt.owner == "root" {
				e.store.Defaults.UserLimits = idev1alpha1.UserLimits{}
			}
			e.setLimits(tt.owner, tt.limits)
			before := e.workspace("alice", "api").ResourceVersion
			rec := e.do(tt.actor, tt.method, tt.path, tt.body)
			if tt.want == "" {
				if rec.Code >= 300 {
					t.Fatalf("status = %d: %s", rec.Code, rec.Body)
				}
				return
			}
			got := decodeBody[httpx.ErrorResponse](t, rec)
			if rec.Code != http.StatusConflict || got.Code != httpx.CodeLimitExceeded || !strings.Contains(got.Error, tt.want) {
				t.Fatalf("got %d %+v, want 409 limit_exceeded with %q", rec.Code, got, tt.want)
			}
			if after := e.workspace("alice", "api").ResourceVersion; after != before {
				t.Error("a refused request changed the workspace")
			}
		})
	}
}

// TestQuotaRefusal_FP9_F_11: a refusal by Kubernetes gets the same code as the check.
func TestQuotaRefusal_FP9_F_11(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	inner, ok := e.store.Client.(client.WithWatch)
	if !ok {
		t.Fatal("the fake client cannot watch")
	}
	e.store.Client = interceptor.NewClient(inner, interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return apierrors.NewForbidden(schema.GroupResource{Group: "ide.appscape.xyz", Resource: "workspaces"}, "web",
				quotaError("exceeded quota: workspace-limits, requested: count/workspaces.ide.appscape.xyz=1, "+
					"used: count/workspaces.ide.appscape.xyz=2, limited: count/workspaces.ide.appscape.xyz=2"))
		}})
	rec := e.do("bob", http.MethodPost, "/api/workspaces", CreateWorkspaceRequest{Name: "web", Template: "base"})
	got := decodeBody[httpx.ErrorResponse](t, rec)
	if rec.Code != http.StatusConflict || got.Code != httpx.CodeLimitExceeded || !strings.Contains(got.Error, "limit of 2 workspaces") {
		t.Errorf("got %d %+v", rec.Code, got)
	}
}

type quotaError string

func (e quotaError) Error() string { return string(e) }

func TestGetLimits_FP9_F_12(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	e.setLimits("alice", userLimits(5, "8", "", ""))
	for _, tt := range []struct {
		actor, path string
		want        int
	}{
		{"", "/api/me/limits", http.StatusUnauthorized},
		{"alice", "/api/me/limits", http.StatusOK},
		{"root", "/api/admin/users/alice/limits", http.StatusOK},
		{"bob", "/api/admin/users/alice/limits", http.StatusForbidden},
	} {
		rec := e.do(tt.actor, http.MethodGet, tt.path, nil)
		if rec.Code != tt.want {
			t.Fatalf("%s as %q = %d, want %d", tt.path, tt.actor, rec.Code, tt.want)
		}
		if tt.want != http.StatusOK {
			continue
		}
		got := decodeBody[LimitsResponse](t, rec)
		if *got.Limits.Workspaces != 5 || got.Limits.CPU != "8" || got.Limits.Memory != "" ||
			got.Used != (UsedValues{Workspaces: 4, CPU: "4", Memory: "8Gi", Storage: "40Gi"}) || got.RetainedStorage != "0" {
			t.Errorf("limits = %+v", got)
		}
	}
	got := decodeBody[LimitsResponse](t, e.do("eve", http.MethodGet, "/api/me/limits", nil))
	if got.Limits != (LimitsValues{}) || got.Used.Storage != "30Gi" || got.RetainedStorage != "30Gi" {
		t.Errorf("limits of eve = %+v", got)
	}
}

func TestChangeLimits_FP9_F_15(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	e.store.Defaults.UserLimits = *userLimits(2, "", "", "")
	const path = "/api/users/alice"
	patch := func(actor, limits string) (int, UserResponse) {
		t.Helper()
		rec := e.do(actor, http.MethodPatch, path, map[string]any{"limits": json.RawMessage(limits)})
		if rec.Code != http.StatusOK {
			return rec.Code, UserResponse{}
		}
		return rec.Code, decodeBody[UserResponse](t, rec)
	}
	if code, _ := patch("alice", `{}`); code != http.StatusForbidden {
		t.Errorf("a user changed the own limits: %d", code)
	}
	for _, bad := range []string{`{"workspaces":-1}`, `{"workspaces":1001}`, `{"cpu":"0"}`, `{"cpu":"many"}`,
		`{"memory":"10"}`, `{"storage":"24"}`, `{"disk":"1Gi"}`, `5`} {
		if code, _ := patch("root", bad); code != http.StatusUnprocessableEntity {
			t.Errorf("limits %s = %d, want 422", bad, code)
		}
	}
	code, got := patch("root", `{"workspaces":9,"cpu":"8","memory":null}`)
	if code != http.StatusOK || got.Limits == nil || *got.Limits.Workspaces != 9 || got.EffectiveLimits.CPU != "8" || got.Used.Workspaces != 4 {
		t.Errorf("own limits = %d %+v", code, got)
	}
	if !strings.Contains(e.logs.String(), `"oldLimits":"null","limits":"{\"workspaces\":9,\"cpu\":\"8\"}"`) {
		t.Errorf("the change is not in the audit log: %s", e.logs)
	}
	// Another change keeps them.
	e.do("root", http.MethodPatch, path, UpdateUserRequest{DisplayName: new("Alice")})
	if e.user("alice").Spec.Limits == nil {
		t.Error("a change of the name removed the limits")
	}
	if _, got = patch("root", `{}`); got.Limits == nil || got.EffectiveLimits != (LimitsValues{}) {
		t.Errorf("an empty block = %+v, want no limits", got)
	}
	if _, got = patch("root", `null`); got.Limits != nil || *got.EffectiveLimits.Workspaces != 2 {
		t.Errorf("null = %+v, want the default", got)
	}
	users := decodeBody[[]UserResponse](t, e.do("root", http.MethodGet, "/api/users", nil))
	if users[0].Username != "alice" || users[0].Used.CPU != "4" || users[2].Used.Storage != "30Gi" || *users[1].EffectiveLimits.Workspaces != 2 {
		t.Errorf("users = %+v", users)
	}
}

const settingsPath = "/api/admin/settings"

// newSettingsEnv has two blocked networks and container defaults from Helm.
func newSettingsEnv(t *testing.T) *env {
	t.Helper()
	e, _ := newWorkspaceEnv(t)
	cidrs, err := platform.ParseCIDRs([]string{"10.0.0.0/8", "169.254.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	e.store.Defaults = platform.Values{BlockedCIDRs: cidrs,
		ContainerDefaults: idev1alpha1.ContainerDefaults{CPU: q("500m"), Memory: q("512Mi")}}
	return e
}

// changeSettings sends a change of root based on a version and expects a status.
func (e *env) changeSettings(version string, want int, fields map[string]any) SettingsResponse {
	e.t.Helper()
	body := map[string]any{"version": version}
	maps.Copy(body, fields)
	rec := e.do("root", http.MethodPatch, settingsPath, body)
	if rec.Code != want {
		e.t.Fatalf("PATCH %v = %d, want %d: %s", fields, rec.Code, want, rec.Body)
	}
	if want != http.StatusOK {
		return SettingsResponse{}
	}
	return decodeBody[SettingsResponse](e.t, rec)
}

func TestSettingsAccess_FP9_F_22_F_25(t *testing.T) {
	e := newSettingsEnv(t)
	for actor, want := range map[string]int{"": http.StatusUnauthorized, "alice": http.StatusForbidden} {
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			if rec := e.do(actor, method, settingsPath, map[string]any{"version": "", "userLimits": nil}); rec.Code != want {
				t.Errorf("%s as %q = %d, want %d", method, actor, rec.Code, want)
			}
		}
	}
	rec := e.do("root", http.MethodGet, settingsPath, nil)
	got := decodeBody[SettingsResponse](t, rec)
	if got.Version != "" || got.UserLimits.Changed || len(got.EgressBlockedCIDRs.Value) != 2 || got.ContainerDefaults.Helm.CPU != "500m" {
		t.Errorf("settings from Helm = %+v", got)
	}
	if !got.OIDC.Value.Enabled || got.OIDC.Value.Issuer != "https://idp.test" || got.OIDC.Value.AllowedDomains[0] != "example.test" ||
		strings.Contains(rec.Body.String(), "top-secret") {
		t.Errorf("oidc = %s", rec.Body)
	}
}

func TestSettingsVersions_FP9_F_24(t *testing.T) {
	e := newSettingsEnv(t)
	first := e.changeSettings("", http.StatusOK, map[string]any{"userLimits": map[string]any{"workspaces": 1}})
	if !first.UserLimits.Changed || *first.UserLimits.Value.Workspaces != 1 || first.UserLimits.Helm.Workspaces != nil || first.Version == "" {
		t.Errorf("changed limits = %+v", first)
	}
	// They apply at once (FP9-F-19).
	if rec := e.do("alice", http.MethodPost, "/api/workspaces", CreateWorkspaceRequest{Name: "web", Template: "base"}); rec.Code != http.StatusConflict {
		t.Errorf("creating above the new default = %d", rec.Code)
	}
	// Two admins with the same version: the second one is refused.
	second := e.changeSettings(first.Version, http.StatusOK, map[string]any{"egressBlockedCIDRs": []string{"10.0.0.0/8"}})
	e.changeSettings(first.Version, http.StatusConflict, map[string]any{"egressBlockedCIDRs": []string{}})
	e.changeSettings("", http.StatusConflict, map[string]any{"userLimits": nil})
	if !second.UserLimits.Changed || len(second.EgressBlockedCIDRs.Value) != 1 {
		t.Errorf("second change = %+v", second)
	}
}

func TestSettingsRefused_FP9_F_20_F_23(t *testing.T) {
	e := newSettingsEnv(t)
	for _, bad := range []map[string]any{
		{"egressBlockedCIDRs": []string{"10.0.0.1/8"}}, {"egressBlockedCIDRs": []string{"10.0.0.0/8", "10.0.0.0/8"}},
		{"egressBlockedCIDRs": []string{""}}, {"egressBlockedCIDRs": []string{"::/0"}}, {"egressBlockedCIDRs": "10.0.0.0/8"},
		{"egressBlockedCIDRs": make([]string, 101)}, {"containerDefaults": map[string]any{"cpu": "1"}},
		{"containerDefaults": map[string]any{"cpu": "0", "memory": "1Gi"}}, {"userLimits": map[string]any{"cpu": "-1"}},
		{"userLimits": map[string]any{"memory": "4"}}, {"containerDefaults": map[string]any{"cpu": "1", "memory": "512"}},
	} {
		e.changeSettings("", http.StatusUnprocessableEntity, bad)
	}
	e.changeSettings("", http.StatusBadRequest, nil)
}

func TestSettingsReset_FP9_F_22_F_24(t *testing.T) {
	e := newSettingsEnv(t)
	got := e.changeSettings("", http.StatusOK, map[string]any{"egressBlockedCIDRs": []string{},
		"userLimits": map[string]any{"workspaces": 1}, "containerDefaults": map[string]any{"cpu": "250m", "memory": "256Mi"}})
	if !got.EgressBlockedCIDRs.Changed || got.EgressBlockedCIDRs.Value == nil || len(got.EgressBlockedCIDRs.Value) != 0 ||
		got.ContainerDefaults.Value.CPU != "250m" {
		t.Errorf("emptied list = %+v", got)
	}
	got = e.changeSettings(got.Version, http.StatusOK, map[string]any{"egressBlockedCIDRs": nil, "userLimits": nil, "containerDefaults": nil})
	if got.EgressBlockedCIDRs.Changed || got.UserLimits.Changed || len(got.EgressBlockedCIDRs.Value) != 2 || got.ContainerDefaults.Value.CPU != "500m" {
		t.Errorf("reset = %+v", got)
	}
	logs := e.logs.String()
	for _, want := range []string{`"setting":"egressBlockedCIDRs","old":"[\"10.0.0.0/8\",\"169.254.0.0/16\"]","new":"[]"`,
		`"admin":"root","setting":"userLimits","old":"{\"workspaces\":1}","new":"{}","reset":true`} {
		if !strings.Contains(logs, want) {
			t.Errorf("the audit log lacks %s:\n%s", want, logs)
		}
	}
}

// readyNamespace marks a user's namespace as ready, which admin routes check.
func readyNamespace(st *idev1alpha1.WorkspaceUserStatus) {
	meta.SetStatusCondition(&st.Conditions, metav1.Condition{
		Type: idev1alpha1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
}
