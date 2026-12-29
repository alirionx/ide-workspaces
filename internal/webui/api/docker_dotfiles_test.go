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
	"net/http"
	"strings"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
)

const dotfiles = "https://github.com/alice/dotfiles.git"

func docker(cpu, memory string) *idev1alpha1.DockerSpec {
	return &idev1alpha1.DockerSpec{CPU: q(cpu), Memory: q(memory)}
}

// newDockerEnv adds the template "dock" with Docker (2 CPU, 4Gi) and alice's workspace "box" of
// it, created when the template's Docker had 1 CPU, so an update is available.
func newDockerEnv(t *testing.T) *env {
	t.Helper()
	e, _ := newWorkspaceEnv(t)
	dock := template("dock", baseImage, [3]string{"1", "2Gi", "10Gi"}, [3]string{"4", "8Gi", "50Gi"})
	dock.Spec.Docker = docker("2", "4Gi")
	box := workspace("box", "dock", baseImage)
	box.Spec.Docker = docker("1", "4Gi")
	if err := e.store.Client.Create(t.Context(), dock); err != nil {
		t.Fatal(err)
	}
	// As the web UI creates it, so its later applies own the fields set here (FP12-F-02).
	if err := e.store.CreateWorkspace(t.Context(), box, false); err != nil {
		t.Fatal(err)
	}
	box.Status.UpdateAvailable = true
	if err := e.store.Client.Status().Update(t.Context(), box); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDockerTemplates_FP12_F_01(t *testing.T) {
	e := newDockerEnv(t)
	for _, tt := range []struct {
		name   string
		docker *DockerResources
		want   int
		msg    string
	}{
		{"memory missing", &DockerResources{CPU: "2"}, http.StatusUnprocessableEntity, "docker.memory is required"},
		{"zero cpu", &DockerResources{CPU: "0", Memory: "4Gi"}, http.StatusUnprocessableEntity, "docker.cpu must be greater than 0"},
		{"memory without unit", &DockerResources{CPU: "2", Memory: "4"}, http.StatusUnprocessableEntity, "docker.memory 4 is too small"},
		{"not a quantity", &DockerResources{CPU: "2", Memory: "lots"}, http.StatusUnprocessableEntity, "docker.memory"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := goTemplate()
			req.Docker = DockerField{Set: true, Value: tt.docker}
			rec := e.do("root", http.MethodPost, "/api/admin/templates", req)
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.msg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.want, tt.msg, rec.Body)
			}
		})
	}

	req := goTemplate()
	req.Docker = DockerField{Set: true, Value: &DockerResources{CPU: "2", Memory: "4Gi"}}
	rec := e.do("root", http.MethodPost, "/api/admin/templates", req)
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusCreated || got.Docker == nil ||
		*got.Docker != (DockerResources{CPU: "2", Memory: "4Gi"}) {
		t.Fatalf("create = %d %+v", rec.Code, got.Docker)
	}

	// Users see the template's Docker setting in the wizard (FP12-F-06).
	rec = e.do("bob", http.MethodGet, "/api/templates", nil)
	var found bool
	for _, tmpl := range decodeBody[[]TemplateResponse](t, rec) {
		if tmpl.Name == "go" {
			found = tmpl.Docker != nil && tmpl.Docker.Memory == "4Gi"
		}
		if tmpl.Name == "base" && tmpl.Docker != nil {
			t.Errorf("base has Docker: %+v", tmpl.Docker)
		}
	}
	if !found {
		t.Errorf("GET /api/templates lacks Docker of go: %s", rec.Body)
	}

	// A change without docker keeps it; null removes it.
	if rec := e.do("root", http.MethodPatch, "/api/admin/templates/go", TemplateRequest{DisplayName: new("Go 2")}); rec.Code != http.StatusOK {
		t.Fatalf("change: %d %s", rec.Code, rec.Body)
	}
	if tmpl, _ := e.store.GetTemplate(t.Context(), "go"); tmpl.Spec.Docker == nil {
		t.Error("a change without docker removed it")
	}
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/go", map[string]any{"docker": nil})
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusOK || got.Docker != nil {
		t.Fatalf("disable = %d %+v", rec.Code, got.Docker)
	}
}

