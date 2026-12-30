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

package versions

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/yaml"
)

type source struct {
	Datasource string `json:"datasource"`
	Package    string `json:"package"`
}

type entry struct {
	Version  string `json:"version"`
	Image    string `json:"image,omitempty"`
	Source   source `json:"source"`
	Verified string `json:"verified"`
	Note     string `json:"note,omitempty"`
	// The checksums of a program that is downloaded by version, per architecture.
	SHA256X64   string `json:"sha256-x64,omitempty"`
	SHA256ARM64 string `json:"sha256-arm64,omitempty"`
}

const versionsFile = "../../versions.yaml"

func load(t *testing.T) map[string]map[string]entry {
	t.Helper()
	raw, err := os.ReadFile(versionsFile)
	if err != nil {
		t.Fatalf("read versions.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse versions.yaml: %v", err)
	}
	if doc["schemaVersion"] != float64(1) {
		t.Fatalf("schemaVersion = %v, want 1", doc["schemaVersion"])
	}
	delete(doc, "schemaVersion")

	groups := map[string]map[string]entry{}
	for name := range doc {
		var g struct {
			Entries map[string]entry `json:"g"`
		}
		// Re-marshal one group at a time with strict field checks, so typos in field names fail.
		part, _ := yaml.Marshal(map[string]any{"g": doc[name]})
		if err := yaml.UnmarshalStrict(part, &g); err != nil {
			t.Fatalf("group %q: %v", name, err)
		}
		groups[name] = g.Entries
	}
	return groups
}

// TestEntriesComplete checks that every entry carries version, source and a verification date (NF-24).
func TestEntriesComplete(t *testing.T) {
	datasources := map[string]bool{"github-releases": true, "docker": true, "helm": true, "go": true, "npm": true}
	for group, entries := range load(t) {
		for name, e := range entries {
			key := group + "." + name
			if e.Version == "" {
				t.Errorf("%s: version is empty", key)
			}
			if !datasources[e.Source.Datasource] || e.Source.Package == "" {
				t.Errorf("%s: source %+v is incomplete or has an unknown datasource", key, e.Source)
			}
			if _, err := time.Parse(time.DateOnly, e.Verified); err != nil {
				t.Errorf("%s: verified %q is not a date (YYYY-MM-DD)", key, e.Verified)
			}
		}
	}
}

// TestScriptReadsEveryEntry checks that hack/version.sh returns the same version as the YAML parser,
// so the awk reader and the file format cannot drift apart.
func TestScriptReadsEveryEntry(t *testing.T) {
	for group, entries := range load(t) {
		for name, e := range entries {
			key := group + "." + name
			out, err := exec.Command("../../hack/version.sh", key).Output() //nolint:gosec // key comes from versions.yaml
			if err != nil {
				t.Errorf("hack/version.sh %s: %v", key, err)
				continue
			}
			if got := strings.TrimSpace(string(out)); got != e.Version {
				t.Errorf("hack/version.sh %s = %q, want %q", key, got, e.Version)
			}
		}
	}
}
