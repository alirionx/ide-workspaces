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

// Package gitprovider talks to the Git repository of an image repository (FP-11, ADR-0019): it
// reads and commits files, checks the token's access, dispatches the build workflow, lists its
// runs and, for Gitea, sets repository secrets. GitHub and Gitea sit behind one interface; the
// token is sent only in the Authorization header and never appears in errors.
package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// WorkflowFile is the file name of the platform's build workflow (FP11-F-03).
const WorkflowFile = "ide-images.yaml"

// Provider is a linked Git repository on one branch.
type Provider interface {
	// Check reads the repository and the branch and probes the read permissions the platform
	// needs. Write permissions cannot be probed without writing; a missing one is named by the
	// first commit or dispatch that needs it (FP11-F-02, FP11-F-09).
	Check(ctx context.Context) (Info, error)
	// GetFile reads a file on the branch; ErrNotFound if it does not exist.
	GetFile(ctx context.Context, path string) (File, error)
	// ListDir lists a directory on the branch; ErrNotFound if it does not exist.
	ListDir(ctx context.Context, path string) ([]Entry, error)
	// PutFile commits a file. An empty sha creates the file; otherwise sha must be the blob SHA
	// of the file being replaced, and a different one is ErrConflict (FP11-F-04).
	PutFile(ctx context.Context, path string, content []byte, sha, message string) (Commit, error)
	// DeleteFile commits the deletion of a file with the given blob SHA.
	DeleteFile(ctx context.Context, path, sha, message string) (Commit, error)
	// Commits lists the latest commits on the branch that touch path, newest first.
	Commits(ctx context.Context, path string, limit int) ([]Commit, error)
	// Dispatch starts the workflow on the branch with the given inputs (FP11-F-05).
	Dispatch(ctx context.Context, workflow string, inputs map[string]string) (Dispatched, error)
	// Runs lists the latest runs of the workflow on the branch, newest first; ErrNotFound if the
	// workflow does not exist.
	Runs(ctx context.Context, workflow string, limit int) ([]Run, error)
	// SetSecret sets a repository Actions secret; ErrUnsupported on GitHub, whose workflow pushes
	// with GITHUB_TOKEN (FP11-F-03).
	SetSecret(ctx context.Context, name, value string) error
}

// Config describes a linked repository.
type Config struct {
	Provider idev1alpha1.GitProvider
	// URL is https://<host>/<owner>/<repository>, as in the ImageRepository.
	URL    string
	Branch string
	Token  string
	// APIBase overrides the API endpoint, for tests.
	APIBase string
	// HTTP is the client to use; nil means a client with a 20 second timeout.
	HTTP *http.Client
}

// Info is what Check found out about the repository.
type Info struct {
	DefaultBranch string `json:"defaultBranch"`
	// Empty is true for a repository without commits; files then go to the default branch.
	Empty   bool `json:"empty"`
	Private bool `json:"private"`
}

// File is a file with its blob SHA.
type File struct {
	Path    string
	SHA     string
	Content []byte
}

// Entry is a directory entry.
type Entry struct {
	Name string
	Path string
	// Type is "file", "dir", "symlink" or "submodule".
	Type string
	SHA  string
}

// Commit is a commit on the branch.
type Commit struct {
	SHA     string    `json:"sha"`
	Message string    `json:"message,omitempty"`
	Author  string    `json:"author,omitempty"`
	Date    time.Time `json:"date,omitzero"`
	URL     string    `json:"url,omitempty"`
	// FileSHA is the new blob SHA after PutFile.
	FileSHA string `json:"-"`
}

// Dispatched is a started workflow run. Both providers return it with API version 2026-03-10 of
// GitHub and return_run_details of Gitea; RunID is 0 if the provider returned no details.
type Dispatched struct {
	RunID int64  `json:"runID,omitempty"`
	URL   string `json:"url,omitempty"`
}

// RunState is the normalized state of a workflow run.
type RunState string

// Run states.
const (
	RunQueued    RunState = "queued"
	RunRunning   RunState = "running"
	RunSucceeded RunState = "succeeded"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
	RunSkipped   RunState = "skipped"
)

