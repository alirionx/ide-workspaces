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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// client implements Provider for GitHub and Gitea, whose contents, commits and Actions APIs have
// the same shape (Gitea follows GitHub's design); github.go and gitea.go hold the differences.
type client struct {
	api      apiClient
	provider idev1alpha1.GitProvider
	repo     Repo
	branch   string
	// repoPath is "repos/<owner>/<name>", escaped.
	repoPath string
	// pageParam is the name of the page size parameter: per_page (GitHub) or limit (Gitea).
	pageParam string
	// empty is set by Check for a repository without commits: commits then go to the default
	// branch without naming it.
	empty bool
}

func newClient(cfg Config, repo Repo, provider idev1alpha1.GitProvider, api apiClient, pageParam string) *client {
	api.http = cfg.HTTP
	return &client{
		api:       api,
		provider:  provider,
		repo:      repo,
		branch:    cfg.Branch,
		repoPath:  "repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name),
		pageParam: pageParam,
	}
}

func (c *client) slug() string { return c.repo.Owner + "/" + c.repo.Name }

// apiContent is a file or directory entry of the contents API.
type apiContent struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	SHA      string `json:"sha"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

// apiCommit is a commit as the commits list returns it.
type apiCommit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Name string  `json:"name"`
			Date apiTime `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}

// apiTime is a timestamp that may be empty or null.
type apiTime time.Time

func (t *apiTime) UnmarshalJSON(b []byte) error {
	var s *string
	if err := json.Unmarshal(b, &s); err != nil || s == nil || *s == "" {
		return err
	}
	v, err := time.Parse(time.RFC3339, *s)
	*t = apiTime(v)
	return err
}

// apiFileResponse is the answer of a file commit.
type apiFileResponse struct {
	Content *struct {
		SHA string `json:"sha"`
	} `json:"content"`
	Commit struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
		Message string `json:"message"`
	} `json:"commit"`
}

// apiRun is a workflow run.
type apiRun struct {
	ID           int64   `json:"id"`
	RunNumber    int64   `json:"run_number"`
	Status       string  `json:"status"`
	Conclusion   string  `json:"conclusion"`
	Event        string  `json:"event"`
	DisplayTitle string  `json:"display_title"`
	HeadSHA      string  `json:"head_sha"`
	HTMLURL      string  `json:"html_url"`
	CreatedAt    apiTime `json:"created_at"`
	UpdatedAt    apiTime `json:"updated_at"`
}

func (c *client) contentsPath(p string) string {
	if p = strings.Trim(p, "/"); p == "" {
		return c.repoPath + "/contents"
	}
	return c.repoPath + "/contents/" + escapePath(p)
}

func (c *client) ref() url.Values { return url.Values{"ref": {c.branch}} }

// getContents reads a path; the answer is an object for a file and an array for a directory.
func (c *client) getContents(ctx context.Context, p string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := c.api.do(ctx, http.MethodGet, c.contentsPath(p), c.ref(), nil, &raw)
	return raw, withMessage(err, KindNotFound, fmt.Sprintf("%s does not exist on branch %s of %s", p, c.branch, c.slug()))
}

func (c *client) GetFile(ctx context.Context, p string) (File, error) {
	raw, err := c.getContents(ctx, p)
	if err != nil {
		return File{}, err
	}
	var f apiContent
	if strings.HasPrefix(strings.TrimSpace(string(raw)), "[") || json.Unmarshal(raw, &f) != nil || f.Type != "file" {
		return File{}, &Error{Kind: KindInvalid, Message: fmt.Sprintf("%s is not a file", p)}
	}
	if f.Encoding != "base64" {
		return File{}, &Error{Kind: KindInvalid, Message: fmt.Sprintf("%s is too large to read through the API", p), Detail: "encoding " + f.Encoding}
	}
	content, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(f.Content))
	if err != nil {
		return File{}, &Error{Kind: KindOther, Message: fmt.Sprintf("the content of %s cannot be decoded", p), Detail: err.Error()}
	}
	return File{Path: f.Path, SHA: f.SHA, Content: content}, nil
}

func (c *client) ListDir(ctx context.Context, p string) ([]Entry, error) {
	raw, err := c.getContents(ctx, p)
	if err != nil {
		return nil, err
	}
	var list []apiContent
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") || json.Unmarshal(raw, &list) != nil {
		return nil, &Error{Kind: KindInvalid, Message: fmt.Sprintf("%s is not a directory", p)}
	}
	out := make([]Entry, 0, len(list))
	for _, e := range list {
		out = append(out, Entry{Name: e.Name, Path: e.Path, Type: e.Type, SHA: e.SHA})
	}
	return out, nil
}

