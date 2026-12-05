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

package naming

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestChartMatchesNaming_FP3_F_03 keeps the Gateway of the Helm chart in sync with this package:
// the listener names the operator's routes attach to, and the labels of user namespaces the
// workspaces listener selects (hard rule 4: the chart cannot import Go constants).
func TestChartMatchesNaming_FP3_F_03(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "charts", "ide-workspaces", "templates", "gateway.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	chart := string(data)
	for _, want := range []string{
		"- name: " + AppListener + "\n",
		"- name: " + WorkspacesListener + "\n",
		"sectionName: " + WorkspacesListener + "\n",
		LabelManagedBy + ": " + ManagedByOperator + "\n",
		"- key: " + LabelUser + "\n",
	} {
		if !strings.Contains(chart, want) {
			t.Errorf("charts/ide-workspaces/templates/gateway.yaml does not contain %q", want)
		}
	}
}
