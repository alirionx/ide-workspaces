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
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

var checksum = strings.Repeat("ab", 32)

func devops() Definition {
	return Definition{
		Name: "devops", Image: "ghcr.io/alirionx/ide-workspaces-devbox-base:0.1.0", Version: "1.0.0",
		Tools: []Tool{
			{Name: "oc", Version: "4.20"}, {Name: "clusterctl"},
			{Name: "tkn", GitHub: "tektoncd/cli", Version: "0.47.1"},
			{Name: "acme", URL: "https://example.org/acme.tar.gz?a=1&b=2", SHA256: checksum},
		},
	}
}

func TestRenderTools_FP19_F_01(t *testing.T) {
	got, err := devops().Render()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "devops.devcontainer.json", got)
	again, err := Parse("devops", got)
	if err != nil || !slices.Equal(again.Tools, devops().Tools) {
		t.Fatalf("parsed = %+v, %v", again.Tools, err)
	}
	if none := again.WithChanges(python()); len(none.Tools) != 0 {
		t.Errorf("the tools stay after they were removed: %v", none.Tools)
	}
}

// TestTools_FP19_F_03 checks the rules in the API and in the script of the workflow, which reads
// files edited by hand: both refuse the same entries, among them code for a shell, TOML or the
// templates of mise.
func TestTools_FP19_F_03(t *testing.T) {
	node, nodeErr := exec.LookPath("node")
	u := `"url": "https://example.org/a.tgz"`
	sum := `"sha256": "` + checksum + `"`
	many := strings.TrimSuffix(strings.Repeat(`{"name": "x"},`, MaxTools+1), ",")
	for _, tt := range []struct{ name, tools, api, script string }{
		{"none", `[]`, "", "no"},
		{"all forms", `[{"name": "oc", "version": "4.20"}, {"name": "tkn", "github": "tektoncd/cli"}, {"name": "acme", ` + u + `, ` + sum + `}]`, "", "yes"},
		{"build in a version", `[{"name": "k3s", "version": "v1.33.1+k3s1"}]`, "", "yes"},
		{"no list", `{"name": "oc"}`, "cannot unmarshal", "is not a list"},
		{"no object", `["oc"]`, "cannot unmarshal", "is not a tool"},
		{"unknown key", `[{"name": "oc", "sha": "1"}]`, "unknown field", "unknown key"},
		{"no name", `[{"version": "1"}]`, "is not the name of a tool", "has no name"},
		{"backend as name", `[{"name": "npm:left-pad"}]`, "is not the name of a tool", "invalid name"},
		{"path as name", `[{"name": "../oc"}]`, "is not the name of a tool", "invalid name"},
		{"template in the name", `[{"name": "{{exec(command='id')}}"}]`, "is not the name of a tool", "invalid name"},
		{"template in the version", `[{"name": "oc", "version": "{{ exec(command='id') }}"}]`, "invalid version", "invalid version"},
		{"shell in the version", `[{"name": "oc", "version": "$(id)"}]`, "invalid version", "invalid version"},
		{"TOML in the version", `[{"name": "oc", "version": "1\"\nx = \"2"}]`, "invalid version", "invalid version"},
		{"line break after the version", `[{"name": "oc", "version": "1\n"}]`, "invalid version", "invalid version"},
		{"version of the system", `[{"name": "oc", "version": "system"}]`, "invalid version", "invalid version"},
		{"path as version", `[{"name": "oc", "version": "path:/bin"}]`, "invalid version", "invalid version"},
		{"option", `[{"name": "oc", "version": "--force"}]`, "invalid version", "invalid version"},
		{"repository URL", `[{"name": "tkn", "github": "https://github.com/tektoncd/cli"}]`, "invalid GitHub repository", "invalid github"},
		{"template in the repository", `[{"name": "tkn", "github": "a/{{b}}"}]`, "invalid GitHub repository", "invalid github"},
		{"http", `[{"name": "acme", "url": "http://example.org/a", ` + sum + `}]`, "invalid URL", "invalid url"},
		{"credentials", `[{"name": "acme", "url": "https://u:p@example.org/a", ` + sum + `}]`, "invalid URL", "invalid url"},
		{"template in the URL", `[{"name": "acme", "url": "https://example.org/{{ env.HOME }}", ` + sum + `}]`, "invalid URL", "invalid url"},
		{"URL without checksum", `[{"name": "acme", ` + u + `}]`, "needs the SHA-256", "needs url and sha256"},
		{"bad checksum", `[{"name": "acme", ` + u + `, "sha256": "abc"}]`, "needs the SHA-256", "invalid sha256"},
		{"checksum without URL", `[{"name": "acme", ` + sum + `}]`, "checksum but no URL", "needs url and sha256"},
		{"URL and version", `[{"name": "acme", "version": "1", ` + u + `, ` + sum + `}]`, "neither", "neither"},
		{"URL and repository", `[{"name": "acme", "github": "a/b", ` + u + `, ` + sum + `}]`, "neither", "neither"},
		{"program of the platform", `[{"name": "docker", "github": "docker/cli"}]`, "would replace", "would replace"},
		{"twice", `[{"name": "oc"}, {"name": "oc", "version": "4"}]`, "oc is listed twice", "listed twice"},
		{"repository twice", `[{"name": "a", "github": "X/y"}, {"name": "b", "github": "x/Y"}]`, "b is listed twice", "listed twice"},
		{"too many", `[` + many + `]`, "at most 50", "at most 50"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := []byte(`{"image": "base", "customizations": {"ide-workspaces": {"version": "1.0.0", "tools": ` + tt.tools + `}}}`)
			d, err := Parse("x", content)
			if err == nil {
				err = d.Validate()
			}
			if (tt.api == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.api)) {
				t.Errorf("API: %v, want %q", err, tt.api)
			}
			if nodeErr != nil {
				t.Skip("node is not installed")
			}
			file := filepath.Join(t.TempDir(), "devcontainer.json")
			if err := os.WriteFile(file, content, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := exec.CommandContext(t.Context(), node, "tools.js", "check", file).CombinedOutput() //nolint:gosec // fixed script
			if !strings.Contains(string(out), tt.script) || (err == nil) != (tt.api == "") {
				t.Errorf("tools.js: %v: %s, want %q", err, out, tt.script)
			}
		})
	}
}

