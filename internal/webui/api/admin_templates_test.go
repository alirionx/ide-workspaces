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
	"strconv"
	"strings"
	"testing"

	"github.com/alirionx/ide-workspaces/internal/naming"
)

// newTemplateEnv is newWorkspaceEnv plus the template "chart" from the Helm values.
func newTemplateEnv(t *testing.T) *env {
	t.Helper()
	e, _ := newWorkspaceEnv(t)
	chart := template("chart", baseImage, [3]string{"1", "1Gi", "1Gi"}, [3]string{"2", "2Gi", "2Gi"})
	chart.Labels = map[string]string{naming.LabelManagedBy: managedByHelm}
	if err := e.store.Client.Create(t.Context(), chart); err != nil {
		t.Fatal(err)
	}
	return e
}

func goTemplate() TemplateRequest {
	return TemplateRequest{
		Name: "go", DisplayName: new("Go"), Description: new("Go 1.27 and gopls"), Image: new("ghcr.io/org/devbox-go:1.27@sha256:" + strings.Repeat("a", 64)),
		Defaults: &Resources{CPU: "1", Memory: "2Gi", Storage: "10Gi"},
		Limits:   &Resources{CPU: "4", Memory: "8Gi", Storage: "50Gi"},
		Env:      &[]EnvVar{{Name: "GOFLAGS", Value: "-mod=mod"}},
	}
}

func TestAdminTemplatesAccess_FP8_F_07(t *testing.T) {
	e := newTemplateEnv(t)
	for _, tt := range []struct {
		actor, method, path string
		body                any
		want                int
	}{
		{"", http.MethodGet, "/api/admin/templates", nil, http.StatusUnauthorized},
		{"alice", http.MethodGet, "/api/admin/templates", nil, http.StatusForbidden},
		{"alice", http.MethodPost, "/api/admin/templates", goTemplate(), http.StatusForbidden},
		{"alice", http.MethodPatch, "/api/admin/templates/python", TemplateRequest{Deprecated: new(true)}, http.StatusForbidden},
		{"alice", http.MethodDelete, "/api/admin/templates/python", nil, http.StatusForbidden},
		{"root", http.MethodGet, "/api/admin/templates", nil, http.StatusOK},
	} {
		t.Run(tt.actor+" "+tt.method+" "+tt.path, func(t *testing.T) {
			if rec := e.do(tt.actor, tt.method, tt.path, tt.body); rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
	if _, err := e.store.GetTemplate(t.Context(), "python"); err != nil {
		t.Errorf("alice deleted python: %v", err)
	}
}

func TestAdminListTemplates_FP8_F_07(t *testing.T) {
	e := newTemplateEnv(t)
	list := decodeBody[[]AdminTemplateResponse](t, e.do("root", http.MethodGet, "/api/admin/templates", nil))
	got := make([]string, 0, len(list))
	for _, tm := range list {
		got = append(got, tm.Name+":"+map[bool]string{true: "helm", false: "ui"}[tm.ManagedByHelm]+":"+
			strconv.Itoa(tm.Workspaces))
	}
	// base is used by backend, api and leaving; legacy refers to a removed template.
	if want := "base:ui:3 chart:helm:0 python:ui:0"; strings.Join(got, " ") != want {
		t.Errorf("templates = %v, want %s", got, want)
	}
}

func TestAdminCreateTemplate_FP8_F_07(t *testing.T) {
	e := newTemplateEnv(t)
	with := func(change func(*TemplateRequest)) TemplateRequest {
		r := goTemplate()
		change(&r)
		return r
	}
	for _, tt := range []struct {
		name string
		body TemplateRequest
		want int
		msg  string
	}{
		{"bad name", with(func(r *TemplateRequest) { r.Name = "Go" }), http.StatusUnprocessableEntity, "template name"},
		{"no image", with(func(r *TemplateRequest) { r.Image = nil }), http.StatusUnprocessableEntity, "image is required"},
		{"bad image", with(func(r *TemplateRequest) { r.Image = new("Not An Image") }), http.StatusUnprocessableEntity, "not an image reference"},
		{"empty display name", with(func(r *TemplateRequest) { r.DisplayName = new(" ") }), http.StatusUnprocessableEntity, "display name"},
		{"missing limit", with(func(r *TemplateRequest) { r.Limits.Memory = "" }), http.StatusUnprocessableEntity, "limits.memory is required"},
		{"zero cpu", with(func(r *TemplateRequest) { r.Defaults.CPU = "0" }), http.StatusUnprocessableEntity, "greater than 0"},
		{"default above limit", with(func(r *TemplateRequest) { r.Defaults.Storage = "60Gi" }), http.StatusUnprocessableEntity, "exceeds the limit"},
		{"bad env name", with(func(r *TemplateRequest) { r.Env = &[]EnvVar{{Name: "1X"}} }), http.StatusUnprocessableEntity, "environment variable name"},
		{"env twice", with(func(r *TemplateRequest) { r.Env = &[]EnvVar{{Name: "A"}, {Name: "A"}} }), http.StatusUnprocessableEntity, "set twice"},
		{"name taken", with(func(r *TemplateRequest) { r.Name = "base" }), http.StatusConflict, "taken"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do("root", http.MethodPost, "/api/admin/templates", tt.body)
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.msg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.want, tt.msg, rec.Body)
			}
		})
	}

	rec := e.do("root", http.MethodPost, "/api/admin/templates", goTemplate())
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusCreated || got.Name != "go" ||
		got.ManagedByHelm || len(got.Env) != 1 {
		t.Fatalf("create = %d %+v", rec.Code, got)
	}
	created, err := e.store.GetTemplate(t.Context(), "go")
	if err != nil || created.Spec.Limits.CPU.String() != "4" || created.Spec.Env[0].Name != "GOFLAGS" {
		t.Fatalf("stored = %+v, %v", created, err)
	}
	// Users can pick it at once.
	if rec := e.do("alice", http.MethodPost, "/api/workspaces", CreateWorkspaceRequest{Name: "tool", Template: "go"}); rec.Code != http.StatusCreated {
		t.Errorf("workspace from the new template: %d %s", rec.Code, rec.Body)
	}
}

