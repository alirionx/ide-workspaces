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

package v1alpha1_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/alirionx/ide-workspaces/internal/naming"
)

// TestCRDsUseNamingRules keeps the CEL rules of the generated CRDs in sync with internal/naming,
// the single source of the naming rules (hard rule 4, FP1-F-03).
func TestCRDsUseNamingRules(t *testing.T) {
	reserved := "['" + strings.Join(naming.ReservedUsernames(), "', '") + "']"
	tests := []struct {
		crd  string
		want []string
	}{
		{"ide.appscape.xyz_workspaceusers.yaml", []string{
			"self.metadata.name.matches('" + naming.UsernamePattern + "')",
			"!(self.metadata.name in " + reserved + ")",
		}},
		{"ide.appscape.xyz_imagerepositories.yaml", []string{
			"self.metadata.name.matches('" + naming.ImageRepositoryNamePattern + "')",
		}},
		{"ide.appscape.xyz_workspacetemplates.yaml", []string{
			"self.matches('" + naming.ImageRepositoryNamePattern + "')",
		}},
		{"ide.appscape.xyz_workspaces.yaml", []string{
			"self.metadata.name.matches('" + naming.WorkspaceNamePattern + "')",
			"self.matches('" + naming.UsernamePattern + "')",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.crd, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(crdDir, tt.crd))
			if err != nil {
				t.Fatal(err)
			}
			var crd map[string]any
			if err := yaml.Unmarshal(data, &crd); err != nil {
				t.Fatal(err)
			}
			rules := celRules(crd)
			for _, rule := range tt.want {
				if !slices.Contains(rules, rule) {
					t.Errorf("CRD has no rule %s; update the markers in api/v1alpha1", rule)
				}
			}
		})
	}
}

// celRules collects the rules of all x-kubernetes-validations in a decoded CRD.
func celRules(node any) []string {
	var rules []string
	switch n := node.(type) {
	case map[string]any:
		for key, value := range n {
			if key == "x-kubernetes-validations" {
				for _, v := range value.([]any) {
					rules = append(rules, v.(map[string]any)["rule"].(string))
				}
				continue
			}
			rules = append(rules, celRules(value)...)
		}
	case []any:
		for _, v := range n {
			rules = append(rules, celRules(v)...)
		}
	}
	return rules
}
