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

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// A trimmed Renovate file report with one entry per kind of row.
const fixture = `{"repositories": {"local": {"packageFiles": {
  "jsonata": [{"packageFile": "versions.yaml", "deps": [
    {"depName": "cluster.envoy-gateway", "currentValue": "v1.10.0"},
    {"depName": "workspace.code-server", "currentValue": "v4.146.0",
     "updates": [{"newValue": "v4.149.0", "updateType": "minor", "newVersionAgeInDays": 1, "pendingChecks": true}]}
  ]}],
  "npm": [{"packageFile": "web/package.json", "deps": [
    {"depName": "vite", "depType": "devDependencies", "currentValue": "^8.4.1", "lockedVersion": "8.4.1",
     "updates": [{"newValue": "^8.4.1", "newVersion": "8.4.2", "updateType": "patch"}]},
    {"depName": "vue", "depType": "dependencies", "currentValue": "^3.5.47", "lockedVersion": "3.5.47"}
  ]}],
  "github-actions": [{"packageFile": ".github/workflows/ci.yml", "deps": [
    {"depName": "actions/checkout", "currentValue": "v7.0.1",
     "updates": [{"newValue": "v8.0.0", "updateType": "major"}, {"newValue": "v7.1.0", "updateType": "minor"}]},
    {"depName": "actions/checkout", "currentValue": "v7.0.1",
     "updates": [{"newValue": "v8.0.0", "updateType": "major"}, {"newValue": "v7.1.0", "updateType": "minor"}]},
    {"depName": "ubuntu", "currentValue": "latest", "skipReason": "unsupported"}
  ]}]
}}}}`

func TestRender(t *testing.T) {
	var r Report
	if err := json.Unmarshal([]byte(fixture), &r); err != nil {
		t.Fatal(err)
	}
	out := Render(r, "45.20.7", "2026-12-08")
	for _, want := range []string{
		"Generated on 2026-12-08 by `make versions-report` (Renovate 45.20.7",
		"2 entries, 1 with a newer version.",
		"| cluster.envoy-gateway | v1.10.0 | – | up to date |",
		"| workspace.code-server | v4.146.0 | v4.149.0 | **minor** (released 1 days ago; wait for the minimum release age) |",
		// A range that allows the update shows the locked and the new version.
		"| vite | devDependencies | web/package.json | 8.4.1 | 8.4.2 | **patch** |",
		"1 of 2 with a newer version.",
		// The largest step wins; an action used twice is one row.
		"| actions/checkout |  | .github/workflows/ci.yml | v7.0.1 | v8.0.0 | **major** |",
		"## Go modules\n\nAll 0 up to date.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "actions/checkout"); n != 1 {
		t.Errorf("actions/checkout appears %d times, want 1", n)
	}
	if strings.Contains(out, "ubuntu") {
		t.Error("a skipped dependency is listed")
	}
}
