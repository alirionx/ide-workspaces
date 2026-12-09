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

package imagedef

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// update rewrites the golden files: go test ./internal/webui/imagedef -update
var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) //nolint:gosec // a golden file under testdata/
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file (run with -update and review the diff):\n%s", path, got)
	}
}

func python() Definition {
	return Definition{
		Name: "python", Image: "ghcr.io/alirionx/ide-workspaces-devbox-base:0.1.0", Version: "1.2.0",
		Description: "Python 3.12 with uv",
		Features: []Feature{
			{ID: "ghcr.io/va-h/devcontainers-features/uv:1"},
			{ID: "ghcr.io/devcontainers/features/python:1", Options: map[string]any{"version": "3.12", "installTools": false}},
		},
	}
}

func TestRender_FP11_F_04(t *testing.T) {
	got, err := python().Render()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "python.devcontainer.json", got)
}

func TestParseKeepsHandMadeKeys_FP11_F_04(t *testing.T) {
	in := []byte(`{
  "image": "old-base:1",
  "features": {"ghcr.io/devcontainers/features/go:1": null},
  "containerEnv": {"A": "1"},
  "name": "ignored",
  "remoteUser": "root",
  "customizations": {
    "vscode": {"extensions": ["golang.go"]},
    "ide-workspaces": {"version": "0.3.1", "description": "Go", "owner": "team-a"}
  }
}`)
	d, err := Parse("go", in)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "go" || d.Image != "old-base:1" || d.Version != "0.3.1" || d.Description != "Go" ||
		len(d.Features) != 1 || d.Features[0].ID != "ghcr.io/devcontainers/features/go:1" || d.Features[0].Options == nil {
		t.Fatalf("parsed = %+v", d)
	}
	changed := d.WithChanges(Definition{Image: "new-base:2", Version: "0.4.0", Description: "Go 1.27",
		Features: []Feature{{ID: "ghcr.io/devcontainers/features/go:1", Options: map[string]any{"version": "1.27"}}}})
	got, err := changed.Render()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "go-hand-made.devcontainer.json", got)

	again, err := Parse("go", got)
	if err != nil {
		t.Fatal(err)
	}
	if rendered, _ := again.Render(); !bytes.Equal(rendered, got) {
		t.Errorf("render is not stable:\n%s\n%s", got, rendered)
	}
}

func TestParseErrors_FP11_F_04(t *testing.T) {
	for _, in := range []string{
		`// comment` + "\n{}",
		`{"image": 1}`,
		`{"features": ["x"]}`,
		`{"customizations": {"ide-workspaces": {"version": 1}}}`,
		`{"customizations": []}`,
	} {
		if _, err := Parse("x", []byte(in)); err == nil {
			t.Errorf("Parse(%s) accepted", in)
		}
	}
}

func TestValidate_FP11_F_04(t *testing.T) {
	with := func(change func(*Definition)) Definition {
		d := python()
		change(&d)
		return d
	}
	tests := []struct {
		name string
		def  Definition
		msg  string
	}{
		{"valid", python(), ""},
		{"no features", with(func(d *Definition) { d.Features = nil }), ""},
		{"feature by digest", with(func(d *Definition) {
			d.Features = []Feature{{ID: "ghcr.io/devcontainers/features/node@sha256:" + strings.Repeat("a", 64)}}
		}), ""},
		{"upper-case name", with(func(d *Definition) { d.Name = "Python" }), "image name"},
		{"long name", with(func(d *Definition) { d.Name = strings.Repeat("a", 64) }), "image name"},
		{"no base image", with(func(d *Definition) { d.Image = " " }), "base image is required"},
		{"bad version", with(func(d *Definition) { d.Version = "1.2" }), "semantic version"},
		{"pre-release", with(func(d *Definition) { d.Version = "1.2.0-rc1" }), "semantic version"},
		{"leading zero", with(func(d *Definition) { d.Version = "01.2.0" }), "semantic version"},
		{"long description", with(func(d *Definition) { d.Description = strings.Repeat("x", 501) }), "more than 500"},
		{"local feature", with(func(d *Definition) { d.Features = []Feature{{ID: "./local"}} }), "not a Feature reference"},
		{"feature twice", with(func(d *Definition) { d.Features = append(d.Features, d.Features[0]) }), "listed twice"},
		{"bad option name", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a-b": "x"} }), "invalid option name"},
		{"number option", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a": 1.0} }), "string or a boolean"},
		{"long option", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a": strings.Repeat("x", 1001)} }), "more than 1000"},
		{"too many features", with(func(d *Definition) {
			d.Features = nil
			for i := range MaxFeatures + 1 {
				d.Features = append(d.Features, Feature{ID: "ghcr.io/x/f" + strings.Repeat("a", i+1)})
			}
		}), "at most 30"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.def.Validate()
			if tt.msg == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.msg) {
				t.Fatalf("err = %v, want %q", err, tt.msg)
			}
		})
	}
}

func TestCompareVersions_FP11_F_04(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0}, {"1.0.1", "1.0.0", 1}, {"1.10.0", "1.9.9", 1}, {"2.0.0", "10.0.0", -1},
		{"0.0.1", "", 1}, {"", "0.0.1", -1}, {"x", "y", 0},
	}
	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestBootstrapFiles_FP11_F_03(t *testing.T) {
	for _, tt := range []struct {
		name string
		repo Repo
	}{
		{"github", Repo{Provider: idev1alpha1.ProviderGitHub, Branch: "main", Registry: "ghcr.io/alirionx"}},
		{"gitea", Repo{Provider: idev1alpha1.ProviderGitea, Branch: "images/v1", Registry: "gitea.ide-workspace.127.0.0.1.nip.io/ide-test"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files, err := BootstrapFiles(tt.repo)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 2 || files[1].Path != ReadmePath {
				t.Fatalf("files = %v", files)
			}
			var wf map[string]any
			if err := yaml.Unmarshal(files[0].Content, &wf); err != nil {
				t.Fatalf("the workflow is not YAML: %v", err)
			}
			if wf["name"] != "ide-images" {
				t.Errorf("workflow = %v", wf)
			}
			golden(t, tt.name+"-workflow.yaml", files[0].Content)
			golden(t, tt.name+"-README.md", files[1].Content)
		})
	}
}

// TestVersionsPinned checks that the workflow uses the versions of versions.yaml (NF-24).
func TestVersionsPinned(t *testing.T) {
	raw, err := os.ReadFile("../../../versions.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Images map[string]struct {
			Version string `json:"version"`
		} `json:"images"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for entry, got := range map[string]string{
		"devcontainer-cli": CLIVersion, "actions-checkout": CheckoutVersion,
		"actions-setup-node": SetupNodeVersion, "docker-setup-buildx": SetupBuildxVersion,
	} {
		if want := doc.Images[entry].Version; want != got {
			t.Errorf("images.%s: versions.yaml %q, code %q", entry, want, got)
		}
	}
}