// fileBody is the request body of a file commit.
type fileBody struct {
	Message string `json:"message"`
	Content string `json:"content,omitempty"`
	SHA     string `json:"sha,omitempty"`
	Branch  string `json:"branch,omitempty"`
}

func (c *client) commitBranch() string {
	if c.empty {
		return "" // the first commit of an empty repository creates the default branch
	}
	return c.branch
}

func (c *client) PutFile(ctx context.Context, p string, content []byte, sha, message string) (Commit, error) {
	body := fileBody{Message: message, Content: base64.StdEncoding.EncodeToString(content), SHA: sha, Branch: c.commitBranch()}
	method := http.MethodPut
	if sha == "" && c.provider == idev1alpha1.ProviderGitea {
		method = http.MethodPost // Gitea creates with POST and updates with PUT
	}
	var resp apiFileResponse
	if err := c.api.do(ctx, method, c.contentsPath(p), nil, body, &resp); err != nil {
		return Commit{}, c.fileError(err, p)
	}
	c.empty = false
	out := Commit{SHA: resp.Commit.SHA, Message: resp.Commit.Message, URL: httpLink(resp.Commit.HTMLURL)}
	if resp.Content != nil {
		out.FileSHA = resp.Content.SHA
	}
	return out, nil
}

func (c *client) DeleteFile(ctx context.Context, p, sha, message string) (Commit, error) {
	body := fileBody{Message: message, SHA: sha, Branch: c.commitBranch()}
	var resp apiFileResponse
	if err := c.api.do(ctx, http.MethodDelete, c.contentsPath(p), nil, body, &resp); err != nil {
		return Commit{}, c.fileError(err, p)
	}
	return Commit{SHA: resp.Commit.SHA, Message: resp.Commit.Message, URL: httpLink(resp.Commit.HTMLURL)}, nil
}

func (c *client) fileError(err error, p string) error {
	err = withMessage(err, KindConflict, fmt.Sprintf("%s changed in Git in the meantime; reload it and save again", p))
	return withMessage(err, KindNotFound, fmt.Sprintf("%s or branch %s does not exist in %s", p, c.branch, c.slug()))
}

func (c *client) Commits(ctx context.Context, p string, limit int) ([]Commit, error) {
	if c.empty {
		return nil, nil
	}
	q := url.Values{"sha": {c.branch}, "path": {strings.Trim(p, "/")}, c.pageParam: {strconv.Itoa(limit)}}
	if c.provider == idev1alpha1.ProviderGitea {
		q.Set("stat", "false")
		q.Set("verification", "false")
		q.Set("files", "false")
	}
	var list []apiCommit
	if err := c.api.do(ctx, http.MethodGet, c.repoPath+"/commits", q, nil, &list); err != nil {
		return nil, withMessage(err, KindNotFound, fmt.Sprintf("branch %s does not exist in %s", c.branch, c.slug()))
	}
	if len(list) > limit { // Gitea ignores the limit together with path
		list = list[:limit]
	}
	out := make([]Commit, 0, len(list))
	for _, e := range list {
		out = append(out, Commit{SHA: e.SHA, Message: e.Commit.Message, Author: e.Commit.Author.Name, Date: time.Time(e.Commit.Author.Date), URL: httpLink(e.HTMLURL)})
	}
	return out, nil
}

func (c *client) workflowPath(workflow string) string {
	return c.repoPath + "/actions/workflows/" + url.PathEscape(workflow)
}

func (c *client) Dispatch(ctx context.Context, workflow string, inputs map[string]string) (Dispatched, error) {
	body := struct {
		Ref    string            `json:"ref"`
		Inputs map[string]string `json:"inputs,omitempty"`
	}{Ref: c.branch, Inputs: inputs}
	var q url.Values
	if c.provider == idev1alpha1.ProviderGitea {
		q = url.Values{"return_run_details": {"true"}}
	}
	var resp struct {
		WorkflowRunID int64  `json:"workflow_run_id"`
		HTMLURL       string `json:"html_url"`
	}
	if err := c.api.do(ctx, http.MethodPost, c.workflowPath(workflow)+"/dispatches", q, body, &resp); err != nil {
		return Dispatched{}, withMessage(err, KindNotFound,
			fmt.Sprintf("the build workflow %s is missing on branch %s of %s; link the repository again to restore it", workflow, c.branch, c.slug()))
	}
	return Dispatched{RunID: resp.WorkflowRunID, URL: httpLink(resp.HTMLURL)}, nil
}

