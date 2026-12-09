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
	"context"
	"crypto/sha1" //nolint:gosec // fake blob SHAs
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/registry"
)

// fakeGit is an in-memory Git provider with one repository per test, behind the same interface
// as GitHub and Gitea (FP-11). Values ending in "-token" are fixtures, not credentials.
type fakeGit struct {
	mu       sync.Mutex
	token    string
	provider idev1alpha1.GitProvider
	branches []string
	empty    bool
	files    map[string]map[string][]byte // branch -> path -> content
	commits  []fakeCommit                 // newest last
	runs     []gitprovider.Run            // newest first
	secrets  map[string]string
	// checkErr fails Check; putErr fails PutFile; runsErr fails Runs.
	checkErr, putErr, runsErr error
	dispatched                []map[string]string
	messages                  []string
}

type fakeCommit struct {
	sha, branch, path string
}

func newFakeGit(provider idev1alpha1.GitProvider) *fakeGit {
	return &fakeGit{
		token: goodToken, provider: provider, branches: []string{"main"},
		files: map[string]map[string][]byte{"main": {}}, secrets: map[string]string{},
	}
}

func (g *fakeGit) factory(cfg gitprovider.Config) (gitprovider.Provider, error) {
	if _, err := gitprovider.ParseURL(cfg.URL); err != nil {
		return nil, err
	}
	if cfg.Provider != g.provider {
		return nil, fmt.Errorf("fake for %s, asked for %s", g.provider, cfg.Provider)
	}
	return &fakeProvider{g: g, cfg: cfg}, nil
}

func blob(content []byte) string {
	h := sha1.Sum(content) //nolint:gosec // fake blob SHA
	return hex.EncodeToString(h[:])
}

// file returns a file on a branch.
func (g *fakeGit) file(branch, path string) ([]byte, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.files[branch][path]
	return c, ok
}

// put writes a file on main directly, as a commit outside the web UI.
func (g *fakeGit) put(path, content string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files["main"][path] = []byte(content)
	g.commits = append(g.commits, fakeCommit{sha: fmt.Sprintf("c%d", len(g.commits)+1), branch: "main", path: path})
}

type fakeProvider struct {
	g   *fakeGit
	cfg gitprovider.Config
}

func (p *fakeProvider) auth() error {
	if p.cfg.Token != p.g.token {
		return &gitprovider.Error{Kind: gitprovider.KindUnauthorized, Status: 401,
			Message: "GitHub rejected the token: it is invalid or expired; enter a new token", Detail: "HTTP 401: Bad credentials"}
	}
	if !slices.Contains(p.g.branches, p.cfg.Branch) {
		return &gitprovider.Error{Kind: gitprovider.KindNotFound, Message: "branch " + p.cfg.Branch + " does not exist"}
	}
	return nil
}

func (p *fakeProvider) Check(context.Context) (gitprovider.Info, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if p.g.checkErr != nil {
		return gitprovider.Info{}, p.g.checkErr
	}
	if err := p.auth(); err != nil {
		return gitprovider.Info{}, err
	}
	return gitprovider.Info{DefaultBranch: "main", Empty: p.g.empty, Private: true}, nil
}

func gitNotFound(path string) error {
	return &gitprovider.Error{Kind: gitprovider.KindNotFound, Message: path + " does not exist"}
}

func (p *fakeProvider) GetFile(_ context.Context, path string) (gitprovider.File, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return gitprovider.File{}, err
	}
	c, ok := p.g.files[p.cfg.Branch][path]
	if !ok {
		return gitprovider.File{}, gitNotFound(path)
	}
	return gitprovider.File{Path: path, SHA: blob(c), Content: c}, nil
}

func (p *fakeProvider) ListDir(_ context.Context, dir string) ([]gitprovider.Entry, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []gitprovider.Entry
	for path := range p.g.files[p.cfg.Branch] {
		rest, ok := strings.CutPrefix(path, dir+"/")
		if !ok {
			continue
		}
		first, more, _ := strings.Cut(rest, "/")
		if seen[first] {
			continue
		}
		seen[first] = true
		typ := "file"
		if more != "" {
			typ = "dir"
		}
		out = append(out, gitprovider.Entry{Name: first, Path: dir + "/" + first, Type: typ})
	}
	if out == nil {
		return nil, gitNotFound(dir)
	}
	return out, nil
}

