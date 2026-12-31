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
	"net/http/httptest"
	"strings"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/features"
)

const featureIndex = `{"collections": [{"sourceInformation": {"maintainer": "Spec"}, "features": [
  {"id": "ghcr.io/devcontainers/features/node", "version": "2.1.2", "majorVersion": "2", "name": "Node.js",
   "options": {"version": {"type": "string", "proposals": ["22"], "default": "lts"}}}]}]}`

func TestFeatures_FP18_F_13(t *testing.T) {
	up := true
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(featureIndex))
	}))
	defer src.Close()
	catalog := func() *features.Catalog { return &features.Catalog{URL: src.URL, HTTP: src.Client()} }

	const search, info = "/api/features", "/api/features/info"
	for _, tt := range []struct {
		name, user, path string
		off, down        bool
		code             int
		body             string
	}{
		{"search", "mia", search + "?q=node", false, false, 200, `"total":1,"hits":[{"id":"ghcr.io/devcontainers/features/node"`},
		{"hits have no options", "root", search + "?q=node", false, false, 200, `"official":true}]}`},
		{"no hit", "mia", search + "?q=nothing", false, false, 200, `{"enabled":true,"total":0,"hits":[]}`},
		{"no text", "mia", search, false, true, 200, `{"enabled":true,"total":0,"hits":[]}`},
		{"long text", "mia", search + "?q=" + strings.Repeat("a", 201), false, false, 422, "200 characters"},
		{"user", "alice", search + "?q=node", false, false, 403, ""},
		{"info", "mia", info + "?id=ghcr.io/devcontainers/features/node:1", false, false, 200, `"options":[{"name":"version","type":"string","default":"lts","values":["22"]}]`},
		{"info of an unknown Feature", "mia", info + "?id=ghcr.io/a/b/c", false, false, 404, "does not have this Feature"},
		{"info as a user", "alice", info + "?id=ghcr.io/a/b/c", false, false, 403, ""},
		{"search off", "mia", search + "?q=node", true, false, 200, `{"enabled":false,"total":0,"hits":[]}`},
		{"info off", "mia", info + "?id=ghcr.io/a/b/c", true, false, 404, "switched off"},
		{"search without the source", "mia", search + "?q=node", false, true, 502, "answered with HTTP 503"},
		{"info without the source", "mia", info + "?id=ghcr.io/a/b/c", false, true, 502, "answered with HTTP 503"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newImageEnv(t, idev1alpha1.ProviderGitHub)
			up = !tt.down
			if !tt.off {
				e.api.WithFeatures(catalog())
			}
			rec := e.do(tt.user, http.MethodGet, tt.path, nil)
			if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
}
