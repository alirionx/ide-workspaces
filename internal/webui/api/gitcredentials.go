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
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// GitCredentials lets users manage their own Git credentials and admins see which hosts a user
// has credentials for (FP13-F-01 to FP13-F-04, ADR-0021). Tokens are written, never returned or
// logged, and the web UI never contacts the hosts.
type GitCredentials struct {
	store *k8s.Store
	auth  *auth.Service
	log   *slog.Logger
	now   func() time.Time
}

// NewGitCredentials returns the Git credential API.
func NewGitCredentials(store *k8s.Store, authn *auth.Service, log *slog.Logger) *GitCredentials {
	return &GitCredentials{store: store, auth: authn, log: log, now: time.Now}
}

// Register adds the routes: the own credentials for every signed-in user, a read-only view for
// admins. The user always comes from the session, on the admin route from the path after the
// admin check (hard rule 5).
func (g *GitCredentials) Register(mux *http.ServeMux) {
	self := func(h http.HandlerFunc) http.Handler { return g.auth.RequireSession(h) }
	admin := func(h http.HandlerFunc) http.Handler { return g.auth.RequireSession(auth.RequireAdmin(h)) }
	mux.Handle("GET /api/me/git-credentials", self(g.listOwn))
	mux.Handle("PUT /api/me/git-credentials/{host}", self(g.put))
	mux.Handle("DELETE /api/me/git-credentials/{host}", self(g.delete))
	mux.Handle("GET /api/admin/users/{owner}/git-credentials", admin(g.listOf))
}

// GitCredentialResponse is an entry as the API shows it: never the token (hard rule 10).
type GitCredentialResponse struct {
	Host      string    `json:"host"`
	Username  string    `json:"username"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// GitCredentialsResponse lists a user's entries, sorted by host. Enabled is false while the web
// UI has no Git credential namespace.
type GitCredentialsResponse struct {
	Enabled     bool                    `json:"enabled"`
	Credentials []GitCredentialResponse `json:"credentials"`
}

// PutGitCredentialRequest is the body of PUT /api/me/git-credentials/{host}.
type PutGitCredentialRequest struct {
	Username string `json:"username"`
	Token    string `json:"token"`
}

func (g *GitCredentials) response(entries []gitcred.Entry) GitCredentialsResponse {
	out := GitCredentialsResponse{
		Enabled: g.store.GitCredentialNamespace != "", Credentials: make([]GitCredentialResponse, 0, len(entries)),
	}
	sorted := slices.Clone(entries)
	gitcred.Sort(sorted)
	for _, e := range sorted {
		out.Credentials = append(out.Credentials, GitCredentialResponse{Host: e.Host, Username: e.Username, UpdatedAt: e.UpdatedAt.UTC()})
	}
	return out
}

func (g *GitCredentials) listOwn(w http.ResponseWriter, r *http.Request) {
	g.list(w, r, username(r))
}

// listOf shows an admin the hosts and usernames of a user's credentials (FP13-F-03).
func (g *GitCredentials) listOf(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner")
	if naming.ValidateUsername(name) != nil {
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no user named "+name)
		return
	}
	g.list(w, r, name)
}

func (g *GitCredentials) list(w http.ResponseWriter, r *http.Request, name string) {
	entries, _, err := g.store.GitCredentials(r.Context(), name)
	if err != nil {
		httpx.WriteKubeError(w, g.log, "reading the Git credentials", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, g.response(entries))
}

// put adds or replaces the entry of a host (FP13-F-01, FP13-F-02, FP13-F-04).
func (g *GitCredentials) put(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.User.Status.MustChangePassword {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodePasswordChangeRequired, "change your password first")
		return
	}
	var req PutGitCredentialRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	entry := gitcred.Entry{
		Host: r.PathValue("host"), Username: strings.TrimSpace(req.Username), Token: req.Token,
		UpdatedAt: g.now().UTC().Truncate(time.Second),
	}
	if err := entry.Validate(); err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, strings.ReplaceAll(err.Error(), "\n", "; "))
		return
	}
	entries, version, err := g.store.GitCredentials(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, g.log, "reading your Git credentials", err)
		return
	}
	i := slices.IndexFunc(entries, func(e gitcred.Entry) bool { return e.Host == entry.Host })
	replaced := i >= 0
	switch {
	case replaced:
		entries[i] = entry
	case len(entries) >= gitcred.MaxEntries:
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, gitcred.ErrTooMany.Error())
		return
	default:
		entries = append(entries, entry)
	}
	if !g.save(w, r, entries, version) {
		return
	}
	g.log.Info("Git credential saved", logKeyAudit, true, logKeyUser, p.User.Name, "host", entry.Host, "replaced", replaced)
	httpx.WriteJSON(w, http.StatusOK, g.response(entries))
}

// delete removes the entry of a host (FP13-F-01, FP13-F-04).
func (g *GitCredentials) delete(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	host := r.PathValue("host")
	entries, version, err := g.store.GitCredentials(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, g.log, "reading your Git credentials", err)
		return
	}
	i := slices.IndexFunc(entries, func(e gitcred.Entry) bool { return e.Host == host })
	if i < 0 {
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "you have no Git credentials for "+host)
		return
	}
	if !g.save(w, r, slices.Delete(entries, i, i+1), version) {
		return
	}
	g.log.Info("Git credential deleted", logKeyAudit, true, logKeyUser, p.User.Name, "host", host)
	w.WriteHeader(http.StatusNoContent)
}

// save writes the entries of the signed-in user; it writes the error response itself.
func (g *GitCredentials) save(w http.ResponseWriter, r *http.Request, entries []gitcred.Entry, version string) bool {
	p, _ := auth.PrincipalFrom(r.Context())
	err := g.store.SaveGitCredentials(r.Context(), p.User, entries, version)
	switch {
	case errors.Is(err, k8s.ErrGitCredentialsOff):
		httpx.WriteError(w, http.StatusServiceUnavailable, httpx.CodeInternal, err.Error())
		return false
	case err != nil:
		httpx.WriteKubeError(w, g.log, "saving your Git credentials", err)
		return false
	}
	return true
}
