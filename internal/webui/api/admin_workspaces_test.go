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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// TestAdminWorkspaceAccess_FP8_F_01: only admins reach /api/admin; the owner comes from the path
// there and nowhere else.
func TestAdminWorkspaceAccess_FP8_F_01(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	for _, tt := range []struct {
		actor, method, path string
		body                any
		want                int
	}{
		{"", http.MethodGet, "/api/admin/workspaces", nil, http.StatusUnauthorized},
		{"", http.MethodGet, "/api/admin/users/alice/workspaces", nil, http.StatusUnauthorized},
		{"alice", http.MethodGet, "/api/admin/workspaces", nil, http.StatusForbidden},
		{"alice", http.MethodGet, "/api/admin/events", nil, http.StatusForbidden},
		{"alice", http.MethodGet, "/api/admin/users/alice/workspaces", nil, http.StatusForbidden},
		{"bob", http.MethodGet, "/api/admin/users/alice/workspaces/backend", nil, http.StatusForbidden},
		{"bob", http.MethodPatch, "/api/admin/users/alice/workspaces/backend", UpdateWorkspaceRequest{Running: new(false)}, http.StatusForbidden},
		{"bob", http.MethodPost, "/api/admin/users/alice/workspaces/backend/restart", nil, http.StatusForbidden},
		{"bob", http.MethodDelete, "/api/admin/users/alice/workspaces/backend", nil, http.StatusForbidden},
		{"bob", http.MethodGet, "/api/admin/users/alice/workspaces/backend/diagnostics", nil, http.StatusForbidden},
		{"bob", http.MethodGet, "/api/admin/users/alice/workspaces/backend/yaml", nil, http.StatusForbidden},
		{"bob", http.MethodGet, "/api/admin/users/eve/volumes", nil, http.StatusForbidden},
		{"bob", http.MethodDelete, "/api/admin/users/eve/volumes/old", nil, http.StatusForbidden},
		// A query parameter never selects another owner on the user routes.
		{"bob", http.MethodGet, "/api/workspaces/backend?owner=alice", nil, http.StatusNotFound},
		{"root", http.MethodGet, "/api/admin/users/alice/workspaces/backend", nil, http.StatusOK},
		{"root", http.MethodGet, "/api/admin/users/alice/workspaces/backend/diagnostics", nil, http.StatusOK},
		{"root", http.MethodGet, "/api/admin/users/alice/workspaces/backend/yaml", nil, http.StatusOK},
		{"root", http.MethodGet, "/api/admin/users/bob/workspaces/backend", nil, http.StatusNotFound},
		{"root", http.MethodGet, "/api/admin/users/Not-A-User/workspaces", nil, http.StatusNotFound},
		// A removed user's leftovers stay reachable: the owner need not exist.
		{"root", http.MethodGet, "/api/admin/users/gone/workspaces", nil, http.StatusOK},
	} {
		t.Run(tt.actor+" "+tt.method+" "+tt.path, func(t *testing.T) {
			if rec := e.do(tt.actor, tt.method, tt.path, tt.body); rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
	if !e.workspace("alice", "backend").Spec.Running {
		t.Error("bob stopped alice's workspace through the admin route")
	}

	rec := e.do("root", http.MethodGet, "/api/admin/users/bob/workspaces/backend", nil)
	if msg := rec.Body.String(); !strings.Contains(msg, "bob has no workspace named backend") {
		t.Errorf("message = %s", msg)
	}
	got := decodeBody[WorkspaceResponse](t, e.do("root", http.MethodGet, "/api/admin/users/alice/workspaces/backend", nil))
	if got.Owner != "alice" || got.Name != "backend" || got.StorageExpandable == nil {
		t.Errorf("workspace = %+v", got)
	}
}

// TestAdminListWorkspaces_FP8_F_02 lists the workspaces of all users, sorted by owner and name.
func TestAdminListWorkspaces_FP8_F_02(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	web := workspace("web", "base", baseImage)
	web.Namespace, web.Spec.Owner = naming.Namespace("bob"), "bob"
	stray := workspace("stray", "base", baseImage)
	stray.Namespace = "default"
	for _, ws := range []*idev1alpha1.Workspace{web, stray} {
		if err := e.store.Client.Create(t.Context(), ws); err != nil {
			t.Fatal(err)
		}
	}

	list := decodeBody[[]WorkspaceResponse](t, e.do("root", http.MethodGet, "/api/admin/workspaces", nil))
	got := make([]string, 0, len(list))
	for _, ws := range list {
		got = append(got, ws.Owner+"/"+ws.Name)
	}
	want := "alice/api alice/backend alice/leaving alice/legacy bob/web"
	if strings.Join(got, " ") != want {
		t.Errorf("list = %v, want %s", got, want)
	}

	own := decodeBody[[]WorkspaceResponse](t, e.do("root", http.MethodGet, "/api/admin/users/bob/workspaces", nil))
	if len(own) != 1 || own[0].Name != "web" || own[0].URL != "https://bob-web."+testBase {
		t.Errorf("bob's workspaces = %+v", own)
	}
}

// auditLines returns the audit events of the log as maps.
func auditLines(t *testing.T, e *env) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(e.logs.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if m["audit"] == true {
			out = append(out, m)
		}
	}
	return out
}

// TestAdminManageWorkspace_FP8_F_03_F_06: an admin changes another user's workspace with the same
// checks as the owner, and each change is audited with the admin and the owner.
func TestAdminManageWorkspace_FP8_F_03_F_06(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	base := "/api/admin/users/alice/workspaces/"

	if rec := e.do("root", http.MethodPatch, base+"backend", UpdateWorkspaceRequest{Running: new(false)}); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	if e.workspace("alice", "backend").Spec.Running {
		t.Error("the workspace still runs")
	}
	// The template limits hold for admins as well.
	if rec := e.do("root", http.MethodPatch, base+"api", UpdateWorkspaceRequest{CPU: new("8")}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("cpu above the limit: %d %s", rec.Code, rec.Body)
	}
	// A dry run previews the change and leaves the workspace alone.
	rec := e.do("root", http.MethodPatch, base+"api?dryRun=true", UpdateWorkspaceRequest{CPU: new("2")})
	if p := decodeBody[PreviewResponse](t, rec); p.Before == "" || !strings.Contains(p.After, "cpu: \"2\"") {
		t.Errorf("preview = %+v", p)
	}
	if rec := e.do("root", http.MethodPatch, base+"api", UpdateWorkspaceRequest{CPU: new("2")}); rec.Code != http.StatusOK {
		t.Fatalf("resize: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("root", http.MethodPost, base+"api/restart", nil); rec.Code != http.StatusOK {
		t.Fatalf("restart: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("root", http.MethodDelete, base+"api?deleteData=true", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := e.store.GetWorkspace(t.Context(), "alice", "api"); err == nil || !strings.Contains(err.Error(), k8s.ErrNotFound.Error()) {
		t.Errorf("api still exists: %v", err)
	}
	vols := decodeBody[[]VolumeResponse](t, e.do("root", http.MethodGet, "/api/admin/users/eve/volumes", nil))
	if len(vols) != 1 || vols[0].Name != "old" {
		t.Fatalf("eve's volumes = %+v", vols)
	}
	if rec := e.do("root", http.MethodDelete, "/api/admin/users/eve/volumes/old", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete volume: %d %s", rec.Code, rec.Body)
	}
	// alice's own change is audited without an owner.
	if rec := e.do("alice", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{Running: new(true)}); rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}

	audit := auditLines(t, e)
	got := make([]string, 0, len(audit))
	for _, m := range audit {
		owner, _ := m["owner"].(string)
		got = append(got, m["msg"].(string)+" by "+m["user"].(string)+" for "+owner+": "+m["workspace"].(string))
	}
	want := []string{
		"Workspace changed by root for alice: backend",
		"Workspace changed by root for alice: api",
		"Workspace restarted by root for alice: api",
		"Workspace deleted by root for alice: api",
		"Retained volume deleted by root for eve: old",
		"Workspace changed by alice for : backend",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The audit event carries the change itself, the resources included.
	if resize := audit[1]; resize[fieldCPU] != "2" || resize[fieldMemory] == nil || resize[fieldStorage] == nil {
		t.Errorf("resize audit = %v", resize)
	}
}

// TestAdminEventStream_FP8_F_02: an admin's stream carries the changes of all users and ends when
// the user is no longer an admin.
func TestAdminEventStream_FP8_F_02(t *testing.T) {
	old := HeartbeatInterval
	HeartbeatInterval = 20 * time.Millisecond
	t.Cleanup(func() { HeartbeatInterval = old })

	e, hub := newWorkspaceEnv(t)
	srv := httptest.NewServer(e.mux)
	// Cleanups run last in first out: the streams close before the server waits for them.
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Close)

	root := openStreamAt(t, e, srv, "root", "/api/admin/events")
	var list []WorkspaceResponse
	if err := json.Unmarshal([]byte(root.expect("snapshot").data), &list); err != nil || len(list) != 4 {
		t.Fatalf("snapshot = %v, %v", list, err)
	}

	// Changes of every user namespace arrive; others are ignored.
	hub.Notify("default", "stray")
	hub.Notify(naming.Namespace("bob"), "web")
	if ev := root.expect("delete"); ev.data != `{"name":"web","owner":"bob"}` {
		t.Fatalf("delete = %s", ev.data)
	}
	hub.Notify(naming.Namespace("alice"), "backend")
	var changed WorkspaceResponse
	if err := json.Unmarshal([]byte(root.expect("upsert").data), &changed); err != nil ||
		changed.Owner != "alice" || changed.Name != "backend" {
		t.Fatalf("upsert = %+v, %v", changed, err)
	}

	// Losing the admin role ends the stream at the next heartbeat, without signing out.
	if err := e.store.PatchUser(t.Context(), e.user("root"), func(u *idev1alpha1.WorkspaceUser) {
		u.Spec.Role = idev1alpha1.RoleUser
	}); err != nil {
		t.Fatal(err)
	}
	for {
		ev, ok := root.next()
		if !ok {
			break
		}
		if ev.name == "signout" {
			t.Fatal("a former admin was signed out")
		}
	}
}

// namespaceReady marks the namespaces of users as ready, as the operator does.
func namespaceReady(t *testing.T, e *env, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := e.store.PatchUserStatus(t.Context(), e.user(name), func(st *idev1alpha1.WorkspaceUserStatus) {
			meta.SetStatusCondition(&st.Conditions, metav1.Condition{
				Type: idev1alpha1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready",
			})
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAdminCreateWorkspace_FP8_F_04_F_05: an admin creates a workspace for an enabled user with a
// ready namespace, with the checks of FP-5, and can reuse the user's retained volume.
func TestAdminCreateWorkspace_FP8_F_04_F_05(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	namespaceReady(t, e, "bob", "eve", "alice")
	if err := e.store.PatchUser(t.Context(), e.user("alice"), func(u *idev1alpha1.WorkspaceUser) {
		u.Spec.Disabled = true
	}); err != nil {
		t.Fatal(err)
	}
	req := func(name string) CreateWorkspaceRequest {
		return CreateWorkspaceRequest{Name: name, Template: "python", CPU: "1"}
	}

	for _, tt := range []struct {
		name, actor, owner string
		body               CreateWorkspaceRequest
		want               int
		msg                string
	}{
		{"not an admin", "bob", "bob", req("web"), http.StatusForbidden, "only admins"},
		{"unknown user", "root", "gone", req("web"), http.StatusNotFound, "there is no user named gone"},
		{"disabled user", "root", "alice", req("web"), http.StatusConflict, "alice is disabled"},
		// An admin creating for themselves is the owner: no owner checks, as on /api/workspaces.
		{"admin for themselves", "root", "root", req("web"), http.StatusCreated, ""},
		{"above the limit", "root", "bob", CreateWorkspaceRequest{Name: "web", Template: "python", CPU: "3"},
			http.StatusUnprocessableEntity, "cpu"},
		{"retained volume not chosen", "root", "eve", req("old"), http.StatusConflict, "was kept"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.actor, http.MethodPost, "/api/admin/users/"+tt.owner+"/workspaces", tt.body)
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.msg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.want, tt.msg, rec.Body)
			}
		})
	}

	// A user whose namespace is not ready yet.
	if err := e.store.PatchUserStatus(t.Context(), e.user("bob"), func(st *idev1alpha1.WorkspaceUserStatus) {
		st.Conditions = nil
	}); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("root", http.MethodPost, "/api/admin/users/bob/workspaces", req("web")); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "not ready yet") {
		t.Fatalf("namespace not ready: %d %s", rec.Code, rec.Body)
	}
	namespaceReady(t, e, "bob")

	// The preview stores nothing; the create does, in bob's namespace and owned by bob.
	rec := e.do("root", http.MethodPost, "/api/admin/users/bob/workspaces?dryRun=true", req("web"))
	if p := decodeBody[PreviewResponse](t, rec); p.Workspace.Owner != "bob" || !strings.Contains(p.After, "owner: bob") {
		t.Fatalf("preview = %d %+v", rec.Code, p)
	}
	if _, err := e.store.GetWorkspace(t.Context(), "bob", "web"); err == nil {
		t.Fatal("the dry run stored the workspace")
	}
	rec = e.do("root", http.MethodPost, "/api/admin/users/bob/workspaces", req("web"))
	if got := decodeBody[WorkspaceResponse](t, rec); rec.Code != http.StatusCreated || got.Owner != "bob" ||
		got.URL != "https://bob-web."+testBase {
		t.Fatalf("create = %d %+v", rec.Code, got)
	}
	ws := e.workspace("bob", "web")
	if ws.Spec.Owner != "bob" || ws.Spec.Image != pythonImage || ws.Spec.Resources.CPU.String() != "1" {
		t.Errorf("workspace = %+v", ws.Spec)
	}
	if rec := e.do("root", http.MethodPost, "/api/admin/users/bob/workspaces", req("web")); rec.Code != http.StatusConflict {
		t.Errorf("second create: %d %s", rec.Code, rec.Body)
	}

	// eve's retained volume is reused on request (FP8-F-05).
	body := req("old")
	body.AdoptVolume = true
	if rec := e.do("root", http.MethodPost, "/api/admin/users/eve/workspaces", body); rec.Code != http.StatusCreated {
		t.Fatalf("adopt: %d %s", rec.Code, rec.Body)
	}
	if old := e.workspace("eve", "old"); old.Annotations[idev1alpha1.AnnotationAdoptVolume] != "true" ||
		old.Spec.Storage.String() != "30Gi" {
		t.Errorf("adopted workspace = %+v %+v", old.Annotations, old.Spec.Storage)
	}

	created := 0
	for _, m := range auditLines(t, e) {
		if m["msg"] == "Workspace created" && m["user"] == "root" && m["owner"] != nil {
			created++
		}
	}
	if created != 2 {
		t.Errorf("%d audited creates for other users, want 2", created)
	}
}
