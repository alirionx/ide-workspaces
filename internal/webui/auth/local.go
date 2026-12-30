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
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Register adds the authentication routes of the app host to mux.
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/config", s.handleConfig)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.Handle("POST /api/auth/logout-everywhere", s.RequireSession(http.HandlerFunc(s.handleLogoutEverywhere)))
	mux.Handle("POST /api/auth/password", s.RequireSession(http.HandlerFunc(s.handleChangePassword)))
	mux.Handle("GET /api/me", s.RequireSession(http.HandlerFunc(s.handleMe)))
	mux.HandleFunc("GET "+workspaceAuthURL, s.handleWorkspaceAuth)
	// Always there, as admins turn OIDC on and off in the UI (FP17-F-07).
	mux.HandleFunc("GET /auth/oidc/login", s.handleOIDCLogin)
	mux.HandleFunc("GET /auth/oidc/callback", s.handleOIDCCallback)
	mux.HandleFunc("GET /api/onboarding", s.handleOnboardingInfo)
	mux.HandleFunc("POST /api/onboarding", s.handleOnboarding)
}

// ConfigResponse is the body of GET /api/auth/config: which sign-in methods the app offers.
type ConfigResponse struct {
	OIDC     bool   `json:"oidc"`
	OIDCName string `json:"oidcName,omitempty"`
}

func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	resp := ConfigResponse{}
	if client := s.currentOIDC(r.Context()); client != nil {
		resp.OIDC, resp.OIDCName = true, client.cfg.DisplayName
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// MeResponse is the body of GET /api/me and of a successful sign-in (FP4-F-13).
type MeResponse struct {
	Username           string `json:"username"`
	DisplayName        string `json:"displayName,omitempty"`
	Email              string `json:"email,omitempty"`
	Role               string `json:"role"`
	AuthType           string `json:"authType"`
	MustChangePassword bool   `json:"mustChangePassword"`
	// DotfilesRepo is the user's dotfiles repository, prefilled in the create wizard (FP12-F-08).
	DotfilesRepo string `json:"dotfilesRepo,omitempty"`
	// CSRFToken goes into the X-CSRF-Token header of every write (NF-03).
	CSRFToken string `json:"csrfToken"`
}

// Me returns the body of GET /api/me for a user and session.
func Me(user *idev1alpha1.WorkspaceUser, sess Session) MeResponse {
	return MeResponse{
		Username: user.Name, DisplayName: user.Spec.DisplayName, Email: user.Spec.Email,
		Role: string(user.Spec.Role), AuthType: string(user.Spec.Auth.Type),
		MustChangePassword: user.Status.MustChangePassword, DotfilesRepo: user.Spec.DotfilesRepo,
		CSRFToken: sess.CSRF,
	}
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	httpx.WriteJSON(w, http.StatusOK, Me(p.User, p.Session))
}

// LoginRequest is the body of POST /api/auth/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

const msgBadCredentials = "invalid username or password"

func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeCSRF, "the request comes from an unknown origin")
		return
	}
	var req LoginRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	now := s.now()
	addr := clientAddress(r)
	// Failures count per username and client address, so nobody can lock a known user such as
	// admin out from elsewhere; guessing from many addresses stays bounded by ipLimiter and the
	// password policy (ADR-0011, FP6-F-05).
	username := strings.ToLower(strings.TrimSpace(req.Username))
	userKey := username + "|" + addr
	if !s.ipLimiter.Add(addr, now) {
		s.tooMany(w, s.ipLimiter.RetryAfter(addr, now))
		return
	}
	if !s.userLimiter.Allowed(userKey, now) {
		s.tooMany(w, s.userLimiter.RetryAfter(userKey, now))
		return
	}

	user, ok := s.checkPassword(r, username, req.Password)
	if !ok {
		s.userLimiter.Add(userKey, now)
		s.log.Info("Sign-in failed", "username", logUsername(username), "client", addr)
		httpx.WriteError(w, http.StatusUnauthorized, httpx.CodeUnauthenticated, msgBadCredentials)
		return
	}
	s.userLimiter.Reset(userKey)
	if user.Spec.Disabled {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "this user is disabled; ask an admin")
		return
	}
	sess, err := s.startSession(w, user)
	if err != nil {
		s.internalError(w, "starting a session", err)
		return
	}
	s.recordLogin(r, user)
	s.log.Info("Signed in", "user", user.Name, "method", "local")
	httpx.WriteJSON(w, http.StatusOK, Me(user, sess))
}

