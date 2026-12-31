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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func TestParseURLAndRegistry_FP11_F_02(t *testing.T) {
	tests := []struct {
		name     string
		provider idev1alpha1.GitProvider
		url      string
		registry string
		workflow string
		wantErr  bool
	}{
		{"github", idev1alpha1.ProviderGitHub, "https://github.com/Alirionx/ide-images-test", "ghcr.io/alirionx", ".github/workflows/ide-images.yaml", false},
		{"gitea with port", idev1alpha1.ProviderGitea, "https://Git.Example.test:3443/Team/images", "git.example.test:3443/team", ".gitea/workflows/ide-images.yaml", false},
		{"http", idev1alpha1.ProviderGitea, "http://git.example.test/team/images", "", "", true},
		{"git suffix", idev1alpha1.ProviderGitHub, "https://github.com/a/b.git", "", "", true},
		{"no repository", idev1alpha1.ProviderGitHub, "https://github.com/a", "", "", true},
		{"deeper path", idev1alpha1.ProviderGitHub, "https://github.com/a/b/c", "", "", true},
		{"query", idev1alpha1.ProviderGitHub, "https://github.com/a/b?x=1", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Registry(tt.provider, tt.url)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			if got != tt.registry {
				t.Errorf("registry = %q, want %q", got, tt.registry)
			}
			if !tt.wantErr && WorkflowPath(tt.provider) != tt.workflow {
				t.Errorf("workflow = %q, want %q", WorkflowPath(tt.provider), tt.workflow)
			}
		})
	}
	if _, err := New(Config{Provider: "gitlab", URL: "https://gitlab.com/a/b", Branch: "main"}); err == nil {
		t.Error("unknown provider accepted")
	}
	if _, err := New(Config{Provider: idev1alpha1.ProviderGitHub, URL: "https://github.com/a/b"}); err == nil {
		t.Error("missing branch accepted")
	}
}

func TestFiles_FP11_F_04(t *testing.T) {
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		ctx := context.Background()
		f, srv := newFakeAPI(t, provider)
		p := f.client(t, srv, "main")
		const path = "images/python/devcontainer.json"

		if _, err := p.GetFile(ctx, path); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), path) {
			t.Fatalf("missing file: %v", err)
		}
		long := `{"image":"base","customizations":{"ide-workspaces":{"version":"1.0.0","description":"` + strings.Repeat("x", 200) + `"}}}`
		created, err := p.PutFile(ctx, path, []byte(long), "", "Create image python (alice)")
		if err != nil {
			t.Fatal(err)
		}
		if created.SHA == "" || created.FileSHA != blobSHA(long) {
			t.Fatalf("commit = %+v", created)
		}
		if body := f.lastBody(t, path); body["branch"] != "main" || body["message"] != "Create image python (alice)" {
			t.Errorf("create body = %v", body)
		}
		if _, err := p.PutFile(ctx, path, []byte("again"), "", "create twice"); !errors.Is(err, ErrConflict) {
			t.Errorf("creating an existing file: %v", err)
		}

		got, err := p.GetFile(ctx, path)
		if err != nil || string(got.Content) != long || got.SHA != blobSHA(long) {
			t.Fatalf("get = %+v, %v", got, err)
		}
		if _, err := p.GetFile(ctx, "images"); !errors.Is(err, ErrInvalid) {
			t.Errorf("reading a directory as a file: %v", err)
		}

		updated, err := p.PutFile(ctx, path, []byte("v2"), got.SHA, "Update image python")
		if err != nil || updated.FileSHA != blobSHA("v2") {
			t.Fatalf("update = %+v, %v", updated, err)
		}
		_, err = p.PutFile(ctx, path, []byte("v3"), got.SHA, "stale")
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "changed in Git") {
			t.Fatalf("stale SHA: %v", err)
		}

		if _, err := p.PutFile(ctx, "images/go/devcontainer.json", []byte("go"), "", "Create image go"); err != nil {
			t.Fatal(err)
		}
		entries, err := p.ListDir(ctx, "images")
		if err != nil || len(entries) != 2 || entries[0].Name != "go" || entries[0].Type != "dir" || entries[1].Name != "python" {
			t.Fatalf("list = %+v, %v", entries, err)
		}
		if _, err := p.ListDir(ctx, path); !errors.Is(err, ErrInvalid) {
			t.Errorf("listing a file: %v", err)
		}
		if _, err := p.ListDir(ctx, "nothing"); !errors.Is(err, ErrNotFound) {
			t.Errorf("listing a missing directory: %v", err)
		}

		if _, err := p.DeleteFile(ctx, path, got.SHA, "stale delete"); !errors.Is(err, ErrConflict) {
			t.Errorf("stale delete: %v", err)
		}
		if _, err := p.DeleteFile(ctx, path, updated.FileSHA, "Delete image python"); err != nil {
			t.Fatal(err)
		}
		if _, err := p.GetFile(ctx, path); !errors.Is(err, ErrNotFound) {
			t.Errorf("after delete: %v", err)
		}
	})
}

