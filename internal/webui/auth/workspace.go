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
	"html/template"
	"net/http"
	"net/url"
	"strings"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// AuthzPath is the path prefix of the extAuth check; Envoy appends the original path (ADR-0010).
const AuthzPath = "/authz"

// workspaceCookie is the content of the cookie of one workspace host (ADR-0002).
type workspaceCookie struct {
	User     string `json:"u"`
	Host     string `json:"h"`
	IssuedAt int64  `json:"iat"`
}

// callbackToken carries the right to one workspace host to its callback, for at most 60 seconds.
type callbackToken struct {
	User string `json:"u"`
	Host string `json:"h"`
	// IssuedAt lets "sign out everywhere" and password changes reach tokens issued just before
	// (FP4-F-11, FP6-F-05).
	IssuedAt int64 `json:"i"`
}

// mayEnter reports whether user may enter the workspace of owner: the owner or an admin, enabled
// (FP4-F-09). Whether the workspace exists is checked separately.
func mayEnter(user *idev1alpha1.WorkspaceUser, owner string) bool {
	return !user.Spec.Disabled && (user.Name == owner || user.Spec.Role == idev1alpha1.RoleAdmin)
}

// handleWorkspaceAuth runs on the app host: it checks the signed-in user's right to the workspace
// of rd and sends the browser to the workspace's callback with a host-bound token (ADR-0002).
func (s *Service) handleWorkspaceAuth(w http.ResponseWriter, r *http.Request) {
	target, err := ParseWorkspaceTarget(r.URL.Query().Get("rd"), s.cfg.BaseDomain)
	if err != nil {
		s.page(w, http.StatusBadRequest, "Invalid link", "This link does not point to a workspace.")
		return
	}
	p, err := s.session(r)
	if err != nil || p.User.Status.MustChangePassword {
		if err != nil && !errors.Is(err, errNoSession) {
			s.log.Error("Reading the session's user", "error", err)
		}
		next := workspaceAuthURL + "?" + url.Values{"rd": {r.URL.Query().Get("rd")}}.Encode()
		http.Redirect(w, r, "/login?"+url.Values{"next": {next}}.Encode(), http.StatusFound)
		return
	}
	// The right comes first, so other users' workspace names cannot be probed (FP6-F-05).
	if !mayEnter(p.User, target.Username) {
		s.page(w, http.StatusForbidden, "No access", "You may not open the workspace "+target.Host+".")
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), target.Username, target.Workspace)
	if err != nil {
		if errors.Is(err, k8s.ErrNotFound) {
			s.page(w, http.StatusNotFound, "Workspace not found", "The workspace "+target.Host+" does not exist.")
			return
		}
		s.log.Error("Reading a workspace", "host", target.Host, "error", err)
		s.page(w, http.StatusInternalServerError, "Error", "The workspace could not be checked; try again.")
		return
	}
	if opensPage(r) && !canEnter(ws) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, startPage(target.Username, target.Workspace, r.URL.Query().Get("rd")), http.StatusFound)
		return
	}
	token, err := s.codec.Seal(PurposeCallback,
		callbackToken{User: p.User.Name, Host: target.Host, IssuedAt: s.issuedAt(p.User)}, s.now().Add(CallbackTTL))
	if err != nil {
		s.log.Error("Sealing a callback token", "error", err)
		s.page(w, http.StatusInternalServerError, "Error", "Something went wrong; try again.")
		return
	}
	callback := url.URL{Scheme: schemeHTTPS, Host: target.Host, Path: callbackPath,
		RawQuery: url.Values{"token": {token}, "rd": {target.Path}}.Encode()}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, callback.String(), http.StatusFound)
}

// AuthzHandler is the extAuth endpoint for the workspaces listener (FP4-F-09, ADR-0010). It
// answers from the informer cache only (NF-14): 200 lets a request through, 302 sends the browser
// to the app or finishes the callback, 403 denies. It never logs tokens or cookies (FP4-F-19).
func (s *Service) AuthzHandler() http.Handler {
	return http.HandlerFunc(s.handleAuthz)
}

