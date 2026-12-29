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
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// newIdleEnv adds the templates "timed" (default 60 minutes), "bounded" (30, at most 120), and
// alice's workspaces "own" of timed and "capped" of bounded with a timeout above the maximum.
func newIdleEnv(t *testing.T) *env {
	t.Helper()
	e, _ := newWorkspaceEnv(t)
	timed := template("timed", baseImage, [3]string{"1", "2Gi", "10Gi"}, [3]string{"4", "8Gi", "50Gi"})
	timed.Spec.IdleTimeout = &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 60}
	bounded := template("bounded", baseImage, [3]string{"1", "2Gi", "10Gi"}, [3]string{"4", "8Gi", "50Gi"})
	bounded.Spec.IdleTimeout = &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 30, MaxMinutes: new(int32(120))}
	for _, tmpl := range []*idev1alpha1.WorkspaceTemplate{timed, bounded} {
		if err := e.store.Client.Create(t.Context(), tmpl); err != nil {
			t.Fatal(err)
		}
	}
	own, capped := workspace("own", "timed", baseImage), workspace("capped", "bounded", baseImage)
	own.Spec.IdleTimeoutMinutes, capped.Spec.IdleTimeoutMinutes = new(int32(45)), new(int32(600))
	for _, ws := range []*idev1alpha1.Workspace{own, capped} {
		if err := e.store.CreateWorkspace(t.Context(), ws, false); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestIdleTimeoutOfWorkspaces_FP7_F_02(t *testing.T) {
	create := func(tmpl string, minutes *int32) CreateWorkspaceRequest {
		return CreateWorkspaceRequest{Name: "web", Template: tmpl, IdleTimeoutMinutes: minutes}
	}
	change := func(minutes int32) UpdateWorkspaceRequest {
		return UpdateWorkspaceRequest{IdleTimeoutMinutes: &minutes}
	}
	tests := []struct {
		name, method, path string
		body               any
		wantCode           int
		wantMsg            string
		ws                 string
		want               int32 // 0: unset
	}{
		{name: "the template's default", method: http.MethodPost, body: create("timed", nil), wantCode: 201, ws: "web", want: 60},
		{name: "no default", method: http.MethodPost, body: create("base", nil), wantCode: 201, ws: "web"},
		{name: "own value without a default", method: http.MethodPost, body: create("base", new(int32(90))), wantCode: 201, ws: "web", want: 90},
		{name: "switched off", method: http.MethodPost, body: create("timed", new(int32(0))), wantCode: 201, ws: "web"},
		{name: "up to the maximum", method: http.MethodPost, body: create("bounded", new(int32(120))), wantCode: 201, ws: "web", want: 120},
		{name: "above the maximum", method: http.MethodPost, body: create("bounded", new(int32(121))), wantCode: 422, wantMsg: "exceed the maximum 120"},
		{name: "off despite a maximum", method: http.MethodPost, body: create("bounded", new(int32(0))), wantCode: 422, wantMsg: "cannot be switched off"},
		{name: "too short", method: http.MethodPost, body: create("base", new(int32(4))), wantCode: 422, wantMsg: "5 to 10080 minutes"},
		{name: "too long", method: http.MethodPost, body: create("base", new(int32(10081))), wantCode: 422, wantMsg: "5 to 10080 minutes"},
		{name: "negative", method: http.MethodPost, body: create("base", new(int32(-60))), wantCode: 422, wantMsg: "5 to 10080 minutes"},

		{name: "change", method: http.MethodPatch, path: "/own", body: change(240), wantCode: 200, ws: "own", want: 240},
		{name: "change to off", method: http.MethodPatch, path: "/own", body: change(0), wantCode: 200, ws: "own"},
		{name: "change above the maximum", method: http.MethodPatch, path: "/capped", body: change(300), wantCode: 422, wantMsg: "exceed the maximum"},
		{name: "change to off despite a maximum", method: http.MethodPatch, path: "/capped", body: change(0), wantCode: 422, wantMsg: "cannot be switched off"},
		{name: "another change keeps it", method: http.MethodPatch, path: "/capped",
			body: UpdateWorkspaceRequest{Running: new(false)}, wantCode: 200, ws: "capped", want: 600},
		{name: "a template switch keeps it", method: http.MethodPatch, path: "/own",
			body: UpdateWorkspaceRequest{Template: new("bounded")}, wantCode: 200, ws: "own", want: 45},
		{name: "a switch with a value above the new maximum", method: http.MethodPatch, path: "/own",
			body: UpdateWorkspaceRequest{Template: new("bounded"), IdleTimeoutMinutes: new(int32(240))}, wantCode: 422, wantMsg: "exceed the maximum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newIdleEnv(t)
			rec := e.do("alice", tt.method, "/api/workspaces"+tt.path, tt.body)
			if rec.Code != tt.wantCode || !strings.Contains(rec.Body.String(), tt.wantMsg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.wantCode, tt.wantMsg, rec.Body)
			}
			if tt.ws == "" {
				return
			}
			got := e.workspace("alice", tt.ws).Spec.IdleTimeoutMinutes
			if (got == nil) != (tt.want == 0) || (got != nil && *got != tt.want) {
				t.Errorf("idleTimeoutMinutes = %v, want %d", got, tt.want)
			}
		})
	}
}

