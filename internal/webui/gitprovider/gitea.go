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
	"regexp"
	"strings"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func newGitea(cfg Config, repo Repo) *client {
	base := cfg.APIBase
	if base == "" {
		base = "https://" + repo.Host + "/api/v1"
	}
	token := cfg.Token
	return newClient(cfg, repo, idev1alpha1.ProviderGitea, apiClient{
		base: strings.TrimSuffix(base, "/"),
		host: repo.Host,
		header: func(h http.Header) {
			h.Set("Authorization", "token "+token)
			h.Set("Accept", "application/json")
		},
		classify: classifyGitea,
	}, "limit")
}

// giteaScope finds the required scope in Gitea's answer to a token without it, e.g. "token does
// not have at least one of required scope(s), required=[write:repository], token scope=…".
var giteaScope = regexp.MustCompile(`required(?:=| scope\(s\): ?)\[([^\]]+)\]`)

// classifyGitea recognises missing token scopes and blob SHA conflicts.
func classifyGitea(status int, _ http.Header, msg string) *Error {
	lower := strings.ToLower(msg)
	switch {
	case status == http.StatusForbidden && strings.Contains(lower, "scope"):
		e := &Error{Kind: KindForbidden, Message: "the token lacks a required scope; create a token with write:repository"}
		if m := giteaScope.FindStringSubmatch(msg); m != nil {
			e.Permission = m[1]
			e.Message = fmt.Sprintf("the token lacks the scope %s; create a token with write:repository", m[1])
		}
		return e
	case (status == http.StatusUnprocessableEntity || status == http.StatusConflict) &&
		(strings.Contains(lower, "sha") || strings.Contains(lower, "already exists")):
		return &Error{Kind: KindConflict, Message: "the file changed in the meantime; reload and try again"}
	case status == http.StatusLocked:
		return &Error{Kind: KindInvalid, Message: "the repository is locked, e.g. archived or being migrated"}
	}
	return nil
}