func (s *Service) handleAuthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path, ok := strings.CutPrefix(r.URL.Path, AuthzPath)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if path == "" {
		path = "/"
	}
	// The workspace host or one of its port hosts (FP10-F-06): the same check, with a cookie each.
	owner, wsName, host, ok := naming.ParseAccessHost(r.Host, s.cfg.BaseDomain)
	if !ok {
		http.Error(w, "not a workspace host", http.StatusForbidden)
		return
	}

	if path == callbackPath {
		s.handleCallback(w, r, host, owner, wsName)
		return
	}

	var cookie workspaceCookie
	c, err := r.Cookie(CookieWorkspace)
	if err != nil || s.codec.Open(PurposeWorkspace, c.Value, s.now(), &cookie) != nil || cookie.Host != host {
		// No valid cookie for this host (a cookie copied from another host counts as none):
		// send browsers through the app.
		s.redirectToApp(w, r, host, path)
		return
	}
	user, err := s.store.GetUser(r.Context(), cookie.User)
	if err != nil || !s.sessionValid(r.Context(), user, cookie.IssuedAt) {
		s.redirectToApp(w, r, host, path)
		return
	}
	if !mayEnter(user, owner) {
		http.Error(w, "no access to this workspace", http.StatusForbidden)
		return
	}
	ws, err := s.store.GetWorkspace(r.Context(), owner, wsName)
	if err != nil {
		http.Error(w, "no such workspace", http.StatusNotFound)
		return
	}
	if opensPage(r) && !canEnter(ws) {
		target := url.URL{Scheme: schemeHTTPS, Host: host, Path: path, RawQuery: r.URL.RawQuery}
		app := url.URL{Scheme: schemeHTTPS, Host: naming.AppHost(s.cfg.BaseDomain)}
		//nolint:gosec // G710: always the app's own host; rd is an escaped parameter for this workspace's host
		http.Redirect(w, r, app.String()+startPage(owner, wsName, target.String()), http.StatusFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// opensPage reports whether a browser tab navigates to an address, as opposed to a page that loads
// scripts, frames or data, and to other clients (FP7-F-10).
func opensPage(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Dest") == "document" &&
		!strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// canEnter reports whether a workspace can be entered now; the Gateway has no one to forward to
// otherwise.
func canEnter(ws *idev1alpha1.Workspace) bool {
	return ws.Spec.Running && ws.Status.Phase == idev1alpha1.PhaseRunning
}

// startPage is the path of the app's page that starts a workspace and then opens rd (FP7-F-11).
// The page starts nothing by itself, and it accepts rd only for the workspace's own hosts.
func startPage(owner, workspace, rd string) string {
	u := url.URL{Path: "/start/" + owner + "/" + workspace, RawQuery: url.Values{"rd": {rd}}.Encode()}
	return u.String()
}

// handleCallback exchanges a callback token for the workspace cookie and redirects to rd.
func (s *Service) handleCallback(w http.ResponseWriter, r *http.Request, host, owner, wsName string) {
	q := r.URL.Query()
	rd, err := ParseCallbackPath(q.Get("rd"))
	if err != nil {
		http.Error(w, "invalid redirect target", http.StatusBadRequest)
		return
	}
	var token callbackToken
	switch err := s.codec.Open(PurposeCallback, q.Get("token"), s.now(), &token); {
	case errors.Is(err, ErrExpired):
		// A slow browser or a reload of an old callback: start over.
		s.redirectToApp(w, r, host, rd)
		return
	case err != nil || token.Host != host:
		http.Error(w, "invalid access token", http.StatusForbidden)
		return
	}
	user, err := s.store.GetUser(r.Context(), token.User)
	if err != nil || !s.sessionValid(r.Context(), user, token.IssuedAt) || !mayEnter(user, owner) {
		http.Error(w, "no access to this workspace", http.StatusForbidden)
		return
	}
	if _, err := s.store.GetWorkspace(r.Context(), owner, wsName); err != nil {
		http.Error(w, "no such workspace", http.StatusNotFound)
		return
	}
	value, err := s.codec.Seal(PurposeWorkspace, workspaceCookie{User: user.Name, Host: host, IssuedAt: s.issuedAt(user)},
		s.now().Add(WorkspaceTTL))
	if err != nil {
		s.log.Error("Sealing a workspace cookie", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	setCookie(w, CookieWorkspace, value, WorkspaceTTL)
	if user.Name != owner {
		// FP4-F-18: once per cookie, here where it is issued.
		s.log.Info("Workspace access by a non-owner", "audit", true, "user", user.Name,
			"role", string(user.Spec.Role), "workspace", wsName, "owner", owner, "host", host)
	}
	http.Redirect(w, r, rd, http.StatusFound) //nolint:gosec // G710: rd passed ParseCallbackPath (same host only)
}

// redirectToApp sends a browser to the app, which issues a callback token; other requests, such
// as a WebSocket without a cookie, are refused.
func (s *Service) redirectToApp(w http.ResponseWriter, r *http.Request, host, path string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "sign in through the app first", http.StatusUnauthorized)
		return
	}
	target := url.URL{Scheme: schemeHTTPS, Host: host, Path: path, RawQuery: r.URL.RawQuery}
	if path == callbackPath {
		target.Path, target.RawQuery = "/", ""
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "sign in through the app first", http.StatusUnauthorized)
		return
	}
	app := url.URL{Scheme: schemeHTTPS, Host: naming.AppHost(s.cfg.BaseDomain), Path: workspaceAuthURL,
		RawQuery: url.Values{"rd": {target.String()}}.Encode()}
	http.Redirect(w, r, app.String(), http.StatusFound)
}

var pageTemplate = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} – ide-workspaces</title></head>
<body style="font-family: system-ui, sans-serif; max-width: 40rem; margin: 4rem auto; padding: 0 1rem">
<h1>{{.Title}}</h1><p>{{.Message}}</p><p><a href="/">Back to the app</a></p></body></html>`))

// page renders a minimal HTML error page for the redirect endpoints, which browsers open directly.
func (s *Service) page(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = pageTemplate.Execute(w, struct{ Title, Message string }{title, message})
}
