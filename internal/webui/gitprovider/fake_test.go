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

package gitprovider

import (
	"crypto/sha1" //nolint:gosec // fake blob SHAs, as Git computes them
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

const (
	fakeToken = "fake-token"
	fakeOwner = "acme"
	fakeName  = "images"
)

// fakeAPI is an in-memory GitHub or Gitea API for one repository, shaped like the providers'
// documented answers (GitHub REST 2026-03-10, Gitea 28.4 swagger).
type fakeAPI struct {
	t        *testing.T
	provider idev1alpha1.GitProvider

	mu            sync.Mutex
	files         map[string]string // path -> content
	branches      []string
	defaultBranch string
	empty         bool
	archived      bool
	push          bool
	hasActions    bool
	runs          []map[string]any
	secrets       map[string]string
	commits       int
	// fail answers matching requests ("METHOD path-suffix") with a status, headers and message.
	fail map[string]fakeFailure
	// requests records "METHOD path?query" and the last body per request.
	requests []string
	bodies   map[string]map[string]any
}

type fakeFailure struct {
	status  int
	header  map[string]string
	message string
}

func newFakeAPI(t *testing.T, provider idev1alpha1.GitProvider) (*fakeAPI, *httptest.Server) {
	f := &fakeAPI{
		t: t, provider: provider, files: map[string]string{}, branches: []string{"main"},
		defaultBranch: "main", push: true, hasActions: true, secrets: map[string]string{},
		fail: map[string]fakeFailure{}, bodies: map[string]map[string]any{},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeAPI) client(t *testing.T, srv *httptest.Server, branch string) Provider {
	t.Helper()
	base := srv.URL
	if f.provider == idev1alpha1.ProviderGitea {
		base += "/api/v1"
	}
	url := "https://github.com/" + fakeOwner + "/" + fakeName
	if f.provider == idev1alpha1.ProviderGitea {
		url = "https://git.example.test/" + fakeOwner + "/" + fakeName
	}
	p, err := New(Config{Provider: f.provider, URL: url, Branch: branch, Token: fakeToken, APIBase: base, HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func blobSHA(content string) string {
	h := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(content), content))) //nolint:gosec // Git's blob hash
	return hex.EncodeToString(h[:])
}

func (f *fakeAPI) write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (f *fakeAPI) errorBody(w http.ResponseWriter, status int, msg string) {
	f.write(w, status, map[string]any{"message": msg})
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	path := r.URL.EscapedPath()
	if f.provider == idev1alpha1.ProviderGitea {
		path = strings.TrimPrefix(path, "/api/v1")
	}
	key := r.Method + " " + path
	f.requests = append(f.requests, key+"?"+r.URL.RawQuery)
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.bodies[key] = body

	if !f.authorized(w, r) || f.injectFailure(w, r, path) {
		return
	}
	prefix := "/repos/" + fakeOwner + "/" + fakeName
	if !strings.HasPrefix(path, prefix) {
		f.errorBody(w, 404, "Not Found")
		return
	}
	f.route(w, r, strings.TrimPrefix(path, prefix), body)
}

// authorized checks the provider's authentication headers.
func (f *fakeAPI) authorized(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case f.provider == idev1alpha1.ProviderGitHub && r.Header.Get("Authorization") != "Bearer "+fakeToken:
		f.errorBody(w, 401, "Bad credentials")
	case f.provider == idev1alpha1.ProviderGitHub && r.Header.Get("X-GitHub-Api-Version") != GitHubAPIVersion:
		f.errorBody(w, 400, "missing API version")
	case f.provider == idev1alpha1.ProviderGitea && r.Header.Get("Authorization") != "token "+fakeToken:
		f.errorBody(w, 401, "token is required")
	default:
		return true
	}
	return false
}

// injectFailure answers with a configured failure.
func (f *fakeAPI) injectFailure(w http.ResponseWriter, r *http.Request, path string) bool {
	for suffix, fail := range f.fail {
		if strings.HasPrefix(suffix, r.Method+" ") && strings.HasSuffix(path, strings.TrimPrefix(suffix, r.Method+" ")) {
			for k, v := range fail.header {
				w.Header().Set(k, v)
			}
			f.errorBody(w, fail.status, fail.message)
			return true
		}
	}
	return false
}

func (f *fakeAPI) route(w http.ResponseWriter, r *http.Request, rest string, body map[string]any) {
	switch {
	case rest == "" && r.Method == http.MethodGet:
		repo := map[string]any{
			"default_branch": f.defaultBranch, "private": true, "archived": f.archived,
			"permissions": map[string]bool{"push": f.push, "pull": true},
		}
		if f.provider == idev1alpha1.ProviderGitea {
			repo["empty"], repo["has_actions"] = f.empty, f.hasActions
		}
		f.write(w, 200, repo)
	case rest == "/branches":
		list := []map[string]string{}
		if !f.empty {
			for _, b := range f.branches {
				list = append(list, map[string]string{"name": b})
			}
		}
		f.write(w, 200, list)
	case strings.HasPrefix(rest, "/branches/"):
		name := strings.TrimPrefix(rest, "/branches/")
		for _, b := range f.branches {
			if b == name && !f.empty {
				f.write(w, 200, map[string]string{"name": b})
				return
			}
		}
		f.errorBody(w, 404, "Branch not found")
	case rest == "/contents" || strings.HasPrefix(rest, "/contents/"):
		f.serveContents(w, r, strings.TrimPrefix(strings.TrimPrefix(rest, "/contents"), "/"), body)
	case rest == "/commits":
		if f.empty {
			f.errorBody(w, 409, "Git Repository is empty.")
			return
		}
		f.write(w, 200, []map[string]any{
			{"sha": "c2", "html_url": "https://x/c2", "commit": map[string]any{"message": "second", "author": map[string]any{"name": "alice", "date": "2026-12-09T10:00:00Z"}}},
			{"sha": "c1", "html_url": "https://x/c1", "commit": map[string]any{"message": "first", "author": map[string]any{"name": "bob", "date": ""}}},
		})
	case rest == "/actions/runs":
		f.write(w, 200, map[string]any{"total_count": len(f.runs), "workflow_runs": f.runs})
	case rest == "/actions/workflows/"+WorkflowFile+"/runs":
		f.write(w, 200, map[string]any{"total_count": len(f.runs), "workflow_runs": f.runs})
	case rest == "/actions/workflows/"+WorkflowFile+"/dispatches" && r.Method == http.MethodPost:
		if f.provider == idev1alpha1.ProviderGitea && r.URL.Query().Get("return_run_details") != "true" {
			w.WriteHeader(204)
			return
		}
		f.write(w, 200, map[string]any{"workflow_run_id": 77, "run_url": "https://api/x/77", "html_url": "https://x/runs/77"})
	case strings.HasPrefix(rest, "/actions/secrets/") && r.Method == http.MethodPut:
		f.secrets[strings.TrimPrefix(rest, "/actions/secrets/")] = fmt.Sprint(body["data"])
		w.WriteHeader(201)
	default:
		f.errorBody(w, 404, "Not Found")
	}
}

func (f *fakeAPI) serveContents(w http.ResponseWriter, r *http.Request, p string, body map[string]any) {
	branch := r.URL.Query().Get("ref")
	if r.Method != http.MethodGet {
		branch, _ = body["branch"].(string)
	}
	if branch == "" {
		branch = f.defaultBranch
	}
	if f.empty && r.Method == http.MethodGet {
		f.errorBody(w, 404, "This repository is empty.")
		return
	}
	if !f.empty && !strings.Contains(" "+strings.Join(f.branches, " ")+" ", " "+branch+" ") {
		f.errorBody(w, 404, "Branch not found")
		return
	}
	old, exists := f.files[p]
	sha, _ := body["sha"].(string)
	conflict := func() {
		if f.provider == idev1alpha1.ProviderGitHub {
			f.errorBody(w, 409, p+" does not match "+sha)
			return
		}
		f.errorBody(w, 422, "sha does not match [given: "+sha+", expected: "+blobSHA(old)+"]")
	}
	commit := func(status int, content *string) {
		f.commits++
		f.empty = false
		resp := map[string]any{"commit": map[string]any{
			"sha": fmt.Sprintf("commit%d", f.commits), "html_url": "https://x/commit", "message": body["message"],
		}}
		if content != nil {
			resp["content"] = map[string]any{"sha": blobSHA(*content), "path": p}
		} else {
			resp["content"] = nil
		}
		f.write(w, status, resp)
	}
	if r.Method == http.MethodGet {
		f.readContents(w, p, old, exists)
		return
	}
	switch r.Method {
	case http.MethodPost: // Gitea create
		if f.provider != idev1alpha1.ProviderGitea {
			f.errorBody(w, 404, "Not Found")
			return
		}
		if exists {
			f.errorBody(w, 422, "repository file already exists [path: "+p+"]")
			return
		}
		content := decode(body)
		f.files[p] = content
		commit(201, &content)
	case http.MethodPut:
		if f.provider == idev1alpha1.ProviderGitea && sha == "" {
			f.errorBody(w, 422, "sha is required")
			return
		}
		if exists && sha != blobSHA(old) {
			if sha == "" {
				f.errorBody(w, 422, "Invalid request.\n\n\"sha\" wasn't supplied.")
				return
			}
			conflict()
			return
		}
		if !exists && sha != "" {
			f.errorBody(w, 404, "Not Found")
			return
		}
		content := decode(body)
		f.files[p] = content
		status := 200
		if !exists {
			status = 201
		}
		commit(status, &content)
	case http.MethodDelete:
		if !exists {
			f.errorBody(w, 404, "Not Found")
			return
		}
		if sha != blobSHA(old) {
			conflict()
			return
		}
		delete(f.files, p)
		commit(200, nil)
	}
}

// readContents answers a GET of a file or a directory.
func (f *fakeAPI) readContents(w http.ResponseWriter, p, old string, exists bool) {
	if exists {
		f.write(w, 200, map[string]any{"type": "file", "name": p[strings.LastIndex(p, "/")+1:], "path": p,
			"sha": blobSHA(old), "encoding": "base64", "content": wrap(base64.StdEncoding.EncodeToString([]byte(old)))})
		return
	}
	var list []map[string]any
	dir := strings.TrimSuffix(p, "/") + "/"
	if p == "" {
		dir = ""
	}
	seen := map[string]bool{}
	for name := range f.files {
		if !strings.HasPrefix(name, dir) {
			continue
		}
		first, more, _ := strings.Cut(strings.TrimPrefix(name, dir), "/")
		if seen[first] {
			continue
		}
		seen[first] = true
		typ := "file"
		if more != "" {
			typ = "dir"
		}
		list = append(list, map[string]any{"type": typ, "name": first, "path": dir + first, "sha": "x"})
	}
	if list == nil {
		if p == "" {
			f.write(w, 200, []any{})
			return
		}
		f.errorBody(w, 404, "Not Found")
		return
	}
	slices.SortFunc(list, func(a, b map[string]any) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
	f.write(w, 200, list)
}

func decode(body map[string]any) string {
	s, _ := body["content"].(string)
	b, _ := base64.StdEncoding.DecodeString(s)
	return string(b)
}

// wrap breaks base64 into lines of 60 characters, as both providers do.
func wrap(s string) string {
	var b strings.Builder
	for len(s) > 60 {
		b.WriteString(s[:60] + "\n")
		s = s[60:]
	}
	b.WriteString(s)
	return b.String()
}

// providers runs a subtest per provider.
func providers(t *testing.T, fn func(t *testing.T, provider idev1alpha1.GitProvider)) {
	for _, p := range []idev1alpha1.GitProvider{idev1alpha1.ProviderGitHub, idev1alpha1.ProviderGitea} {
		t.Run(string(p), func(t *testing.T) { fn(t, p) })
	}
}