func (f *fakeAPI) lastBody(t *testing.T, path string) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range []string{"POST", "PUT"} {
		if b, ok := f.bodies[m+" /repos/"+fakeOwner+"/"+fakeName+"/contents/"+path]; ok {
			return b
		}
	}
	t.Fatalf("no write to %s", path)
	return nil
}

func TestCheck_FP11_F_02(t *testing.T) {
	tests := []struct {
		name     string
		branch   string
		setup    func(f *fakeAPI)
		want     Info
		wantKind Kind
		wantMsg  string
		wantPerm string
	}{
		{name: "ready", branch: "main", want: Info{DefaultBranch: "main", Private: true}},
		{name: "other branch", branch: "images", setup: func(f *fakeAPI) { f.branches = append(f.branches, "images") }, want: Info{DefaultBranch: "main", Private: true}},
		{name: "missing branch", branch: "dev", wantKind: KindNotFound, wantMsg: "branch dev does not exist"},
		{name: "empty repository", branch: "main", setup: func(f *fakeAPI) { f.empty = true }, want: Info{DefaultBranch: "main", Private: true, Empty: true}},
		{name: "empty repository, other branch", branch: "dev", setup: func(f *fakeAPI) { f.empty = true }, wantKind: KindInvalid, wantMsg: "link its default branch main"},
		{name: "no push", branch: "main", setup: func(f *fakeAPI) { f.push = false }, wantKind: KindForbidden, wantMsg: "cannot push"},
		{name: "archived", branch: "main", setup: func(f *fakeAPI) { f.archived = true }, wantKind: KindInvalid, wantMsg: "archived"},
		{name: "unknown repository", branch: "main", setup: func(f *fakeAPI) {
			f.fail["GET /repos/"+fakeOwner+"/"+fakeName] = fakeFailure{status: 404, message: "Not Found"}
		}, wantKind: KindNotFound, wantMsg: "acme/images does not exist"},
		{name: "expired token", branch: "main", setup: func(f *fakeAPI) {
			f.fail["GET /repos/"+fakeOwner+"/"+fakeName] = fakeFailure{status: 401, message: "Bad credentials"}
		}, wantKind: KindUnauthorized, wantMsg: "invalid or expired"},
	}
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				f, srv := newFakeAPI(t, provider)
				if tt.setup != nil {
					tt.setup(f)
				}
				info, err := f.client(t, srv, tt.branch).Check(context.Background())
				if tt.wantKind != "" {
					if KindOf(err) != tt.wantKind || !strings.Contains(err.Error(), tt.wantMsg) {
						t.Fatalf("err = %v (%s), want %s containing %q", err, KindOf(err), tt.wantKind, tt.wantMsg)
					}
					return
				}
				if err != nil || info != tt.want {
					t.Fatalf("info = %+v, %v, want %+v", info, err, tt.want)
				}
			})
		}
	})

	t.Run("github names the missing permission", func(t *testing.T) {
		f, srv := newFakeAPI(t, idev1alpha1.ProviderGitHub)
		f.fail["GET /actions/runs"] = fakeFailure{status: 403, message: "Resource not accessible by personal access token",
			header: map[string]string{"X-Accepted-GitHub-Permissions": "actions=read"}}
		_, err := f.client(t, srv, "main").Check(context.Background())
		var e *Error
		if !errors.As(err, &e) || e.Kind != KindForbidden || e.Permission != "Actions (read)" || !strings.Contains(e.Message, "Actions (read)") {
			t.Fatalf("err = %#v", err)
		}
	})
	t.Run("gitea names the missing scope", func(t *testing.T) {
		f, srv := newFakeAPI(t, idev1alpha1.ProviderGitea)
		f.fail["GET /contents"] = fakeFailure{status: 403, message: "token does not have at least one of required scope(s), required=[read:repository], token scope=read:user"}
		_, err := f.client(t, srv, "main").Check(context.Background())
		var e *Error
		if !errors.As(err, &e) || e.Permission != "read:repository" {
			t.Fatalf("err = %#v", err)
		}
	})
	t.Run("gitea with actions disabled", func(t *testing.T) {
		f, srv := newFakeAPI(t, idev1alpha1.ProviderGitea)
		f.hasActions = false
		if _, err := f.client(t, srv, "main").Check(context.Background()); KindOf(err) != KindInvalid || !strings.Contains(err.Error(), "Actions are disabled") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestEmptyRepository_FP11_F_03(t *testing.T) {
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		ctx := context.Background()
		f, srv := newFakeAPI(t, provider)
		f.empty = true
		p := f.client(t, srv, "main")
		if _, err := p.Check(ctx); err != nil {
			t.Fatal(err)
		}
		if commits, err := p.Commits(ctx, "images", 5); err != nil || len(commits) != 0 {
			t.Fatalf("commits of an empty repository = %v, %v", commits, err)
		}
		if _, err := p.PutFile(ctx, "images/README.md", []byte("# Images"), "", "Bootstrap"); err != nil {
			t.Fatal(err)
		}
		if body := f.lastBody(t, "images/README.md"); body["branch"] != nil {
			t.Errorf("the first commit names branch %v; it must go to the default branch", body["branch"])
		}
		if _, err := p.PutFile(ctx, "images/x/devcontainer.json", []byte("{}"), "", "second"); err != nil {
			t.Fatal(err)
		}
		if body := f.lastBody(t, "images/x/devcontainer.json"); body["branch"] != "main" {
			t.Errorf("later commits must name the branch: %v", body)
		}
	})
}

