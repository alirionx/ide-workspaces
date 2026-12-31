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

// Package api implements the REST API of the web UI behind the session check.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// maxDisplayName matches the CRD's limit of spec.displayName.
const maxDisplayName = 100

// Users is the user administration for admins (FP4-F-12).
type Users struct {
	store *k8s.Store
	auth  *auth.Service
	log   *slog.Logger
}

// NewUsers returns the user administration.
func NewUsers(store *k8s.Store, authn *auth.Service, log *slog.Logger) *Users {
	return &Users{store: store, auth: authn, log: log}
}

// Register adds the routes; every one needs a session of an admin.
func (u *Users) Register(mux *http.ServeMux) {
	admin := func(h http.HandlerFunc) http.Handler { return u.auth.RequireSession(auth.RequireAdmin(h)) }
	mux.Handle("GET /api/users", admin(u.list))
	mux.Handle("POST /api/users", admin(u.create))
	mux.Handle("GET /api/users/{username}", admin(u.get))
	mux.Handle("PATCH /api/users/{username}", admin(u.update))
	mux.Handle("POST /api/users/{username}/password", admin(u.resetPassword))
	mux.Handle("DELETE /api/users/{username}", admin(u.delete))
	// The own settings, for every signed-in user (FP12-F-08).
	mux.Handle("PATCH /api/me", u.auth.RequireSession(http.HandlerFunc(u.updateMe)))
}

