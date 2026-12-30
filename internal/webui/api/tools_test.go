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
	"slices"
	"strings"
	"testing"

	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
)

func TestSaveTools_FP19_F_01_F_09(t *testing.T) {
	e, created := newLinkedEnv(t)
	if created.Tools == nil || len(created.Tools) != 0 || strings.Contains(created.Content, "tools") {
		t.Errorf("without tools: %v %s", created.Tools, created.Content)
	}
	list := decodeBody[[]imagedef.ListedTool](t, e.do("mia", http.MethodGet, "/api/image-tools", nil))
	i := slices.IndexFunc(list, func(l imagedef.ListedTool) bool { return l.Name == "opentofu" })
	if i < 0 || !slices.Equal(list[i].Programs, []string{"tofu"}) || list[i].Description == "" {
		t.Fatalf("opentofu in the list of %d tools: %d", len(list), i)
	}

	path := imagesPath + "/python"
	next := pythonDefinition()
	next.Version, next.SHA = "1.1.0", created.SHA
	commits := len(e.git.commits)
	for _, tt := range []struct {
		name string
		tool imagedef.Tool
		msg  string
	}{
		{"not in the list", imagedef.Tool{Name: "no-such-tool"}, "does not have no-such-tool"},
		{"language runtime", imagedef.Tool{Name: "node"}, "does not have node"},
		{"template code", imagedef.Tool{Name: "oc", Version: "{{ exec(command='id') }}"}, "oc has an invalid version"},
		{"shell code", imagedef.Tool{Name: "tkn", GitHub: "a/b;id"}, "invalid GitHub repository"},
		{"no checksum", imagedef.Tool{Name: "acme", URL: "https://example.org/acme"}, "needs the SHA-256 checksum"},
	} {
		for _, dryRun := range []bool{true, false} {
			r := next
			r.Tools, r.DryRun = []imagedef.Tool{{Name: "clusterctl"}, tt.tool}, dryRun
			rec := e.do("mia", http.MethodPut, path, r)
			if rec.Code != 422 || !strings.Contains(errorOf(t, rec.Body.String())["error"], tt.msg) {
				t.Errorf("%s (dry run %v): %d %s", tt.name, dryRun, rec.Code, rec.Body)
			}
		}
	}
	if len(e.git.commits) != commits {
		t.Fatal("a refused image was committed")
	}

	next.Tools = []imagedef.Tool{{Name: "oc", Version: "4.20"}, {Name: "tkn", GitHub: "tektoncd/cli"}}
	rec := e.do("mia", http.MethodPut, path, next)
	saved := decodeBody[ImageResponse](t, rec)
	if rec.Code != http.StatusOK || !slices.Equal(saved.Tools, next.Tools) || !strings.Contains(saved.Content, `"github": "tektoncd/cli"`) {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}

	// An older image may name a tool that the list no longer has: it opens, and saving names it.
	e.git.put(imagedef.Path("python"), strings.Replace(saved.Content, `"name": "oc"`, `"name": "gone"`, 1))
	got := decodeBody[ImageResponse](t, e.do("mia", http.MethodGet, path, nil))
	if len(got.Tools) != 2 || got.Tools[0].Name != "gone" {
		t.Errorf("tools = %+v", got.Tools)
	}
}