func (c *client) Runs(ctx context.Context, workflow string, limit int) ([]Run, error) {
	q := url.Values{"branch": {c.branch}, c.pageParam: {strconv.Itoa(limit)}}
	var resp struct {
		WorkflowRuns []apiRun `json:"workflow_runs"`
	}
	if err := c.api.do(ctx, http.MethodGet, c.workflowPath(workflow)+"/runs", q, nil, &resp); err != nil {
		return nil, withMessage(err, KindNotFound, fmt.Sprintf("the build workflow %s does not exist in %s", workflow, c.slug()))
	}
	out := make([]Run, 0, len(resp.WorkflowRuns))
	for _, r := range resp.WorkflowRuns {
		out = append(out, Run{
			ID: r.ID, Number: r.RunNumber, State: runState(r.Status, r.Conclusion), Event: r.Event,
			Title: r.DisplayTitle, Commit: r.HeadSHA, URL: httpLink(r.HTMLURL), Created: time.Time(r.CreatedAt), Updated: time.Time(r.UpdatedAt),
		})
	}
	return out, nil
}

// apiRepo is the repository as both providers return it.
type apiRepo struct {
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	// Empty is set by Gitea only.
	Empty bool `json:"empty"`
	// HasActions is set by Gitea only.
	HasActions  *bool `json:"has_actions"`
	Permissions *struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

// Check reads the repository and the branch and probes Contents and Actions read access.
func (c *client) Check(ctx context.Context) (Info, error) {
	var r apiRepo
	if err := c.api.do(ctx, http.MethodGet, c.repoPath, nil, nil, &r); err != nil {
		return Info{}, withMessage(err, KindNotFound, c.repoNotFound())
	}
	switch {
	case r.Archived:
		return Info{}, &Error{Kind: KindInvalid, Message: fmt.Sprintf("%s is archived and cannot take commits", c.slug())}
	case r.Permissions != nil && !r.Permissions.Push:
		return Info{}, &Error{Kind: KindForbidden, Message: fmt.Sprintf("the token's account cannot push to %s; it needs write access to the repository", c.slug())}
	case r.HasActions != nil && !*r.HasActions:
		return Info{}, &Error{Kind: KindInvalid, Message: fmt.Sprintf("Actions are disabled in %s; enable them in the repository settings", c.slug())}
	}
	info := Info{DefaultBranch: r.DefaultBranch, Private: r.Private, Empty: r.Empty}

	if !info.Empty {
		err := c.api.do(ctx, http.MethodGet, c.repoPath+"/branches/"+escapePath(c.branch), nil, nil, nil)
		if KindOf(err) == KindNotFound {
			if info.Empty, err = c.hasNoBranches(ctx); err == nil && !info.Empty {
				return Info{}, &Error{Kind: KindNotFound, Message: fmt.Sprintf("branch %s does not exist in %s", c.branch, c.slug())}
			}
		}
		if err != nil {
			return Info{}, err
		}
	}
	if info.Empty && c.branch != info.DefaultBranch {
		return Info{}, &Error{Kind: KindInvalid, Message: fmt.Sprintf(
			"%s is empty: link its default branch %s, or push a first commit to %s", c.slug(), info.DefaultBranch, c.branch)}
	}
	c.empty = info.Empty

	if !info.Empty {
		if err := c.api.do(ctx, http.MethodGet, c.contentsPath(""), c.ref(), nil, nil); err != nil {
			return Info{}, err
		}
	}
	if err := c.api.do(ctx, http.MethodGet, c.repoPath+"/actions/runs", url.Values{c.pageParam: {"1"}}, nil, nil); err != nil {
		return Info{}, withMessage(err, KindNotFound, fmt.Sprintf("Actions are not available in %s", c.slug()))
	}
	return info, nil
}

// hasNoBranches tells an empty repository from a missing branch.
func (c *client) hasNoBranches(ctx context.Context) (bool, error) {
	var list []json.RawMessage
	if err := c.api.do(ctx, http.MethodGet, c.repoPath+"/branches", url.Values{c.pageParam: {"1"}}, nil, &list); err != nil {
		return false, err
	}
	return len(list) == 0, nil
}

func (c *client) repoNotFound() string {
	msg := fmt.Sprintf("%s does not exist on %s, or the token cannot see it", c.slug(), c.repo.Host)
	if c.provider == idev1alpha1.ProviderGitHub {
		msg += "; add the repository to the fine-grained token's repository access"
	}
	return msg
}

func (c *client) SetSecret(ctx context.Context, name, value string) error {
	if c.provider != idev1alpha1.ProviderGitea {
		return &Error{Kind: KindUnsupported, Message: "GitHub repositories need no registry secret: the workflow pushes with GITHUB_TOKEN"}
	}
	body := struct {
		Data string `json:"data"`
	}{Data: value}
	err := c.api.do(ctx, http.MethodPut, c.repoPath+"/actions/secrets/"+url.PathEscape(name), nil, body, nil)
	return withMessage(err, KindNotFound, c.repoNotFound())
}
