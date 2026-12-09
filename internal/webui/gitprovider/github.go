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
	"fmt"
	"net/http"
	"strings"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// GitHubAPIVersion is the REST API version the web UI is written against (verified 2026-12-09:
// supported, and workflow dispatch answers 200 with the run's details).
const GitHubAPIVersion = "2026-03-10"

const gitHubAPI = "https://api.github.com"

func newGitHub(cfg Config, repo Repo) *client {
	base := cfg.APIBase
	if base == "" {
		base = gitHubAPI
	}
	token := cfg.Token
	return newClient(cfg, repo, idev1alpha1.ProviderGitHub, apiClient{
		base: strings.TrimSuffix(base, "/"),
		host: "GitHub",
		header: func(h http.Header) {
			h.Set("Authorization", "Bearer "+token)
			h.Set("Accept", "application/vnd.github+json")
			h.Set("X-GitHub-Api-Version", GitHubAPIVersion)
		},
		classify: classifyGitHub,
	}, "per_page")
}

// classifyGitHub recognises rate limits, missing permissions of fine-grained tokens (header
// X-Accepted-GitHub-Permissions) and blob SHA conflicts.
func classifyGitHub(status int, h http.Header, msg string) *Error {
	lower := strings.ToLower(msg)
	switch {
	case (status == http.StatusForbidden || status == http.StatusTooManyRequests) &&
		(h.Get("X-Ratelimit-Remaining") == "0" || strings.Contains(lower, "rate limit")):
		e := &Error{Kind: KindRateLimited, RetryAfter: retryAfter(h)}
		e.Message = "GitHub limits the number of requests; try again later"
		if e.RetryAfter > 0 {
			e.Message = fmt.Sprintf("GitHub limits the number of requests; try again in %s", e.RetryAfter)
		}
		return e
	case status == http.StatusForbidden && h.Get("X-Accepted-GitHub-Permissions") != "":
		perm := gitHubPermission(h.Get("X-Accepted-GitHub-Permissions"))
		return &Error{Kind: KindForbidden, Permission: perm, Message: fmt.Sprintf(
			"the token lacks the repository permission %s; grant it in the fine-grained token's settings on GitHub", perm)}
	case status == http.StatusUnprocessableEntity && strings.Contains(lower, "sha"):
		return &Error{Kind: KindConflict, Message: "the file changed in the meantime; reload and try again"}
	}
	return nil
}

// gitHubPermission turns the first alternative of X-Accepted-GitHub-Permissions, e.g.
// "contents=write" or "pull_requests=read,contents=read; issues=read", into the names of GitHub's
// token settings, e.g. "Contents (read and write)".
func gitHubPermission(header string) string {
	first, _, _ := strings.Cut(header, ";")
	var names []string
	for p := range strings.SplitSeq(first, ",") {
		name, level, _ := strings.Cut(strings.TrimSpace(p), "=")
		if name == "" {
			continue
		}
		words := strings.Split(name, "_")
		for i, w := range words {
			if w != "" {
				words[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		access := "read"
		if level == "write" {
			access = "read and write"
		}
		names = append(names, fmt.Sprintf("%s (%s)", strings.Join(words, " "), access))
	}
	return strings.Join(names, ", ")
}
