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
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/openvsx"
)

const (
	yamlExtension = "redhat.vscode-yaml"
	workflowFile  = ".github/workflows/ide-images.yaml"
)

// fakeExtensions is an Open VSX that knows the YAML extension, also as version 1.15.0.
type fakeExtensions struct{ down, off bool }

func (f *fakeExtensions) Enabled() bool { return !f.off }

func (f *fakeExtensions) Search(_ context.Context, text string) ([]openvsx.Hit, error) {
	if f.down {
		return nil, errors.New("open-vsx.org does not answer")
	}
	if text != "yaml" {
		return nil, nil
	}
	return []openvsx.Hit{{ID: yamlExtension, Name: "YAML", Downloads: 7}, {ID: "bad_name.x y", Name: "Bad"}}, nil
}

func (f *fakeExtensions) Check(_ context.Context, id, version string) openvsx.Result {
	switch {
	case f.down:
		return openvsx.Result{State: openvsx.Unchecked, Reason: "open-vsx.org does not answer"}
	case id == yamlExtension && (version == "" || version == "1.15.0"):
		return openvsx.Result{State: openvsx.Found, Name: "YAML", Publisher: "Red Hat", Verified: true}
	}
	return openvsx.Result{State: openvsx.Missing}
}

func TestExtension_FP16_F_04(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	for _, tt := range []struct {
		path string
		code int
		want openvsx.State
	}{
		{"redhat.vscode-yaml", 200, openvsx.Found},
		{"redhat.vscode-yaml?version=1.15.0", 200, openvsx.Found},
		{"redhat.vscode-yaml?version=9.9.9", 200, openvsx.Missing},
		{"ms-python.vscode-pylance", 200, openvsx.Missing},
		{"yaml", 422, ""},
		{"redhat.vscode-yaml?version=latest", 422, ""},
		{"a.b%2F..%2Fc", 422, ""},
	} {
		rec := e.do("mia", http.MethodGet, "/api/extensions/"+tt.path, nil)
		if rec.Code != tt.code || (tt.code == 200 && decodeBody[openvsx.Result](t, rec).State != tt.want) {
			t.Errorf("%s: %d %s", tt.path, rec.Code, rec.Body)
		}
	}
	e.vsx.down = true
	if got := decodeBody[openvsx.Result](t, e.do("mia", http.MethodGet, "/api/extensions/a.b", nil)); got.State != openvsx.Unchecked || got.Reason == "" {
		t.Errorf("down: %+v", got)
	}
}