// TestDeprecateTemplate_FP8_F_09: a deprecated template is hidden and refused for new workspaces
// and switches; workspaces that use it keep working.
func TestDeprecateTemplate_FP8_F_09(t *testing.T) {
	e := newTemplateEnv(t)
	if rec := e.do("root", http.MethodPatch, "/api/admin/templates/python", TemplateRequest{Deprecated: new(true)}); rec.Code != http.StatusOK {
		t.Fatalf("deprecate python: %d %s", rec.Code, rec.Body)
	}
	// Users still see it, marked, for the limits of the workspaces using it.
	for _, tm := range decodeBody[[]TemplateResponse](t, e.do("alice", http.MethodGet, "/api/templates", nil)) {
		if tm.Deprecated != (tm.Name == "python") {
			t.Errorf("template %s deprecated = %v", tm.Name, tm.Deprecated)
		}
	}
	if rec := e.do("alice", http.MethodPost, "/api/workspaces", CreateWorkspaceRequest{Name: "py", Template: "python"}); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "deprecated") {
		t.Errorf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("alice", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{Template: new("python")}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("switch: %d %s", rec.Code, rec.Body)
	}

	// base is in use: its workspaces keep running, show the hint and stay changeable.
	if rec := e.do("root", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{Deprecated: new(true)}); rec.Code != http.StatusOK {
		t.Fatalf("deprecate base: %d %s", rec.Code, rec.Body)
	}
	rec := e.do("alice", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{CPU: new("2")})
	if got := decodeBody[WorkspaceResponse](t, rec); rec.Code != http.StatusOK || !got.TemplateDeprecated || got.Resources.CPU != "2" {
		t.Fatalf("resize on a deprecated template = %d %+v", rec.Code, got)
	}

	// Restoring offers it again.
	if rec := e.do("root", http.MethodPatch, "/api/admin/templates/python", TemplateRequest{Deprecated: new(false)}); rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("alice", http.MethodPost, "/api/workspaces", CreateWorkspaceRequest{Name: "py", Template: "python"}); rec.Code != http.StatusCreated {
		t.Errorf("create after restore: %d %s", rec.Code, rec.Body)
	}
}

func TestAdminUpdateDeleteTemplate_FP8_F_07_F_08(t *testing.T) {
	e := newTemplateEnv(t)
	for _, tt := range []struct {
		name, method, path string
		body               any
		want               int
		msg                string
	}{
		{"change helm template", http.MethodPatch, "/api/admin/templates/chart", TemplateRequest{DisplayName: new("X")}, http.StatusConflict, "managed by Helm"},
		{"deprecate helm template", http.MethodPatch, "/api/admin/templates/chart", TemplateRequest{Deprecated: new(true)}, http.StatusConflict, "managed by Helm"},
		{"delete helm template", http.MethodDelete, "/api/admin/templates/chart", nil, http.StatusConflict, "managed by Helm"},
		{"unknown template", http.MethodPatch, "/api/admin/templates/nope", TemplateRequest{DisplayName: new("X")}, http.StatusNotFound, "no template named nope"},
		{"default above the existing limit", http.MethodPatch, "/api/admin/templates/python",
			TemplateRequest{Defaults: &Resources{CPU: "3", Memory: "1Gi", Storage: "5Gi"}}, http.StatusUnprocessableEntity, "exceeds the limit"},
		{"template in use", http.MethodDelete, "/api/admin/templates/base", nil, http.StatusConflict, "used by 3 workspace(s)"},
		{"delete unknown", http.MethodDelete, "/api/admin/templates/nope", nil, http.StatusNotFound, "no template named nope"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do("root", tt.method, tt.path, tt.body)
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.msg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.want, tt.msg, rec.Body)
			}
		})
	}

	rec := e.do("root", http.MethodPatch, "/api/admin/templates/python", TemplateRequest{
		DisplayName: new("Python 3.13"), Image: new("registry.test/python:2"), Env: &[]EnvVar{},
	})
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusOK || got.DisplayName != "Python 3.13" ||
		got.Image != "registry.test/python:2" || got.Limits.CPU != "2" {
		t.Fatalf("change = %d %+v", rec.Code, got)
	}
	if rec := e.do("root", http.MethodDelete, "/api/admin/templates/python", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := e.store.GetTemplate(t.Context(), "python"); err == nil {
		t.Error("python still exists")
	}

	audit := auditLines(t, e)
	got := make([]string, 0, len(audit))
	for _, m := range audit {
		got = append(got, m["msg"].(string)+" "+m["template"].(string)+" by "+m["user"].(string))
	}
	if want := "Template changed python by root\nTemplate deleted python by root"; strings.Join(got, "\n") != want {
		t.Errorf("audit =\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}