func TestCommits_FP11_F_05(t *testing.T) {
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		f, srv := newFakeAPI(t, provider)
		commits, err := f.client(t, srv, "main").Commits(context.Background(), "images/python/", 1)
		if err != nil || len(commits) != 1 || commits[0].SHA != "c2" || commits[0].Author != "alice" ||
			!commits[0].Date.Equal(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("commits = %+v, %v", commits, err)
		}
		q := f.requests[len(f.requests)-1]
		if !strings.Contains(q, "path=images%2Fpython") || !strings.Contains(q, "sha=main") {
			t.Errorf("query = %s", q)
		}
	})
}

func TestDispatchAndRuns_FP11_F_05(t *testing.T) {
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		ctx := context.Background()
		f, srv := newFakeAPI(t, provider)
		p := f.client(t, srv, "main")

		d, err := p.Dispatch(ctx, WorkflowFile, map[string]string{"image": "python"})
		if err != nil || d.RunID != 77 || d.URL != "https://x/runs/77" {
			t.Fatalf("dispatch = %+v, %v", d, err)
		}
		body := f.bodies["POST /repos/"+fakeOwner+"/"+fakeName+"/actions/workflows/"+WorkflowFile+"/dispatches"]
		if body["ref"] != "main" || body["inputs"].(map[string]any)["image"] != "python" {
			t.Errorf("dispatch body = %v", body)
		}

		f.runs = []map[string]any{
			{"id": 5, "run_number": 5, "status": "in_progress", "event": "workflow_dispatch", "display_title": "Build python", "head_sha": "c2", "html_url": "https://x/runs/5", "created_at": "2026-12-09T10:00:00Z", "updated_at": "2026-12-09T10:01:00Z"},
			{"id": 4, "run_number": 4, "status": "completed", "conclusion": "success", "event": "push", "head_sha": "c1"},
			{"id": 3, "status": "completed", "conclusion": "failure"},
			{"id": 2, "status": "completed", "conclusion": "cancelled"},
			{"id": 1, "status": "queued", "created_at": nil},
		}
		runs, err := p.Runs(ctx, WorkflowFile, 10)
		if err != nil || len(runs) != 5 {
			t.Fatalf("runs = %+v, %v", runs, err)
		}
		want := []RunState{RunRunning, RunSucceeded, RunFailed, RunCancelled, RunQueued}
		for i, r := range runs {
			if r.State != want[i] {
				t.Errorf("run %d: state %s, want %s", r.ID, r.State, want[i])
			}
		}
		if runs[0].Title != "Build python" || runs[0].Commit != "c2" || runs[0].URL != "https://x/runs/5" || runs[0].Created.IsZero() || runs[0].State.Done() || !runs[1].State.Done() {
			t.Errorf("run 5 = %+v", runs[0])
		}
		q := f.requests[len(f.requests)-1]
		if !strings.Contains(q, "branch=main") {
			t.Errorf("runs query = %s", q)
		}

		f.fail["POST /dispatches"] = fakeFailure{status: 404, message: "Not Found"}
		if _, err := p.Dispatch(ctx, WorkflowFile, nil); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "link the repository again") {
			t.Errorf("missing workflow: %v", err)
		}
	})
}

