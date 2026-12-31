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
	"encoding/json"
	"flag"
	"os"
	"os/exec"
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
    "vscode": {"extensions": ["golang.go"], "settings": {"editor.tabSize": 4}, "hand-made": true},
    "ide-workspaces": {"version": "0.3.1", "description": "Go", "owner": "team-a"}
  }
}`)
	d, err := Parse("go", in)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "go" || d.Image != "old-base:1" || d.Version != "0.3.1" || d.Description != "Go" ||
		len(d.Extensions) != 1 || d.Extensions[0] != "golang.go" || string(d.Settings) != `{"editor.tabSize": 4}` ||
		len(d.Features) != 1 || d.Features[0].ID != "ghcr.io/devcontainers/features/go:1" || d.Features[0].Options == nil {
		t.Fatalf("parsed = %+v", d)
	}
	changed := d.WithChanges(Definition{Image: "new-base:2", Version: "0.4.0", Description: "Go 1.27",
		Extensions: []string{"golang.go@0.50.0", "redhat.vscode-yaml"}, Settings: json.RawMessage(`{"go.lintTool": "golangci-lint", "editor.tabSize": 2}`),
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
		`{"customizations": {"vscode": []}}`,
		`{"customizations": {"vscode": {"extensions": "golang.go"}}}`,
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
		{"bad option name", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a b": "x"} }), "invalid option name"},
		{"number option", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a": 1.0} }), "string or a boolean"},
		{"long option", with(func(d *Definition) { d.Features[1].Options = map[string]any{"a": strings.Repeat("x", 1001)} }), "more than 1000"},
		{"too many features", with(func(d *Definition) {
			d.Features = nil
			for i := range MaxFeatures + 1 {
				d.Features = append(d.Features, Feature{ID: "ghcr.io/x/f" + strings.Repeat("a", i+1)})
			}
		}), "at most 30"},
		{"extensions and settings", with(func(d *Definition) {
			d.Extensions = []string{"redhat.vscode-yaml", "ms-python.python@2026.14.0", "a.b@1.2.3-rc.1"}
			d.Settings = json.RawMessage(`{"editor.tabSize": 2}`)
		}), ""},
		{"empty settings", with(func(d *Definition) { d.Settings = json.RawMessage(`{}`) }), ""},
		{"extension without publisher", with(func(d *Definition) { d.Extensions = []string{"yaml"} }), "is not an extension"},
		{"excluded extension", with(func(d *Definition) { d.Extensions = []string{"-redhat.vscode-yaml"} }), "is not an extension"},
		{"extension option", with(func(d *Definition) { d.Extensions = []string{"a.b --force"} }), "is not an extension"},
		{"extension version", with(func(d *Definition) { d.Extensions = []string{"a.b@latest"} }), "is not an extension"},
		{"extension twice", with(func(d *Definition) { d.Extensions = []string{"a.b", "A.B@1.0.0"} }), "extension A.B is listed twice"},
		{"too many extensions", with(func(d *Definition) {
			for i := range MaxExtensions + 1 {
				d.Extensions = append(d.Extensions, "a.b"+strings.Repeat("c", i))
			}
		}), "at most 50"},
		{"settings list", with(func(d *Definition) { d.Settings = json.RawMessage(`[1]`) }), "must be a JSON object"},
		{"large settings", with(func(d *Definition) {
			d.Settings = json.RawMessage(`{"a": "` + strings.Repeat("x", MaxSettingsLength) + `"}`)
		}), "larger than 32 KiB"},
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

// TestRenderWithoutEditor checks that a definition without extensions and settings has no key for
// them (FP16-F-08).
func TestRenderWithoutEditor_FP16_F_08(t *testing.T) {
	d := python()
	d.Extensions, d.Settings = []string{}, json.RawMessage(`{}`)
	got, err := d.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "vscode") {
		t.Errorf("rendered = %s", got)
	}
}

// TestEditorScript_FP16_F_06 checks that the script the workflow carries accepts and refuses the
// same definitions as the API; hack/editor-test runs its installation.
func TestEditorScript_FP16_F_06(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	for _, tt := range []struct{ name, vscode, want string }{
		{"none", `{}`, "no"},
		{"empty", `{"extensions": [], "settings": {}}`, "no"},
		{"extensions", `{"extensions": ["redhat.vscode-yaml", "a.b@1.2.3-rc.1"]}`, "yes"},
		{"settings", `{"settings": {"editor.tabSize": 2}}`, "yes"},
		{"option", `{"extensions": ["a.b --force"]}`, "is not an extension"},
		{"command", `{"extensions": ["$(id).b"]}`, "is not an extension"},
		{"exclusion", `{"extensions": ["-a.b"]}`, "is not an extension"},
		{"no list", `{"extensions": "a.b"}`, "is not a list"},
		{"settings list", `{"settings": [1]}`, "is not an object"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "devcontainer.json")
			if err := os.WriteFile(file, []byte(`{"customizations": {"vscode": `+tt.vscode+`}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.CommandContext(t.Context(), node, "editor.js", "check", file).CombinedOutput() //nolint:gosec // fixed script
			if !strings.Contains(string(out), tt.want) || (err == nil) != (tt.want == "yes" || tt.want == "no") {
				t.Errorf("%v: %s, want %q", err, out, tt.want)
			}
		})
	}
}

func TestOptionNames(t *testing.T) {
	for name, want := range map[string]bool{
		"version": true, "llvm-version": true, "_x1": true,
		"": false, "-x": false, "1x": false, "a b": false, "a.b": false, `a"b`: false,
	} {
		if got := ValidOptionName(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