func TestUnlistedTools_FP19_F_09(t *testing.T) {
	if err := UnlistedTools(devops().Tools); err != nil {
		t.Error(err)
	}
	err := UnlistedTools([]Tool{{Name: "oc"}, {Name: "no-such-tool"}, {Name: "node"}})
	if err == nil || !strings.Contains(err.Error(), "does not have no-such-tool, node") {
		t.Errorf("err = %v", err)
	}
}

// TestToolList_FP19_F_08 checks that list, script and versions.yaml belong to the same mise.
func TestToolList_FP19_F_08(t *testing.T) {
	raw, err := os.ReadFile("../../../versions.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Images struct {
			Mise map[string]json.RawMessage `json:"mise"`
		} `json:"images"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	pinned := func(field string) string { return strings.Trim(string(doc.Images.Mise[field]), `"`) }
	list := Tools()
	if list.Mise != pinned("version") {
		t.Errorf("tools.json is for mise %s, versions.yaml has %s: run make tools-list", list.Mise, pinned("version"))
	}
	for field, name := range map[string]string{"version": "version", "x64": "sha256-x64", "arm64": "sha256-arm64"} {
		m := regexp.MustCompile(`(?m)^  ` + field + `: '(.+)',$`).FindStringSubmatch(toolsScript)
		if m == nil || m[1] != pinned(name) {
			t.Errorf("tools.js: %s = %v, versions.yaml has %s: run make tools-list", field, m, pinned(name))
		}
	}

	names := map[string]bool{}
	for _, tool := range list.Tools {
		if err := (Tool{Name: tool.Name}).validate(); err != nil || names[tool.Name] {
			t.Errorf("%s: %v, twice: %v", tool.Name, err, names[tool.Name])
		}
		names[tool.Name] = true
	}
	for _, want := range []string{"clusterctl", "oc", "cf", "kubectl", "helm", "k9s", "argocd", "terraform", "opentofu", "aws-cli"} {
		if !names[want] {
			t.Errorf("the list does not have %s", want)
		}
	}
	for _, runtime := range []string{"node", "python", "ansible", "docker-cli"} {
		if names[runtime] {
			t.Errorf("the list has %s, which is no ready-made program or replaces one of the platform", runtime)
		}
	}
}