func TestRunState_FP11_F_05(t *testing.T) {
	tests := []struct {
		status, conclusion string
		want               RunState
	}{
		{"queued", "", RunQueued}, {"waiting", "", RunQueued}, {"pending", "", RunQueued}, {"requested", "", RunQueued},
		{"in_progress", "", RunRunning}, {"running", "", RunRunning},
		{"completed", "success", RunSucceeded}, {"success", "", RunSucceeded},
		{"completed", "failure", RunFailed}, {"completed", "timed_out", RunFailed}, {"failure", "", RunFailed},
		{"completed", "cancelled", RunCancelled}, {"completed", "skipped", RunSkipped}, {"skipped", "", RunSkipped},
	}
	for _, tt := range tests {
		if got := runState(tt.status, tt.conclusion); got != tt.want {
			t.Errorf("runState(%q, %q) = %s, want %s", tt.status, tt.conclusion, got, tt.want)
		}
	}
}

func TestSetSecret_FP11_F_03(t *testing.T) {
	f, srv := newFakeAPI(t, idev1alpha1.ProviderGitea)
	if err := f.client(t, srv, "main").SetSecret(context.Background(), "IDE_REGISTRY_TOKEN", "registry-secret"); err != nil {
		t.Fatal(err)
	}
	if f.secrets["IDE_REGISTRY_TOKEN"] != "registry-secret" {
		t.Errorf("secrets = %v", f.secrets)
	}

	g, gsrv := newFakeAPI(t, idev1alpha1.ProviderGitHub)
	if err := g.client(t, gsrv, "main").SetSecret(context.Background(), "X", "y"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("github: %v", err)
	}
}