// checkPassword returns the local user if the password matches. It hashes a dummy password for
// unknown users, so response times do not reveal which usernames exist.
func (s *Service) checkPassword(r *http.Request, username, password string) (*idev1alpha1.WorkspaceUser, bool) {
	user, err := s.store.GetUser(r.Context(), username)
	if err != nil || user.Spec.Auth.Type != idev1alpha1.AuthLocal {
		VerifyPassword(s.dummyHash, password)
		return nil, false
	}
	hash, err := s.store.PasswordHash(r.Context(), username)
	if err != nil {
		if !errors.Is(err, k8s.ErrNotFound) {
			s.log.Error("Reading a password hash", "user", username, "error", err)
		}
		VerifyPassword(s.dummyHash, password)
		return nil, false
	}
	return user, VerifyPassword(hash, password)
}

// recordLogin writes status.lastLogin; a failure is only logged.
func (s *Service) recordLogin(r *http.Request, user *idev1alpha1.WorkspaceUser) {
	if err := s.store.PatchUserStatus(r.Context(), user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.LastLogin = k8s.Now(s.now())
	}); err != nil {
		s.log.Warn("Recording the sign-in time", "user", user.Name, "error", err)
	}
}

func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeCSRF, "the request comes from an unknown origin")
		return
	}
	clearCookie(w, CookieSession)
	w.WriteHeader(http.StatusNoContent)
}

// handleLogoutEverywhere ends every app session and workspace cookie of the user (FP4-F-11).
func (s *Service) handleLogoutEverywhere(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if err := s.revokeSessions(r.Context(), p.User, nil); err != nil {
		s.internalError(w, "revoking sessions", err)
		return
	}
	clearCookie(w, CookieSession)
	s.log.Info("Signed out everywhere", "user", p.User.Name)
	w.WriteHeader(http.StatusNoContent)
}

// ChangePasswordRequest is the body of POST /api/auth/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// handleChangePassword changes the own password (FP4-F-01): it ends all other sessions and
// workspace cookies and starts a new session.
func (s *Service) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req ChangePasswordRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	if p.User.Spec.Auth.Type != idev1alpha1.AuthLocal {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "users of the identity provider change their password there")
		return
	}
	now := s.now()
	if !s.userLimiter.Allowed(p.User.Name, now) {
		s.tooMany(w, s.userLimiter.RetryAfter(p.User.Name, now))
		return
	}
	if _, ok := s.checkPassword(r, p.User.Name, req.CurrentPassword); !ok {
		s.userLimiter.Add(p.User.Name, now)
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "the current password is wrong")
		return
	}
	if err := CheckPasswordPolicy(req.NewPassword); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	if req.NewPassword == req.CurrentPassword {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, "the new password must differ from the current one")
		return
	}
	hash, err := HashPassword(req.NewPassword)
	if err != nil {
		s.internalError(w, "hashing a password", err)
		return
	}
	if err := s.store.SetPasswordHash(r.Context(), p.User.Name, hash); err != nil {
		s.internalError(w, "storing a password", err)
		return
	}
	if err := s.revokeSessions(r.Context(), p.User, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.MustChangePassword = false
	}); err != nil {
		s.internalError(w, "revoking sessions", err)
		return
	}
	sess, err := s.startSession(w, p.User)
	if err != nil {
		s.internalError(w, "starting a session", err)
		return
	}
	s.log.Info("Password changed", "user", p.User.Name)
	httpx.WriteJSON(w, http.StatusOK, Me(p.User, sess))
}

func (s *Service) tooMany(w http.ResponseWriter, retryAfter time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())+1))
	httpx.WriteError(w, http.StatusTooManyRequests, httpx.CodeRateLimited,
		fmt.Sprintf("too many sign-in attempts; try again in %s", retryAfter.Round(time.Second)+time.Second))
}

func (s *Service) internalError(w http.ResponseWriter, what string, err error) {
	s.log.Error("Failed "+what, "error", err)
	httpx.WriteError(w, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong while "+what+"; try again")
}

// logUsername returns the attempted username of a failed sign-in for the log, or a placeholder if
// it is no valid username: users who type their password into the username field must not find it
// in the log (NF-01, FP6-F-05).
func logUsername(username string) string {
	if naming.ValidateUsername(username) != nil {
		return "(not a valid username)"
	}
	return username
}
