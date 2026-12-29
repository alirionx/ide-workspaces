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

package auth

import (
	"errors"
	"net/url"
	"strings"

	"github.com/alirionx/ide-workspaces/internal/naming"
)

// ErrBadRedirect is returned for every redirect target that is not allowed (FP4-F-16, ADR-0007).
var ErrBadRedirect = errors.New("redirect target not allowed")

// schemeHTTPS is the only scheme of app and workspace URLs.
const schemeHTTPS = "https"

// maxRedirectLength bounds redirect targets; longer ones are refused.
const maxRedirectLength = 2048

// WorkspaceTarget is a validated rd of /auth/workspace.
type WorkspaceTarget struct {
	// Username and Workspace identify the workspace of the target host.
	Username  string
	Workspace string
	// Host is the workspace host or one of its port hosts (FP10-F-07), lowercased, without a
	// port after a colon.
	Host string
	// Path is the path and query on that host, always starting with a single "/".
	Path string
}

// ParseWorkspaceTarget validates rd of /auth/workspace: an https URL without user info and port
// whose host is a workspace host or a port host under baseDomain (FP4-F-16, FP10-F-07). Whether the workspace exists is the
// caller's check.
func ParseWorkspaceTarget(rd, baseDomain string) (WorkspaceTarget, error) {
	if rd == "" || len(rd) > maxRedirectLength || hasControlOrBackslash(rd) {
		return WorkspaceTarget{}, ErrBadRedirect
	}
	u, err := url.Parse(rd)
	if err != nil || u.Scheme != schemeHTTPS || u.User != nil || u.Port() != "" || u.Opaque != "" {
		return WorkspaceTarget{}, ErrBadRedirect
	}
	username, workspace, host, ok := naming.ParseAccessHost(u.Host, baseDomain)
	if !ok {
		return WorkspaceTarget{}, ErrBadRedirect
	}
	path, err := ParseCallbackPath(u.RequestURI())
	if err != nil {
		return WorkspaceTarget{}, err
	}
	return WorkspaceTarget{Username: username, Workspace: workspace, Host: host, Path: path}, nil
}

// ParseCallbackPath validates rd of the callback and other same-host targets: an absolute path
// starting with exactly one "/" (no scheme, no host, no "//" or "/\" that browsers treat as a
// host), optionally with a query (FP4-F-16).
func ParseCallbackPath(rd string) (string, error) {
	if rd == "" {
		return "/", nil
	}
	if len(rd) > maxRedirectLength || hasControlOrBackslash(rd) || !strings.HasPrefix(rd, "/") ||
		strings.HasPrefix(rd, "//") {
		return "", ErrBadRedirect
	}
	u, err := url.Parse(rd)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "", ErrBadRedirect
	}
	return rd, nil
}

// hasControlOrBackslash reports characters browsers strip or reinterpret in URLs: control
// characters (tab and newline are dropped, so "/\t/evil" becomes "//evil") and backslashes
// (treated like "/").
func hasControlOrBackslash(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' })
}