func TestErrors_FP11_F_09(t *testing.T) {
	tests := []struct {
		name     string
		provider idev1alpha1.GitProvider
		fail     fakeFailure
		wantKind Kind
		wantMsg  string
		wantPerm string
	}{
		{"github rate limit", idev1alpha1.ProviderGitHub, fakeFailure{status: 403, message: "API rate limit exceeded",
			header: map[string]string{"X-Ratelimit-Remaining": "0", "Retry-After": "30"}}, KindRateLimited, "try again in 30s", ""},
		{"github secondary rate limit", idev1alpha1.ProviderGitHub, fakeFailure{status: 429, message: "You have exceeded a secondary rate limit"}, KindRateLimited, "limits the number", ""},
		{"github contents write", idev1alpha1.ProviderGitHub, fakeFailure{status: 403, message: "Resource not accessible by personal access token",
			header: map[string]string{"X-Accepted-GitHub-Permissions": "contents=write; workflows=write"}}, KindForbidden, "Contents (read and write)", "Contents (read and write)"},
		{"github workflows", idev1alpha1.ProviderGitHub, fakeFailure{status: 403, message: "Resource not accessible by personal access token",
			header: map[string]string{"X-Accepted-GitHub-Permissions": "workflows=write,pull_requests=read"}}, KindForbidden, "Workflows (read and write), Pull Requests (read)", "Workflows (read and write), Pull Requests (read)"},
		{"github forbidden without hint", idev1alpha1.ProviderGitHub, fakeFailure{status: 403, message: "Forbidden"}, KindForbidden, "lacks a permission", ""},
		{"github server error", idev1alpha1.ProviderGitHub, fakeFailure{status: 502, message: "Bad Gateway"}, KindOther, "HTTP 502", ""},
		{"gitea scope", idev1alpha1.ProviderGitea, fakeFailure{status: 403, message: "token does not have at least one of required scope(s), required=[write:repository], token scope=read:repository"}, KindForbidden, "scope write:repository", "write:repository"},
		{"gitea rate limit", idev1alpha1.ProviderGitea, fakeFailure{status: 429, message: "too many"}, KindRateLimited, "limits the number", ""},
		{"gitea locked", idev1alpha1.ProviderGitea, fakeFailure{status: 423, message: "locked"}, KindInvalid, "locked", ""},
		{"gitea validation", idev1alpha1.ProviderGitea, fakeFailure{status: 422, message: "branch name is invalid"}, KindInvalid, "branch name is invalid", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakeAPI(t, tt.provider)
			f.fail["PUT /contents/a.txt"] = tt.fail
			_, err := f.client(t, srv, "main").PutFile(context.Background(), "a.txt", []byte("x"), "abc", "m")
			var e *Error
			if !errors.As(err, &e) || e.Kind != tt.wantKind || !strings.Contains(e.Message, tt.wantMsg) || e.Permission != tt.wantPerm {
				t.Fatalf("err = %#v, want %s containing %q (permission %q)", err, tt.wantKind, tt.wantMsg, tt.wantPerm)
			}
			if e.Status != tt.fail.status || !strings.Contains(e.Detail, tt.fail.message) {
				t.Errorf("status %d, detail %q", e.Status, e.Detail)
			}
		})
	}

	t.Run("wrong token", func(t *testing.T) {
		f, srv := newFakeAPI(t, idev1alpha1.ProviderGitHub)
		p, _ := New(Config{Provider: idev1alpha1.ProviderGitHub, URL: "https://github.com/acme/images", Branch: "main", Token: "wrong", APIBase: srv.URL, HTTP: srv.Client()})
		_ = f
		if _, err := p.GetFile(context.Background(), "x"); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("unreachable host", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.NotFoundHandler())
		base, client := srv.URL, srv.Client()
		srv.Close()
		p, _ := New(Config{Provider: idev1alpha1.ProviderGitea, URL: "https://git.example.test/acme/images", Branch: "main", Token: fakeToken, APIBase: base, HTTP: client})
		_, err := p.Check(context.Background())
		if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "git.example.test cannot be reached") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("cancelled context", func(t *testing.T) {
		_, srv := newFakeAPI(t, idev1alpha1.ProviderGitHub)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		p, _ := New(Config{Provider: idev1alpha1.ProviderGitHub, URL: "https://github.com/acme/images", Branch: "main", Token: fakeToken, APIBase: srv.URL, HTTP: srv.Client()})
		if _, err := p.Check(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	})
}

// TestTokenNeverInErrors_FP11_F_10 checks NF-01: no error text carries the token.
func TestTokenNeverInErrors_FP11_F_10(t *testing.T) {
	providers(t, func(t *testing.T, provider idev1alpha1.GitProvider) {
		ctx := context.Background()
		f, srv := newFakeAPI(t, provider)
		p := f.client(t, srv, "main")
		errs := make([]error, 0, 3)
		_, err := p.GetFile(ctx, "missing")
		errs = append(errs, err)
		f.fail["GET /contents"] = fakeFailure{status: 403, message: "Forbidden"}
		_, err = p.Check(ctx)
		errs = append(errs, err)
		srv.Close()
		_, err = p.Runs(ctx, WorkflowFile, 1)
		errs = append(errs, err)
		for _, err := range errs {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("not a provider error: %v", err)
			}
			if strings.Contains(e.Message+e.Detail, fakeToken) {
				t.Errorf("token in error: %q / %q", e.Message, e.Detail)
			}
		}
	})
}