func TestSearchExtensions_FP16_F_12(t *testing.T) {
	const path = "/api/extensions"
	for _, tt := range []struct {
		name, path string
		down, off  bool
		code       int
		body       string
	}{
		{"hit, without an ID that images cannot name", path + "?q=+yaml+", false, false, 200,
			`{"enabled":true,"hits":[{"id":"redhat.vscode-yaml","name":"YAML","downloads":7}]}`},
		{"no hit", path + "?q=nothing", false, false, 200, `{"enabled":true,"hits":[]}`},
		{"no text", path, true, false, 200, `{"enabled":true,"hits":[]}`},
		{"long text", path + "?q=" + strings.Repeat("a", 201), false, false, 422, "200 characters"},
		{"off", path + "?q=yaml", false, true, 200, `{"enabled":false,"hits":[]}`},
		{"unreachable", path + "?q=yaml", true, false, 502, "cannot be searched: open-vsx.org does not answer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newImageEnv(t, idev1alpha1.ProviderGitHub)
			e.vsx.down, e.vsx.off = tt.down, tt.off
			if rec := e.do("mia", http.MethodGet, tt.path, nil); rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestSaveExtensionsAndSettings_FP16_F_01_F_04(t *testing.T) {
	e, created := newLinkedEnv(t)
	if len(created.Extensions) != 0 || created.Extensions == nil || string(created.Settings) != "{}" {
		t.Errorf("without extensions: %v %s", created.Extensions, created.Settings)
	}
	path := imagesPath + "/python"
	next := pythonDefinition()
	next.Version, next.SHA = "1.1.0", created.SHA
	commits := len(e.git.commits)

	for _, tt := range []struct {
		name       string
		extensions []string
		settings   string
		msg        string
	}{
		{"not in Open VSX", []string{yamlExtension, "ms-python.vscode-pylance"}, "", "does not have ms-python.vscode-pylance"},
		{"unknown version", []string{yamlExtension + "@9.9.9"}, "", "does not have redhat.vscode-yaml@9.9.9"},
		{"bad ID", []string{"yaml"}, "", "is not an extension"},
		{"settings list", nil, `[1]`, "must be a JSON object"},
	} {
		for _, dryRun := range []bool{true, false} {
			r := next
			r.Extensions, r.Settings, r.DryRun = tt.extensions, json.RawMessage(tt.settings), dryRun
			if tt.settings == "" {
				r.Settings = nil
			}
			rec := e.do("mia", http.MethodPut, path, r)
			if rec.Code != 422 || !strings.Contains(errorOf(t, rec.Body.String())["error"], tt.msg) {
				t.Errorf("%s (dry run %v): %d %s", tt.name, dryRun, rec.Code, rec.Body)
			}
		}
	}
	if len(e.git.commits) != commits {
		t.Fatal("a refused image was committed")
	}

	next.Extensions, next.Settings = []string{" " + yamlExtension + "@1.15.0 "}, json.RawMessage(`{"editor.tabSize": 2}`)
	rec := e.do("mia", http.MethodPut, path, next)
	saved := decodeBody[ImageResponse](t, rec)
	if rec.Code != http.StatusOK || !slices.Equal(saved.Extensions, []string{yamlExtension + "@1.15.0"}) || len(saved.UncheckedExtensions) != 0 ||
		len(saved.Bootstrap) != 0 || !strings.Contains(saved.Content, `"redhat.vscode-yaml@1.15.0"`) || !strings.Contains(saved.Content, `"editor.tabSize": 2`) {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	got := decodeBody[ImageResponse](t, e.do("mia", http.MethodGet, path, nil))
	if !slices.Equal(got.Extensions, saved.Extensions) || !strings.Contains(string(got.Settings), "editor.tabSize") {
		t.Errorf("get = %+v", got)
	}

	// Without an answer of Open VSX saving stays possible and says what was not checked.
	e.vsx.down = true
	next.Version, next.SHA, next.Extensions = "1.2.0", saved.SHA, []string{"some.extension"}
	rec = e.do("mia", http.MethodPut, path, next)
	if saved = decodeBody[ImageResponse](t, rec); rec.Code != http.StatusOK || !slices.Equal(saved.UncheckedExtensions, next.Extensions) {
		t.Errorf("Open VSX down: %d %s", rec.Code, rec.Body)
	}
}

// TestSaveUpdatesWorkflow checks that an old workflow is replaced before the image is committed.
func TestSaveUpdatesWorkflow_FP16_F_09(t *testing.T) {
	e, created := newLinkedEnv(t)
	current, _ := e.git.file("main", workflowFile)
	e.git.put(workflowFile, "name: old")
	next := pythonDefinition()
	next.Version, next.SHA, next.DryRun = "1.1.0", created.SHA, true

	e.do("mia", http.MethodPut, imagesPath+"/python", next)
	if got, _ := e.git.file("main", workflowFile); string(got) != "name: old" {
		t.Error("the preview changed the workflow")
	}
	next.DryRun = false
	before := len(e.git.messages)
	saved := decodeBody[ImageResponse](t, e.do("mia", http.MethodPut, imagesPath+"/python", next))
	if len(saved.Bootstrap) != 1 || saved.Bootstrap[0].Path != workflowFile || saved.Bootstrap[0].Action != actionUpdated {
		t.Errorf("bootstrap = %+v", saved.Bootstrap)
	}
	if got, _ := e.git.file("main", workflowFile); string(got) != string(current) {
		t.Error("the workflow is not up to date")
	}
	if m := e.git.messages[before:]; len(m) != 2 || !strings.HasPrefix(m[0], "Update "+workflowFile) || m[1] != "Update image python to 1.1.0 (by mia)" {
		t.Errorf("commits = %q", m)
	}

	// Without the right to change the workflow the image is not saved either.
	e.git.put(workflowFile, "name: old")
	e.git.putErr = &gitprovider.Error{Kind: gitprovider.KindForbidden, Message: "the token lacks the repository permission Workflows (read and write)"}
	next.Version, next.SHA = "1.2.0", saved.SHA
	if rec := e.do("mia", http.MethodPut, imagesPath+"/python", next); rec.Code != 422 || !strings.Contains(rec.Body.String(), "Workflows") {
		t.Errorf("without permission: %d %s", rec.Code, rec.Body)
	}
	e.git.putErr = nil
	if got := decodeBody[ImageResponse](t, e.do("mia", http.MethodGet, imagesPath+"/python", nil)); got.Version != "1.1.0" {
		t.Errorf("saved %s without its workflow", got.Version)
	}

	// The same for a new image.
	e.git.put(workflowFile, "name: old")
	other := pythonDefinition()
	other.Name = "other"
	if got := decodeBody[ImageResponse](t, e.do("mia", http.MethodPost, imagesPath, other)); len(got.Bootstrap) != 1 {
		t.Errorf("create: bootstrap = %+v", got.Bootstrap)
	}
}