// UserResponse is a user as the API shows it; it never contains password data (hard rule 10).
type UserResponse struct {
	Username           string `json:"username"`
	DisplayName        string `json:"displayName,omitempty"`
	Email              string `json:"email,omitempty"`
	Role               string `json:"role"`
	AuthType           string `json:"authType"`
	Disabled           bool   `json:"disabled"`
	MustChangePassword bool   `json:"mustChangePassword"`
	Namespace          string `json:"namespace,omitempty"`
	NamespaceReady     bool   `json:"namespaceReady"`
	// DotfilesRepo is prefilled when an admin creates a workspace for the user (FP12-F-08).
	DotfilesRepo string     `json:"dotfilesRepo,omitempty"`
	LastLogin    *time.Time `json:"lastLogin,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	// Limits are the user's own limits, null while the default applies; EffectiveLimits are those
	// that apply and Used is what the user has in use (FP9-F-15).
	Limits          *LimitsValues `json:"limits"`
	EffectiveLimits LimitsValues  `json:"effectiveLimits"`
	Used            UsedValues    `json:"used"`
}

func userResponse(user *idev1alpha1.WorkspaceUser, def idev1alpha1.UserLimits, used limits.Usage) UserResponse {
	r := UserResponse{
		Username: user.Name, DisplayName: user.Spec.DisplayName, Email: user.Spec.Email,
		Role: string(user.Spec.Role), AuthType: string(user.Spec.Auth.Type), Disabled: user.Spec.Disabled,
		MustChangePassword: user.Status.MustChangePassword, Namespace: user.Status.Namespace,
		DotfilesRepo: user.Spec.DotfilesRepo, CreatedAt: user.CreationTimestamp.UTC(),
		EffectiveLimits: limitsValues(limits.For(user, def)), Used: usedValues(used),
	}
	if user.Spec.Limits != nil {
		r.Limits = new(limitsValues(*user.Spec.Limits))
	}
	if r.Role == "" {
		r.Role = string(idev1alpha1.RoleUser)
	}
	for _, c := range user.Status.Conditions {
		if c.Type == idev1alpha1.ConditionNamespaceReady {
			r.NamespaceReady = c.Status == metav1.ConditionTrue
		}
	}
	if user.Status.LastLogin != nil {
		t := user.Status.LastLogin.UTC()
		r.LastLogin = &t
	}
	return r
}

func (u *Users) list(w http.ResponseWriter, r *http.Request) {
	users, err := u.store.ListUsers(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, u.log, "listing the users", err)
		return
	}
	settings, _, err := u.store.Settings(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, u.log, "reading the settings", err)
		return
	}
	usage, err := u.usage(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, u.log, "adding up what the users use", err)
		return
	}
	out := make([]UserResponse, 0, len(users))
	for i := range users {
		out = append(out, userResponse(&users[i], settings.UserLimits, usage(users[i].Name)))
	}
	slices.SortFunc(out, func(a, b UserResponse) int { return strings.Compare(a.Username, b.Username) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

// usage returns a function with the use of each user, from one read of all workspaces and volumes.
func (u *Users) usage(ctx context.Context) (func(username string) limits.Usage, error) {
	workspaces, err := u.store.ListAllWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	volumes, err := u.store.AllHomeVolumes(ctx)
	if err != nil {
		return nil, err
	}
	workspacesOf := map[string][]idev1alpha1.Workspace{}
	for _, ws := range workspaces {
		workspacesOf[ws.Namespace] = append(workspacesOf[ws.Namespace], ws)
	}
	volumesOf := map[string][]corev1.PersistentVolumeClaim{}
	for _, v := range volumes {
		volumesOf[v.Namespace] = append(volumesOf[v.Namespace], v)
	}
	return func(username string) limits.Usage {
		ns := naming.Namespace(username)
		return limits.Use(workspacesOf[ns], volumesOf[ns])
	}, nil
}

// respond answers with one user, including limits and use.
func (u *Users) respond(w http.ResponseWriter, r *http.Request, status int, user *idev1alpha1.WorkspaceUser) {
	settings, _, err := u.store.Settings(r.Context())
	var used limits.Usage
	if err == nil {
		used, err = u.store.Usage(r.Context(), user.Name)
	}
	if err != nil {
		httpx.WriteKubeError(w, u.log, "reading the limits of "+user.Name, err)
		return
	}
	httpx.WriteJSON(w, status, userResponse(user, settings.UserLimits, used))
}

// target reads the user named in the path; it writes the error response itself.
func (u *Users) target(w http.ResponseWriter, r *http.Request) (*idev1alpha1.WorkspaceUser, bool) {
	name := r.PathValue("username")
	user, err := u.store.GetUser(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "the user "+name+" does not exist")
		return nil, false
	case err != nil:
		httpx.WriteKubeError(w, u.log, "reading the user "+name, err)
		return nil, false
	}
	return user, true
}

func (u *Users) get(w http.ResponseWriter, r *http.Request) {
	if user, ok := u.target(w, r); ok {
		u.respond(w, r, http.StatusOK, user)
	}
}

// CreateUserRequest is the body of POST /api/users: a local user with an initial password, which
// the user must change at the first sign-in.
type CreateUserRequest struct {
	Username    string               `json:"username"`
	DisplayName string               `json:"displayName"`
	Email       string               `json:"email"`
	Role        idev1alpha1.UserRole `json:"role"`
	Password    string               `json:"password"`
}

func (u *Users) create(w http.ResponseWriter, r *http.Request) {
	var req CreateUserRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	if req.Role == "" {
		req.Role = idev1alpha1.RoleUser
	}
	if msg := validateProfile(req.DisplayName, req.Role); msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, msg)
		return
	}
	if err := naming.ValidateNewUsername(req.Username); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, strings.TrimPrefix(err.Error(), naming.ErrInvalidName.Error()+": "))
		return
	}
	if err := auth.CheckPasswordPolicy(req.Password); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, httpx.CodeInternal, "hashing the password failed; try again")
		return
	}

	// The user first: creating it fails for a taken name before any password is written.
	user := &idev1alpha1.WorkspaceUser{
		Name: req.Username,
		Spec: idev1alpha1.WorkspaceUserSpec{
			DisplayName: req.DisplayName, Email: req.Email, Role: req.Role,
			Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthLocal, Local: &idev1alpha1.LocalAuth{
				PasswordSecretRef: idev1alpha1.SecretReference{Name: naming.PasswordSecretName(req.Username)},
			}},
		},
	}
	what := "creating the user " + req.Username
	if err := u.store.CreateUser(r.Context(), user); err != nil {
		httpx.WriteKubeError(w, u.log, what, err)
		return
	}
	if err := u.store.SetPasswordHash(r.Context(), user.Name, hash); err != nil {
		httpx.WriteKubeError(w, u.log, "storing the password of "+user.Name+" (the user exists; reset the password)", err)
		return
	}
	if err := u.store.PatchUserStatus(r.Context(), user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.MustChangePassword = true
	}); err != nil {
		httpx.WriteKubeError(w, u.log, "requiring a password change of "+user.Name, err)
		return
	}
	u.audit(r, "User created", user.Name, "role", string(user.Spec.Role))
	u.respond(w, r, http.StatusCreated, user)
}

// UpdateUserRequest is the body of PATCH /api/users/{username}; fields left out stay unchanged.
type UpdateUserRequest struct {
	DisplayName *string               `json:"displayName"`
	Email       *string               `json:"email"`
	Role        *idev1alpha1.UserRole `json:"role"`
	Disabled    *bool                 `json:"disabled"`
	// Limits replaces the user's own limits as a whole; null returns to the default (FP9-F-15).
	Limits optional `json:"limits,omitempty"`
}

func (u *Users) update(w http.ResponseWriter, r *http.Request) {
	var req UpdateUserRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	user, ok := u.target(w, r)
	if !ok {
		return
	}
	self := u.isSelf(r, user)
	switch {
	case self && req.Role != nil && *req.Role != user.Spec.Role:
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "you cannot change your own role; ask another admin")
		return
	case self && req.Disabled != nil && *req.Disabled:
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "you cannot disable yourself")
		return
	}
	role, displayName := user.Spec.Role, user.Spec.DisplayName
	if req.Role != nil {
		role = *req.Role
	}
	if req.DisplayName != nil {
		displayName = *req.DisplayName
	}
	if msg := validateProfile(displayName, role); msg != "" {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, msg)
		return
	}

	ownLimits := user.Spec.Limits
	if req.Limits != nil {
		l, err := req.Limits.limits()
		if err != nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, err.Error())
			return
		}
		ownLimits = l
	}

	wasDisabled, oldLimits := user.Spec.Disabled, user.Spec.Limits
	if err := u.store.PatchUser(r.Context(), user, func(x *idev1alpha1.WorkspaceUser) {
		x.Spec.Role, x.Spec.DisplayName, x.Spec.Limits = role, displayName, ownLimits
		if req.Email != nil {
			x.Spec.Email = *req.Email
		}
		if req.Disabled != nil {
			x.Spec.Disabled = *req.Disabled
		}
	}); err != nil {
		httpx.WriteKubeError(w, u.log, "changing the user "+user.Name, err)
		return
	}
	if user.Spec.Disabled && !wasDisabled {
		// FP4-F-11: disabling ends every session and workspace cookie; the operator stops the
		// user's workspaces (FP4-F-17).
		if err := u.auth.RevokeSessions(r.Context(), user, nil); err != nil {
			httpx.WriteKubeError(w, u.log, "ending the sessions of "+user.Name, err)
			return
		}
	}
	args := []any{"role", string(user.Spec.Role), "disabled", user.Spec.Disabled}
	if req.Limits != nil {
		args = append(args, "oldLimits", jsonText(oldLimits), "limits", jsonText(user.Spec.Limits))
	}
	u.audit(r, "User changed", user.Name, args...)
	u.respond(w, r, http.StatusOK, user)
}

// UpdateMeRequest is the body of PATCH /api/me: the user's own settings; fields left out stay
// unchanged.
type UpdateMeRequest struct {
	// DotfilesRepo is applied once to each new workspace; "" removes it (FP12-F-08).
	DotfilesRepo *string `json:"dotfilesRepo"`
}

// updateMe changes the signed-in user's own settings (FP12-F-08). The user always comes from the
// session (hard rule 5).
func (u *Users) updateMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.User.Status.MustChangePassword {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodePasswordChangeRequired, "change your password first")
		return
	}
	var req UpdateMeRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	user := p.User.DeepCopy()
	repo := user.Spec.DotfilesRepo
	if req.DotfilesRepo != nil {
		repo = strings.TrimSpace(*req.DotfilesRepo)
		if err := checkDotfilesRepo(repo); err != nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, err.Error())
			return
		}
	}
	if repo != user.Spec.DotfilesRepo {
		if err := u.store.PatchUser(r.Context(), user, func(x *idev1alpha1.WorkspaceUser) {
			x.Spec.DotfilesRepo = repo
		}); err != nil {
			httpx.WriteKubeError(w, u.log, "changing your settings", err)
			return
		}
		u.log.Info("Settings changed", logKeyAudit, true, logKeyUser, user.Name, "dotfilesRepo", repo != "")
	}
	httpx.WriteJSON(w, http.StatusOK, auth.Me(user, p.Session))
}

// ResetPasswordRequest is the body of POST /api/users/{username}/password.
type ResetPasswordRequest struct {
	Password string `json:"password"`
}

// resetPassword sets a new password of a local user, which must be changed at the next sign-in,
// and ends the user's sessions (FP4-F-12).
func (u *Users) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req ResetPasswordRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	user, ok := u.target(w, r)
	if !ok {
		return
	}
	if user.Spec.Auth.Type != idev1alpha1.AuthLocal {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid,
			"the user "+user.Name+" signs in through the identity provider and has no password here")
		return
	}
	if u.isSelf(r, user) {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "change your own password under your account instead")
		return
	}
	if err := auth.CheckPasswordPolicy(req.Password); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, httpx.CodeInternal, "hashing the password failed; try again")
		return
	}
	if err := u.store.SetPasswordHash(r.Context(), user.Name, hash); err != nil {
		httpx.WriteKubeError(w, u.log, "storing the password of "+user.Name, err)
		return
	}
	if err := u.auth.RevokeSessions(r.Context(), user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.MustChangePassword = true
	}); err != nil {
		httpx.WriteKubeError(w, u.log, "ending the sessions of "+user.Name, err)
		return
	}
	u.audit(r, "Password reset", user.Name)
	u.respond(w, r, http.StatusOK, user)
}

// delete removes a user without workspaces and home volumes (FP4-F-12); the operator removes the
// namespace (FP2-F-02).
func (u *Users) delete(w http.ResponseWriter, r *http.Request) {
	user, ok := u.target(w, r)
	if !ok {
		return
	}
	if u.isSelf(r, user) {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "you cannot delete yourself")
		return
	}
	workspaces, volumes, err := u.store.CountWorkspacesAndVolumes(r.Context(), user.Name)
	if err != nil {
		httpx.WriteKubeError(w, u.log, "checking the workspaces of "+user.Name, err)
		return
	}
	if workspaces > 0 || volumes > 0 {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, fmt.Sprintf(
			"the user %s still has %d workspace(s) and %d home volume(s); delete them first, or disable the user instead",
			user.Name, workspaces, volumes))
		return
	}
	if err := u.store.DeleteUser(r.Context(), user); err != nil {
		httpx.WriteKubeError(w, u.log, "deleting the user "+user.Name, err)
		return
	}
	if err := u.store.DeletePasswordSecret(r.Context(), user.Name); err != nil {
		u.log.Warn("Deleting the password Secret of a deleted user", "user", user.Name, "error", err)
	}
	if err := u.store.DeleteCredentials(r.Context(), user.Name); err != nil {
		u.log.Warn("Deleting the Git and backup credentials of a deleted user", "user", user.Name, "error", err)
	}
	u.audit(r, "User deleted", user.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (u *Users) isSelf(r *http.Request, user *idev1alpha1.WorkspaceUser) bool {
	p, _ := auth.PrincipalFrom(r.Context())
	return p.User != nil && p.User.Name == user.Name
}

// audit logs an admin action with the acting admin.
func (u *Users) audit(r *http.Request, msg, target string, kv ...any) {
	p, _ := auth.PrincipalFrom(r.Context())
	args := append([]any{logKeyAudit, true, "admin", p.User.Name, logKeyUser, target}, kv...)
	u.log.Info(msg, args...)
}

// validateProfile checks the fields the CRD would refuse with a less readable message.
func validateProfile(displayName string, role idev1alpha1.UserRole) string {
	if len(displayName) > maxDisplayName {
		return fmt.Sprintf("the display name may have at most %d characters", maxDisplayName)
	}
	switch role {
	case idev1alpha1.RoleUser, idev1alpha1.RoleImageMaintainer, idev1alpha1.RoleAdmin:
	default:
		return `the role must be "user", "image-maintainer" or "admin"`
	}
	return ""
}
