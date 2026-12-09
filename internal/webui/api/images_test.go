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
	"strings"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
)

const imagesPath = "/api/image-repos/devboxes/images"

func pythonDefinition() ImageRequest {
	return ImageRequest{
		Name: "python", Version: "1.0.0", Description: "Python 3.12",
		Features: []imagedef.Feature{
			{ID: "ghcr.io/devcontainers/features/python:1", Options: map[string]any{"version": "3.12"}},
			{ID: "ghcr.io/devcontainers/features/node:1"},
		},
	}
}

// newLinkedEnv links devboxes (GitHub) and creates the image python 1.0.0 as mia.
func newLinkedEnv(t *testing.T) (*imageEnv, ImageResponse) {
	t.Helper()
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	rec := e.do("mia", http.MethodPost, imagesPath, pythonDefinition())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	return e, decodeBody[ImageResponse](t, rec)
}

func TestCreateImage_FP11_F_04(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	commits := len(e.git.commits)

	with := func(change func(*ImageRequest)) ImageRequest {
		r := pythonDefinition()
		change(&r)
		return r
	}
	for _, tt := range []struct {
		name string
		body ImageRequest
		want int
		msg  string
	}{
		{"bad name", with(func(r *ImageRequest) { r.Name = "Python" }), 422, "image name"},
		{"no version", with(func(r *ImageRequest) { r.Version = "" }), 422, "semantic version"},
		{"bad feature", with(func(r *ImageRequest) { r.Features = []imagedef.Feature{{ID: "python"}} }), 422, "not a Feature reference"},
		{"bad base image", with(func(r *ImageRequest) { r.Image = "Not An Image" }), 422, "not an image reference"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do("mia", http.MethodPost, imagesPath, tt.body)
			if rec.Code != tt.want || !strings.Contains(errorOf(t, rec.Body.String())["error"], tt.msg) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}

	// The JSON preview shows the file before saving (NF-09).
	preview := pythonDefinition()
	preview.DryRun = true
	rec := e.do("mia", http.MethodPost, imagesPath, preview)
	got := decodeBody[ImageResponse](t, rec)
	if rec.Code != http.StatusOK || got.Image != testBaseImage || !strings.Contains(got.Content, `"remoteUser": "coder"`) ||
		!strings.Contains(got.Content, `"version": "1.0.0"`) || got.Path != "images/python/devcontainer.json" || got.Reference != "ghcr.io/acme/python" {
		t.Fatalf("preview: %d %+v", rec.Code, got)
	}
	if len(e.git.commits) != commits {
		t.Fatal("the preview committed")
	}

	rec = e.do("mia", http.MethodPost, imagesPath, pythonDefinition())
	created := decodeBody[ImageResponse](t, rec)
	if rec.Code != http.StatusCreated || created.SHA == "" || created.Commit == "" || created.Content != got.Content {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if msg := e.git.messages[len(e.git.messages)-1]; msg != "Create image python 1.0.0 (by mia)" {
		t.Errorf("commit message = %q", msg)
	}
	if rec := e.do("mia", http.MethodPost, imagesPath, pythonDefinition()); rec.Code != http.StatusConflict {
		t.Errorf("create twice: %d", rec.Code)
	}
}

func TestListAndGetImages_FP11_F_04_F_05(t *testing.T) {
	e, created := newLinkedEnv(t)
	e.git.put("images/broken/devcontainer.json", "// hand-made\n{}")
	e.git.put("images/notes.txt", "not an image")
	e.git.put("images/empty/README.md", "no definition")
	pythonCommit := created.Commit
	e.git.runs = []gitprovider.Run{
		{ID: 3, State: gitprovider.RunRunning, Event: "workflow_dispatch", Title: "Rebuild python", Commit: "c9"},
		{ID: 2, State: gitprovider.RunFailed, Event: "push", Commit: "c-other"},
		{ID: 1, State: gitprovider.RunSucceeded, Event: "push", Commit: pythonCommit},
	}

	rec := e.do("mia", http.MethodGet, imagesPath, nil)
	list := decodeBody[ImagesResponse](t, rec)
	if rec.Code != http.StatusOK || list.Registry != "ghcr.io/acme" || list.DefaultBaseImage != testBaseImage || len(list.Images) != 2 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	broken, python := list.Images[0], list.Images[1]
	if broken.Name != "broken" || !strings.Contains(broken.Error, "not plain JSON") {
		t.Errorf("broken = %+v", broken)
	}
	if python.Version != "1.0.0" || python.Features != 2 || python.Reference != "ghcr.io/acme/python" ||
		python.LastBuild == nil || python.LastBuild.ID != 3 {
		t.Errorf("python = %+v", python)
	}

	got := decodeBody[ImageResponse](t, e.do("mia", http.MethodGet, imagesPath+"/python", nil))
	if got.SHA != created.SHA || got.Version != "1.0.0" || len(got.Features) != 2 || got.Content != created.Content {
		t.Errorf("get = %+v", got)
	}
	for _, path := range []string{imagesPath + "/nothing", imagesPath + "/Bad_Name"} {
		if rec := e.do("mia", http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if rec := e.do("mia", http.MethodGet, imagesPath+"/broken", nil); rec.Code != 422 {
		t.Errorf("broken: %d", rec.Code)
	}

	// Builds of python: the dispatch titled for it and the push of its commit (FP11-F-05).
	builds := decodeBody[BuildsResponse](t, e.do("mia", http.MethodGet, imagesPath+"/python/builds", nil))
	if len(builds.Builds) != 2 || builds.Builds[0].ID != 3 || builds.Builds[1].ID != 1 || !builds.Running {
		t.Errorf("builds = %+v", builds)
	}

	// A repository without images lists none.
	empty := newImageEnv(t, idev1alpha1.ProviderGitHub)
	empty.git.files["main"] = map[string][]byte{}
	empty.mustLink(githubLink("devboxes"))
	delete(empty.git.files["main"], imagedef.ReadmePath)
	if l := decodeBody[ImagesResponse](t, empty.do("mia", http.MethodGet, imagesPath, nil)); len(l.Images) != 0 {
		t.Errorf("empty = %+v", l)
	}
}

func TestSaveImage_FP11_F_04(t *testing.T) {
	e, created := newLinkedEnv(t)
	path := imagesPath + "/python"
	next := pythonDefinition()
	next.Version, next.SHA = "1.1.0", created.SHA
	next.Features = append(next.Features, imagedef.Feature{ID: "ghcr.io/devcontainers/features/go:1"})

	for _, tt := range []struct {
		name   string
		change func(*ImageRequest)
		want   int
		msg    string
	}{
		{"no sha", func(r *ImageRequest) { r.SHA = "" }, 422, "sha is required"},
		{"same version", func(r *ImageRequest) { r.Version = "1.0.0" }, 422, "raise the version above 1.0.0"},
		{"lower version", func(r *ImageRequest) { r.Version = "0.9.0" }, 422, "raise the version"},
		{"stale sha", func(r *ImageRequest) { r.SHA = "0000" }, 409, "changed in Git in the meantime"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := next
			tt.change(&r)
			rec := e.do("mia", http.MethodPut, path, r)
			if rec.Code != tt.want || !strings.Contains(errorOf(t, rec.Body.String())["error"], tt.msg) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}

	preview := next
	preview.DryRun = true
	got := decodeBody[ImageResponse](t, e.do("mia", http.MethodPut, path, preview))
	if got.Previous != created.Content || !strings.Contains(got.Content, "features/go:1") || !strings.Contains(got.Content, `"version": "1.1.0"`) {
		t.Fatalf("preview = %+v", got)
	}

	rec := e.do("mia", http.MethodPut, path, next)
	saved := decodeBody[ImageResponse](t, rec)
	if rec.Code != http.StatusOK || saved.SHA == created.SHA || saved.Version != "1.1.0" {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if msg := e.git.messages[len(e.git.messages)-1]; msg != "Update image python to 1.1.0 (by mia)" {
		t.Errorf("commit message = %q", msg)
	}
	// Saving from the old version again is a concurrent change.
	next.Version = "1.2.0"
	if rec := e.do("mia", http.MethodPut, path, next); rec.Code != http.StatusConflict {
		t.Errorf("save from a stale version: %d %s", rec.Code, rec.Body)
	}

	// Keys added by hand survive a save.
	content, _ := e.git.file("main", "images/python/devcontainer.json")
	e.git.put("images/python/devcontainer.json", strings.Replace(string(content), `"remoteUser"`, `"containerEnv": {"A": "1"}, "remoteUser"`, 1))
	current := decodeBody[ImageResponse](t, e.do("mia", http.MethodGet, path, nil))
	next.SHA = current.SHA
	saved = decodeBody[ImageResponse](t, e.do("mia", http.MethodPut, path, next))
	if !strings.Contains(saved.Content, `"containerEnv"`) {
		t.Errorf("hand-made keys lost:\n%s", saved.Content)
	}

	lines := auditLines(t, e.env)
	last := lines[len(lines)-1]
	if last["msg"] != "Image saved" || last["image"] != "python" || last["version"] != "1.2.0" || last["user"] != "mia" {
		t.Errorf("audit = %v", last)
	}
}

func TestDeleteImage_FP11_F_04(t *testing.T) {
	e, created := newLinkedEnv(t)
	path := imagesPath + "/python"
	if rec := e.do("mia", http.MethodDelete, path, nil); rec.Code != 422 {
		t.Errorf("without sha: %d", rec.Code)
	}
	if rec := e.do("mia", http.MethodDelete, path+"?sha=0000", nil); rec.Code != http.StatusConflict {
		t.Errorf("stale sha: %d", rec.Code)
	}
	if rec := e.do("mia", http.MethodDelete, path+"?sha="+created.SHA, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.git.file("main", "images/python/devcontainer.json"); ok {
		t.Error("the file is left")
	}
	if rec := e.do("mia", http.MethodDelete, path+"?sha="+created.SHA, nil); rec.Code != http.StatusNotFound {
		t.Errorf("delete twice: %d", rec.Code)
	}
	lines := auditLines(t, e.env)
	if l := lines[len(lines)-1]; l["msg"] != "Image deleted" || l["image"] != "python" {
		t.Errorf("audit = %v", l)
	}
}

func TestRebuild_FP11_F_05(t *testing.T) {
	e, _ := newLinkedEnv(t)
	rec := e.do("mia", http.MethodPost, imagesPath+"/python/builds", nil)
	if rec.Code != http.StatusAccepted || decodeBody[gitprovider.Dispatched](t, rec).RunID != 99 {
		t.Fatalf("rebuild: %d %s", rec.Code, rec.Body)
	}
	if len(e.git.dispatched) != 1 || e.git.dispatched[0]["image"] != "python" {
		t.Errorf("dispatched = %v", e.git.dispatched)
	}
	if rec := e.do("mia", http.MethodPost, imagesPath+"/nothing/builds", nil); rec.Code != http.StatusNotFound {
		t.Errorf("rebuild of a missing image: %d", rec.Code)
	}
	delete(e.git.files["main"], ".github/workflows/ide-images.yaml")
	rec = e.do("mia", http.MethodPost, imagesPath+"/python/builds", nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "link the repository again") {
		t.Errorf("without workflow: %d %s", rec.Code, rec.Body)
	}
	if b := decodeBody[BuildsResponse](t, e.do("mia", http.MethodGet, imagesPath+"/python/builds", nil)); len(b.Builds) != 0 || b.Running {
		t.Errorf("builds without workflow = %+v", b)
	}
	if l := auditLines(t, e.env); l[len(l)-1]["msg"] != "Image rebuild started" {
		t.Errorf("audit = %v", l[len(l)-1])
	}
}

func TestDigest_FP11_F_06_F_07(t *testing.T) {
	e, _ := newLinkedEnv(t)
	digest := "sha256:" + strings.Repeat("c", 64)
	e.reg.digests["ghcr.io/acme/python:1.0.0"] = digest

	rec := e.do("mia", http.MethodGet, imagesPath+"/python/digest?version=1.0.0", nil)
	got := decodeBody[DigestResponse](t, rec)
	if rec.Code != http.StatusOK || got.Image != "ghcr.io/acme/python:1.0.0@"+digest || got.ImageRepository != "devboxes" {
		t.Fatalf("digest: %d %s", rec.Code, rec.Body)
	}
	for _, tt := range []struct {
		query string
		want  int
	}{
		{"", 422}, {"?version=1.0", 422}, {"?version=2.0.0", 404},
	} {
		if rec := e.do("mia", http.MethodGet, imagesPath+"/python/digest"+tt.query, nil); rec.Code != tt.want {
			t.Errorf("%q: %d, want %d", tt.query, rec.Code, tt.want)
		}
	}

	// A private registry needs the pull credentials of the repository (FP11-F-07).
	e.reg.private = true
	if rec := e.do("mia", http.MethodGet, imagesPath+"/python/digest?version=1.0.0", nil); rec.Code != 422 {
		t.Errorf("private without credentials: %d", rec.Code)
	}
	e.do("mia", http.MethodPatch, "/api/image-repos/devboxes", RepoRequest{PullUser: new("bot"), PullToken: new(pullToken)})
	if rec := e.do("mia", http.MethodGet, imagesPath+"/python/digest?version=1.0.0", nil); rec.Code != http.StatusOK {
		t.Fatalf("private with credentials: %d %s", rec.Code, rec.Body)
	}
	if c := e.reg.creds[len(e.reg.creds)-1]; c == nil || c.Username != "bot" || c.Password != pullToken {
		t.Errorf("credentials = %+v", c)
	}
}

func TestBuildsOf_FP11_F_05(t *testing.T) {
	commits := []gitprovider.Commit{{SHA: "a"}, {SHA: "b"}}
	runs := make([]gitprovider.Run, 0, 17)
	for i := range 15 {
		runs = append(runs, gitprovider.Run{ID: int64(i), Event: "push", Commit: "a"})
	}
	runs = append(runs, gitprovider.Run{ID: 100, Event: "workflow_dispatch", Title: "Rebuild go"},
		gitprovider.Run{ID: 101, Event: "schedule", Commit: "a"})
	if got := buildsOf("python", commits, runs); len(got) != maxBuilds {
		t.Errorf("builds = %d, want %d", len(got), maxBuilds)
	}
	if got := buildsOf("python", commits, runs[15:]); len(got) != 0 {
		t.Errorf("foreign runs attributed: %+v", got)
	}
}
