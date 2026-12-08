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

package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/alirionx/ide-workspaces/internal/webui/api"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

func testStatic() fstest.MapFS {
	return fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html><title>ide-workspaces</title>")},
		"assets/app-1a2b.js": {Data: []byte("console.log('app')")},
		"favicon.svg":        {Data: []byte("<svg/>")},
	}
}

func TestRoutes(t *testing.T) {
	srv := New(testStatic(), slog.New(slog.DiscardHandler))

	const indexTitle = "<title>ide-workspaces</title>"
	tests := []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantType    string
		wantBody    string
		wantCaching string
	}{
		{name: "liveness probe (FP0-F-03)", method: http.MethodGet, path: "/healthz",
			wantStatus: http.StatusOK, wantBody: "ok"},
		{name: "readiness probe (FP0-F-03)", method: http.MethodGet, path: "/readyz",
			wantStatus: http.StatusOK, wantBody: "ok"},
		{name: "api health (FP0-F-03)", method: http.MethodGet, path: "/api/health",
			wantStatus: http.StatusOK, wantType: "application/json", wantBody: `"status":"ok"`},
		{name: "unknown api path is a JSON 404", method: http.MethodGet, path: "/api/nope",
			wantStatus: http.StatusNotFound, wantType: "application/json", wantBody: `"error":"not found"`},
		{name: "api health with another method is a JSON 404", method: http.MethodPost, path: "/api/health",
			wantStatus: http.StatusNotFound, wantType: "application/json"},
		{name: "root serves index.html", method: http.MethodGet, path: "/",
			wantStatus: http.StatusOK, wantType: "text/html", wantBody: indexTitle, wantCaching: "no-cache"},
		{name: "client-side route falls back to index.html", method: http.MethodGet, path: "/workspaces/backend",
			wantStatus: http.StatusOK, wantType: "text/html", wantBody: indexTitle},
		{name: "hashed asset is cached", method: http.MethodGet, path: "/assets/app-1a2b.js",
			wantStatus: http.StatusOK, wantBody: "console.log", wantCaching: "public, max-age=31536000, immutable"},
		{name: "static file in the root", method: http.MethodGet, path: "/favicon.svg",
			wantStatus: http.StatusOK, wantBody: "<svg/>"},
		{name: "missing asset is a 404", method: http.MethodGet, path: "/assets/missing.js",
			wantStatus: http.StatusNotFound},
		{name: "SPA rejects writes", method: http.MethodPost, path: "/",
			wantStatus: http.StatusMethodNotAllowed},
		{name: "unclean path is redirected to its clean form", method: http.MethodGet, path: "/../../etc/passwd",
			wantStatus: http.StatusTemporaryRedirect},
		{name: "files outside the SPA are never served", method: http.MethodGet, path: "/etc/passwd",
			wantStatus: http.StatusOK, wantType: "text/html", wantBody: indexTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			res := rec.Result()
			body, _ := io.ReadAll(res.Body)

			if res.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", res.StatusCode, tt.wantStatus, body)
			}
			if tt.wantType != "" && !strings.HasPrefix(res.Header.Get("Content-Type"), tt.wantType) {
				t.Errorf("Content-Type = %q, want prefix %q", res.Header.Get("Content-Type"), tt.wantType)
			}
			if tt.wantBody != "" && !strings.Contains(string(body), tt.wantBody) {
				t.Errorf("body = %q, want it to contain %q", body, tt.wantBody)
			}
			if tt.wantCaching != "" && res.Header.Get("Cache-Control") != tt.wantCaching {
				t.Errorf("Cache-Control = %q, want %q", res.Header.Get("Cache-Control"), tt.wantCaching)
			}
			if res.Header.Get("Content-Security-Policy") == "" || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
				res.Header.Get("Strict-Transport-Security") == "" {
				t.Errorf("security headers missing: %v", res.Header)
			}
		})
	}
}

func TestHealthBody(t *testing.T) {
	srv := New(testStatic(), slog.New(slog.DiscardHandler))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))

	var got HealthResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Status != "ok" || got.Version == "" {
		t.Errorf("health = %+v, want status ok and a version", got)
	}
}

func TestSPANotBuilt(t *testing.T) {
	srv := New(fstest.MapFS{}, slog.New(slog.DiscardHandler))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "make web") {
		t.Errorf("got %d %q, want 404 with a hint to run make web", rec.Code, rec.Body.String())
	}
}

// TestUnauthenticatedAPI checks that every API path except health and sign-in needs a session
// (FP-4 acceptance criterion), also unknown ones.
func TestUnauthenticatedAPI(t *testing.T) {
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	store := &k8s.Store{Client: fake.NewClientBuilder().WithScheme(scheme).Build(), SystemNamespace: "ide-system"}
	codec, err := auth.NewCodec([]byte(strings.Repeat("k", auth.MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	svc, err := auth.NewService(auth.Config{BaseDomain: "ide.example.test"}, store, codec, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(testStatic(), log, WithAuth(svc), WithRoutes(api.NewUsers(store, svc, log)))

	for path, want := range map[string]int{
		"/api/health":      http.StatusOK,
		"/api/auth/config": http.StatusOK,
		"/api/me":          http.StatusUnauthorized,
		"/api/users":       http.StatusUnauthorized,
		"/api/users/alice": http.StatusUnauthorized,
		"/api/nope":        http.StatusUnauthorized,
		"/api/workspaces":  http.StatusUnauthorized,
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}