func TestErrorSentinels_FP11_F_09(t *testing.T) {
	err := &Error{Kind: KindConflict, Message: "x"}
	if !errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		t.Error("errors.Is does not follow the kind")
	}
	if errors.Is(err, &Error{Kind: KindConflict, Message: "other"}) {
		t.Error("a non-sentinel matched")
	}
	if KindOf(errors.New("plain")) != KindOther {
		t.Error("KindOf of a plain error")
	}
}

// TestRedirects_NF_05: a server named by an image maintainer cannot send the web UI, or the body of a
// write, to another address, and bodies that are no answer of a Git provider are not shown.
func TestRedirects_NF_05(t *testing.T) {
	reached := ""
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal details"))
	}))
	defer internal.Close()
	target := ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal details"))
			return
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	p, err := New(Config{Provider: idev1alpha1.ProviderGitea, URL: "https://git.example.test/acme/images", Branch: "main", Token: fakeToken, APIBase: srv.URL, HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	for _, target = range []string{internal.URL + "/x", "https://169.254.169.254/x", srv.URL + "/loop"} {
		_, checkErr := p.Check(t.Context())
		writeErr := p.SetSecret(t.Context(), "NAME", "value")
		for _, err := range []error{checkErr, writeErr} {
			var e *Error
			if !errors.As(err, &e) || e.Kind != KindUnreachable || !strings.Contains(e.Detail, "it redirects") {
				t.Errorf("%s: %+v", target, err)
			}
		}
	}
	if reached != "" {
		t.Errorf("the internal server got %s", reached)
	}
	// The same host may redirect, e.g. for a renamed repository.
	target = srv.URL + "/moved"
	_, err = p.Check(t.Context())
	var e *Error
	if !errors.As(err, &e) || e.Status != http.StatusInternalServerError || strings.Contains(e.Detail, "internal details") {
		t.Errorf("same host: %+v", err)
	}
}

func TestLinksAndMessages_NF_05(t *testing.T) {
	for in, want := range map[string]string{
		"https://git.example.test/a": "https://git.example.test/a", "http://git.example.test/a": "http://git.example.test/a",
		"javascript:alert(1)": "", "//x/y": "", "": "",
	} {
		if got := httpLink(in); got != want {
			t.Errorf("httpLink(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{
		`{"message": "Bad credentials"}`: "Bad credentials", "<html>secret</html>": "no message", `{"other": 1}`: "no message",
		`{"message": "` + strings.Repeat("ä", 400) + `"}`: strings.Repeat("ä", maxMessageLength) + "…",
	} {
		if got := providerMessage([]byte(in)); got != want {
			t.Errorf("providerMessage(%.40s) = %q", in, got)
		}
	}
}