// Done reports whether the run has finished.
func (s RunState) Done() bool { return s != RunQueued && s != RunRunning }

// Run is a workflow run.
type Run struct {
	ID      int64     `json:"id"`
	Number  int64     `json:"number"`
	State   RunState  `json:"state"`
	Event   string    `json:"event"`
	Title   string    `json:"title"`
	Commit  string    `json:"commit"`
	URL     string    `json:"url"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Repo is a parsed repository URL.
type Repo struct {
	// Host includes the port, if any.
	Host  string
	Owner string
	Name  string
}

// ParseURL splits https://<host>/<owner>/<repository>.
func ParseURL(raw string) (Repo, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != schemeHTTPS || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return Repo{}, fmt.Errorf("url must be https://<host>/<owner>/<repository>")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.HasSuffix(parts[1], ".git") {
		return Repo{}, fmt.Errorf("url must be https://<host>/<owner>/<repository>")
	}
	return Repo{Host: u.Host, Owner: parts[0], Name: parts[1]}, nil
}

// Registry returns the registry and namespace the repository's images are pushed to
// (FP11-F-02): ghcr.io/<owner> for GitHub, <host>/<owner> for Gitea, in lower case as OCI
// requires.
func Registry(provider idev1alpha1.GitProvider, repoURL string) (string, error) {
	r, err := ParseURL(repoURL)
	if err != nil {
		return "", err
	}
	host := strings.ToLower(r.Host)
	if provider == idev1alpha1.ProviderGitHub {
		host = "ghcr.io"
	}
	return host + "/" + strings.ToLower(r.Owner), nil
}

// WorkflowPath returns the path of the build workflow in the repository (FP11-F-03).
func WorkflowPath(provider idev1alpha1.GitProvider) string {
	if provider == idev1alpha1.ProviderGitea {
		return ".gitea/workflows/" + WorkflowFile
	}
	return ".github/workflows/" + WorkflowFile
}

// New returns the Provider for cfg.
func New(cfg Config) (Provider, error) {
	repo, err := ParseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if cfg.Branch == "" {
		return nil, fmt.Errorf("the branch is missing")
	}
	cfg.HTTP = SameHost(cfg.HTTP)
	switch cfg.Provider {
	case idev1alpha1.ProviderGitHub:
		return newGitHub(cfg, repo), nil
	case idev1alpha1.ProviderGitea:
		return newGitea(cfg, repo), nil
	default:
		return nil, fmt.Errorf("unknown provider %q", cfg.Provider)
	}
}

const schemeHTTPS = "https"

// SameHost returns a copy of c, or a new client for nil, that follows redirects only to the same
// host and only over HTTPS. Otherwise a server that an image maintainer names could send the web UI,
// with the body of a write, to any address inside the cluster (NF-05).
func SameHost(c *http.Client) *http.Client {
	out := &http.Client{Timeout: 20 * time.Second}
	if c != nil {
		*out = *c
	}
	out.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		switch {
		case req.URL.Scheme != schemeHTTPS || req.URL.Host != via[0].URL.Host:
			return fmt.Errorf("it redirects to %s://%s, which is not followed", req.URL.Scheme, req.URL.Host)
		case len(via) >= 5:
			return errors.New("it redirects too often")
		}
		return nil
	}
	return out
}

// httpLink keeps an address that a provider sent only if a browser may open it.
func httpLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != schemeHTTPS && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return s
}

// runState normalizes the status and conclusion of a run, which both providers report like
// GitHub (status queued, in_progress or completed with a conclusion); Gitea's own state names
// are accepted as well.
func runState(status, conclusion string) RunState {
	if status == "completed" {
		status = conclusion
	}
	switch status {
	case "queued", "requested", "waiting", "pending", "blocked":
		return RunQueued
	case "in_progress", "running":
		return RunRunning
	case "success":
		return RunSucceeded
	case "cancelled":
		return RunCancelled
	case "skipped", "neutral":
		return RunSkipped
	default: // failure, timed_out, startup_failure, action_required, stale, unknown
		return RunFailed
	}
}

// escapePath escapes every segment of a slash-separated path.
func escapePath(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