func TestDockerAndDotfilesOfWorkspaces_FP12_F_02_F_07(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		path     string
		body     any
		wantCode int
		check    func(t *testing.T, e *env)
	}{
		{name: "create copies Docker and takes dotfiles", method: http.MethodPost, path: "/api/workspaces",
			body:     CreateWorkspaceRequest{Name: "web", Template: "dock", DotfilesRepo: " " + dotfiles + " "},
			wantCode: http.StatusCreated, check: func(t *testing.T, e *env) {
				ws := e.workspace("alice", "web")
				if ws.Spec.Docker == nil || ws.Spec.Docker.CPU.String() != "2" || ws.Spec.DotfilesRepo != dotfiles {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "create without Docker", method: http.MethodPost, path: "/api/workspaces",
			body: CreateWorkspaceRequest{Name: "web", Template: "base"}, wantCode: http.StatusCreated,
			check: func(t *testing.T, e *env) {
				if ws := e.workspace("alice", "web"); ws.Spec.Docker != nil || ws.Spec.DotfilesRepo != "" {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "dotfiles over http", method: http.MethodPost, path: "/api/workspaces",
			body:     CreateWorkspaceRequest{Name: "web", Template: "base", DotfilesRepo: "http://github.com/a/dotfiles"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "switch to a Docker template", method: http.MethodPatch, path: "/api/workspaces/backend",
			body: UpdateWorkspaceRequest{Template: new("dock")}, wantCode: http.StatusOK,
			check: func(t *testing.T, e *env) {
				if ws := e.workspace("alice", "backend"); ws.Spec.Docker == nil || ws.Spec.Docker.CPU.String() != "2" {
					t.Errorf("docker = %+v", ws.Spec.Docker)
				}
			}},
		{name: "switch away from Docker", method: http.MethodPatch, path: "/api/workspaces/box",
			body: UpdateWorkspaceRequest{Template: new("base")}, wantCode: http.StatusOK,
			check: func(t *testing.T, e *env) {
				if ws := e.workspace("alice", "box"); ws.Spec.Docker != nil {
					t.Errorf("docker = %+v", ws.Spec.Docker)
				}
			}},
		{name: "the update copies a changed Docker setting with the same image", method: http.MethodPatch,
			path: "/api/workspaces/box", body: UpdateWorkspaceRequest{Image: new(baseImage)}, wantCode: http.StatusOK,
			check: func(t *testing.T, e *env) {
				if ws := e.workspace("alice", "box"); ws.Spec.Docker == nil || ws.Spec.Docker.CPU.String() != "2" {
					t.Errorf("docker = %+v", ws.Spec.Docker)
				}
			}},
		{name: "other changes keep the Docker setting", method: http.MethodPatch, path: "/api/workspaces/box",
			body: UpdateWorkspaceRequest{CPU: new("2")}, wantCode: http.StatusOK,
			check: func(t *testing.T, e *env) {
				if ws := e.workspace("alice", "box"); ws.Spec.Docker == nil || ws.Spec.Docker.CPU.String() != "1" {
					t.Errorf("docker = %+v", ws.Spec.Docker)
				}
			}},
		{name: "details show Docker", method: http.MethodGet, path: "/api/workspaces/box", wantCode: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newDockerEnv(t)
			rec := e.do("alice", tt.method, tt.path, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.method != http.MethodPost && rec.Code == http.StatusOK {
				if got := decodeBody[WorkspaceResponse](t, rec); tt.path == "/api/workspaces/box" && tt.method == http.MethodGet &&
					(got.Docker == nil || got.Docker.CPU != "1") {
					t.Errorf("response docker = %+v", got.Docker)
				}
			}
			if tt.check != nil {
				tt.check(t, e)
			}
		})
	}
}

func TestUpdateMe_FP12_F_08(t *testing.T) {
	e := newEnv(t)
	mustChange := e.user("bob")
	if err := e.store.PatchUserStatus(t.Context(), mustChange, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.MustChangePassword = true
	}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		actor string
		body  any
		want  int
		repo  string
	}{
		{"not signed in", "", UpdateMeRequest{DotfilesRepo: new(dotfiles)}, http.StatusUnauthorized, ""},
		{"password change pending", "bob", UpdateMeRequest{DotfilesRepo: new(dotfiles)}, http.StatusForbidden, ""},
		{"over http", "alice", UpdateMeRequest{DotfilesRepo: new("http://github.com/alice/dotfiles")}, http.StatusUnprocessableEntity, ""},
		{"with credentials", "alice", UpdateMeRequest{DotfilesRepo: new("https://a:b@github.com/alice/dotfiles")}, //nolint:gosec // G101: a refused example URL
			http.StatusUnprocessableEntity, ""},
		{"unknown field", "alice", map[string]string{"role": "admin"}, http.StatusBadRequest, ""},
		{"set", "alice", UpdateMeRequest{DotfilesRepo: new(" " + dotfiles)}, http.StatusOK, dotfiles},
		{"left out keeps it", "alice", UpdateMeRequest{}, http.StatusOK, dotfiles},
		{"empty removes it", "alice", UpdateMeRequest{DotfilesRepo: new("")}, http.StatusOK, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.actor, http.MethodPatch, "/api/me", tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if rec.Code != http.StatusOK {
				return
			}
			if got := decodeBody[auth.MeResponse](t, rec); got.Username != tt.actor || got.DotfilesRepo != tt.repo {
				t.Errorf("response = %+v", got)
			}
			if got := e.user(tt.actor).Spec.DotfilesRepo; got != tt.repo {
				t.Errorf("stored dotfilesRepo = %q, want %q", got, tt.repo)
			}
		})
	}
	if bob := e.user("bob"); bob.Spec.DotfilesRepo != "" {
		t.Errorf("bob's setting changed: %q", bob.Spec.DotfilesRepo)
	}

	// Admins see the setting, to prefill it for a workspace they create for the user.
	e.do("alice", http.MethodPatch, "/api/me", UpdateMeRequest{DotfilesRepo: new(dotfiles)})
	rec := e.do("root", http.MethodGet, "/api/users/alice", nil)
	if got := decodeBody[UserResponse](t, rec); got.DotfilesRepo != dotfiles {
		t.Errorf("admin view = %+v", got)
	}
}

// TestRemoveFieldsSetAtCreation_FP12_F_02: fields the wizard set at creation can be removed by a
// later change, such as Docker by a switch to a template without it, or a cleared Git repository.
func TestRemoveFieldsSetAtCreation_FP12_F_02(t *testing.T) {
	e := newDockerEnv(t)
	rec := e.do("alice", http.MethodPost, "/api/workspaces",
		CreateWorkspaceRequest{Name: "web", Template: "dock", GitRepo: "https://git.test/a.git"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("alice", http.MethodPatch, "/api/workspaces/web", UpdateWorkspaceRequest{Template: new("base"), GitRepo: new("")})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch: %d %s", rec.Code, rec.Body)
	}
	if ws := e.workspace("alice", "web"); ws.Spec.Docker != nil || ws.Spec.GitRepo != "" || ws.Spec.Template != "base" {
		t.Errorf("spec = %+v", ws.Spec)
	}
}