// TestIdleTimeoutTemplateGone_FP7_F_02: without its template a workspace has no bounds.
func TestIdleTimeoutTemplateGone_FP7_F_02(t *testing.T) {
	e := newIdleEnv(t)
	tmpl, err := e.store.GetTemplate(t.Context(), "bounded")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.DeleteTemplate(t.Context(), tmpl); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("alice", http.MethodPatch, "/api/workspaces/capped", UpdateWorkspaceRequest{IdleTimeoutMinutes: new(int32(0))}); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
}

func TestIdleOfWorkspaceResponse_FP7_F_14(t *testing.T) {
	at := metav1.NewTime(time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC))
	stopped := &idev1alpha1.IdleStatus{TimeoutMinutes: 60, LastActivity: &at, StoppedAt: &at}
	tests := []struct {
		name    string
		running bool
		own     *int32
		status  *idev1alpha1.IdleStatus
		limit   *int32
		want    string
	}{
		{name: "none", running: true, want: `null`},
		{name: "own", running: true, own: new(int32(60)), want: `{"timeoutMinutes":60}`},
		{name: "the last use is not shown", running: true, own: new(int32(60)),
			status: &idev1alpha1.IdleStatus{TimeoutMinutes: 60, LastActivity: &at}, want: `{"timeoutMinutes":60}`},
		{name: "capped by the template", running: true, own: new(int32(600)), limit: new(int32(120)), want: `{"timeoutMinutes":120}`},
		{name: "unknown use", running: true, own: new(int32(60)),
			status: &idev1alpha1.IdleStatus{TimeoutMinutes: 60, Message: "unknown"}, want: `{"timeoutMinutes":60,"message":"unknown"}`},
		{name: "stopped by the operator", own: new(int32(90)), status: stopped,
			want: `{"timeoutMinutes":90,"stoppedAt":"2026-12-29T10:00:00Z","stoppedAfterMinutes":60}`},
		{name: "started again", running: true, own: new(int32(60)), status: stopped, want: `{"timeoutMinutes":60}`},
		{name: "stopped, then switched off", status: stopped,
			want: `{"timeoutMinutes":0,"stoppedAt":"2026-12-29T10:00:00Z","stoppedAfterMinutes":60}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := workspace("x", "base", baseImage)
			ws.Spec.Running, ws.Spec.IdleTimeoutMinutes, ws.Status.Idle = tt.running, tt.own, tt.status
			tmpl := &idev1alpha1.WorkspaceTemplate{}
			if tt.limit != nil {
				tmpl.Spec.IdleTimeout = &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 5, MaxMinutes: tt.limit}
			}
			got, err := json.Marshal(idleResponse(ws, tmpl))
			if err != nil || string(got) != tt.want {
				t.Errorf("idle = %s, %v, want %s", got, err, tt.want)
			}
		})
	}
}

func TestIdleTimeoutOfTemplates_FP7_F_01(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	for _, tt := range []struct {
		name string
		idle IdleTimeout
		msg  string
	}{
		{"no default", IdleTimeout{MaxMinutes: 60}, "default time without use must be 5 to 10080"},
		{"maximum too long", IdleTimeout{DefaultMinutes: 60, MaxMinutes: 20000}, "longest time without use must be"},
		{"default above the maximum", IdleTimeout{DefaultMinutes: 60, MaxMinutes: 30}, "exceeds the longest one"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := goTemplate()
			req.IdleTimeout = IdleTimeoutField{Set: true, Value: &tt.idle}
			rec := e.do("root", http.MethodPost, "/api/admin/templates", req)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tt.msg) {
				t.Fatalf("status = %d, want 422 with %q: %s", rec.Code, tt.msg, rec.Body)
			}
		})
	}

	req := goTemplate()
	want := IdleTimeout{DefaultMinutes: 60, MaxMinutes: 480}
	req.IdleTimeout = IdleTimeoutField{Set: true, Value: &want}
	rec := e.do("root", http.MethodPost, "/api/admin/templates", req)
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusCreated || got.IdleTimeout == nil || *got.IdleTimeout != want {
		t.Fatalf("create = %d %+v", rec.Code, got.IdleTimeout)
	}
	// A change without idleTimeout keeps it; null removes it.
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/go", TemplateRequest{DisplayName: new("Go 2")})
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusOK || got.IdleTimeout == nil {
		t.Fatalf("another change = %d %+v", rec.Code, got.IdleTimeout)
	}
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/go", map[string]any{"idleTimeout": nil})
	if got := decodeBody[AdminTemplateResponse](t, rec); rec.Code != http.StatusOK || got.IdleTimeout != nil {
		t.Fatalf("remove = %d %+v", rec.Code, got.IdleTimeout)
	}
}