func (p *fakeProvider) commit(path, message string) gitprovider.Commit {
	sha := fmt.Sprintf("c%d", len(p.g.commits)+1)
	p.g.commits = append(p.g.commits, fakeCommit{sha: sha, branch: p.cfg.Branch, path: path})
	p.g.messages = append(p.g.messages, message)
	p.g.empty = false
	return gitprovider.Commit{SHA: sha, Message: message, URL: "https://git.test/commit/" + sha}
}

func (p *fakeProvider) PutFile(_ context.Context, path string, content []byte, sha, message string) (gitprovider.Commit, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return gitprovider.Commit{}, err
	}
	if p.g.putErr != nil {
		return gitprovider.Commit{}, p.g.putErr
	}
	old, exists := p.g.files[p.cfg.Branch][path]
	if exists != (sha != "") || exists && blob(old) != sha {
		return gitprovider.Commit{}, &gitprovider.Error{Kind: gitprovider.KindConflict, Message: path + " changed in Git in the meantime; reload it and save again"}
	}
	p.g.files[p.cfg.Branch][path] = content
	c := p.commit(path, message)
	c.FileSHA = blob(content)
	return c, nil
}

func (p *fakeProvider) DeleteFile(_ context.Context, path, sha, message string) (gitprovider.Commit, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return gitprovider.Commit{}, err
	}
	old, exists := p.g.files[p.cfg.Branch][path]
	if !exists {
		return gitprovider.Commit{}, gitNotFound(path)
	}
	if blob(old) != sha {
		return gitprovider.Commit{}, &gitprovider.Error{Kind: gitprovider.KindConflict, Message: path + " changed in Git in the meantime"}
	}
	delete(p.g.files[p.cfg.Branch], path)
	return p.commit(path, message), nil
}

func (p *fakeProvider) Commits(_ context.Context, path string, limit int) ([]gitprovider.Commit, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return nil, err
	}
	var out []gitprovider.Commit
	for i := len(p.g.commits) - 1; i >= 0 && len(out) < limit; i-- {
		c := p.g.commits[i]
		if c.branch == p.cfg.Branch && strings.HasPrefix(c.path, path+"/") {
			out = append(out, gitprovider.Commit{SHA: c.sha})
		}
	}
	return out, nil
}

func (p *fakeProvider) workflowExists() bool {
	_, ok := p.g.files[p.cfg.Branch][gitprovider.WorkflowPath(p.g.provider)]
	return ok
}

func (p *fakeProvider) Dispatch(_ context.Context, workflow string, inputs map[string]string) (gitprovider.Dispatched, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return gitprovider.Dispatched{}, err
	}
	if workflow != gitprovider.WorkflowFile || !p.workflowExists() {
		return gitprovider.Dispatched{}, &gitprovider.Error{Kind: gitprovider.KindNotFound,
			Message: "the build workflow " + workflow + " is missing on branch " + p.cfg.Branch + "; link the repository again to restore it"}
	}
	p.g.dispatched = append(p.g.dispatched, inputs)
	return gitprovider.Dispatched{RunID: 99, URL: "https://git.test/runs/99"}, nil
}

func (p *fakeProvider) Runs(_ context.Context, workflow string, limit int) ([]gitprovider.Run, error) {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return nil, err
	}
	if p.g.runsErr != nil {
		return nil, p.g.runsErr
	}
	if workflow != gitprovider.WorkflowFile || !p.workflowExists() {
		return nil, gitNotFound(workflow)
	}
	return p.g.runs[:min(limit, len(p.g.runs))], nil
}

func (p *fakeProvider) SetSecret(_ context.Context, name, value string) error {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	if err := p.auth(); err != nil {
		return err
	}
	if p.g.provider != idev1alpha1.ProviderGitea {
		return &gitprovider.Error{Kind: gitprovider.KindUnsupported, Message: "GitHub repositories need no registry secret"}
	}
	p.g.secrets[name] = value
	return nil
}

// fakeRegistry resolves the images it holds; private ones need the pull credentials.
type fakeRegistry struct {
	mu      sync.Mutex
	digests map[string]string // image -> digest
	private bool
	creds   []*registry.Credentials
}

func (f *fakeRegistry) Digest(_ context.Context, image string, creds *registry.Credentials) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creds = append(f.creds, creds)
	if f.private && (creds == nil || creds.Password != "pull-good-token") {
		return "", &gitprovider.Error{Kind: gitprovider.KindUnauthorized, Message: "the registry refused the pull credentials"}
	}
	d, ok := f.digests[image]
	if !ok {
		return "", &gitprovider.Error{Kind: gitprovider.KindNotFound, Message: image + " is not in the registry; wait until its build has finished"}
	}
	return d, nil
}
