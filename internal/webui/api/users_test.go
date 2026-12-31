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
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	testBase     = "ide.example.test"
	testSystemNS = "ide-system"
	oldPassword  = "correct horse battery"
	newPassword  = "staple battery horse"
)

var oldHash = sync.OnceValue(func() string {
	h, err := auth.HashPassword(oldPassword)
	if err != nil {
		panic(err)
	}
	return h
})

type env struct {
	t     *testing.T
	store *k8s.Store
	codec *auth.Codec
	mux   *http.ServeMux
	// logs holds the JSON log of the workspace API (newWorkspaceEnv only).
	logs *syncBuffer
}

// syncBuffer is a buffer that handlers of a test server may write to concurrently.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func user(name string, role idev1alpha1.UserRole) *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: name,
		Spec: idev1alpha1.WorkspaceUserSpec{Role: role, Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthLocal,
			Local: &idev1alpha1.LocalAuth{PasswordSecretRef: idev1alpha1.SecretReference{Name: naming.PasswordSecretName(name)}}}},
	}
}

func passwordSecret(name string) *corev1.Secret {
	return &corev1.Secret{
		Name: naming.PasswordSecretName(name), Namespace: testSystemNS,
		Data: map[string][]byte{"hash": []byte(oldHash())},
	}
}

// newEnv: admins root and boss; users alice (one workspace), bob (nothing), eve (a retained
// home volume) and dave (OIDC).
func newEnv(t *testing.T) *env {
	t.Helper()
	dave := user("dave", idev1alpha1.RoleUser)
	dave.Spec.Auth = idev1alpha1.UserAuth{Type: idev1alpha1.AuthOIDC,
		OIDC: &idev1alpha1.OIDCAuth{Issuer: "https://idp.test", Subject: "dave"}}
	objs := []client.Object{
		user("root", idev1alpha1.RoleAdmin), user("boss", idev1alpha1.RoleAdmin), user("alice", idev1alpha1.RoleUser),
		user("bob", idev1alpha1.RoleUser), user("eve", idev1alpha1.RoleUser), dave,
		passwordSecret("root"), passwordSecret("alice"), passwordSecret("bob"),
		&corev1.Secret{Name: naming.GitCredentialSecretName("bob"), Namespace: testGitNS},
		&corev1.Secret{Name: naming.BackupCredentialSecretName("bob"), Namespace: testBackupNS},
		&idev1alpha1.Workspace{Name: "backend", Namespace: naming.Namespace("alice")},
		&corev1.PersistentVolumeClaim{
			Name: naming.HomePVCName("old"), Namespace: naming.Namespace("eve"),
			Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByOperator, naming.LabelRetained: "true"}},
	}
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&idev1alpha1.WorkspaceUser{}).
		WithIndex(&idev1alpha1.WorkspaceUser{}, k8s.OIDCIdentityIndex, k8s.IndexOIDCIdentity).Build()
	store := &k8s.Store{Client: c, SystemNamespace: testSystemNS, GitCredentialNamespace: testGitNS, BackupCredentialNamespace: testBackupNS}
	codec, err := auth.NewCodec([]byte(strings.Repeat("k", auth.MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	svc, err := auth.NewService(auth.Config{BaseDomain: testBase}, store, codec, log)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, store: store, codec: codec, mux: http.NewServeMux()}
	NewUsers(store, svc, log).Register(e.mux)
	return e
}

// do sends a request as the user signed in as actor ("" for none), with CSRF token and Origin.
func (e *env) do(actor, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "https://app."+testBase+path, &buf)
	req.Header.Set("Origin", "https://app."+testBase)
	if actor != "" {
		e.signIn(req, actor)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

// signIn adds a session of actor with its CSRF token to a request.
func (e *env) signIn(req *http.Request, actor string) {
	e.t.Helper()
	// A second back, so a revocation in this second ends it.
	iat := time.Now().Add(-time.Second)
	v, err := e.codec.Seal(auth.PurposeSession, auth.Session{User: actor, IssuedAt: iat.Unix(), CSRF: "csrf"},
		iat.Add(time.Hour))
	if err != nil {
		e.t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: v, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	req.Header.Set("X-CSRF-Token", "csrf")
}

func (e *env) user(name string) *idev1alpha1.WorkspaceUser {
	e.t.Helper()
	u, err := e.store.GetUser(e.t.Context(), name)
	if err != nil {
		e.t.Fatalf("user %s: %v", name, err)
	}
	return u
}

func TestUsersAccess_FP4_F_12(t *testing.T) {
	e := newEnv(t)
	for _, tt := range []struct {
		actor string
		want  int
	}{{"", http.StatusUnauthorized}, {"alice", http.StatusForbidden}, {"root", http.StatusOK}} {
		if rec := e.do(tt.actor, http.MethodGet, "/api/users", nil); rec.Code != tt.want {
			t.Errorf("GET /api/users as %q = %d, want %d", tt.actor, rec.Code, tt.want)
		}
	}
	rec := e.do("root", http.MethodGet, "/api/users", nil)
	var users []UserResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 6 || users[0].Username != "alice" || users[len(users)-1].Username != "root" {
		t.Errorf("users = %+v, want all six sorted", users)
	}
	if strings.Contains(rec.Body.String(), "argon2") || strings.Contains(rec.Body.String(), "hash") {
		t.Error("the list shows password data")
	}
}

func TestCreateUser_FP4_F_12(t *testing.T) {
	tests := []struct {
		name     string
		body     any
		wantCode int
	}{
		{name: "local user", body: CreateUserRequest{Username: "carol", DisplayName: "Carol", Email: "carol@example.test",
			Password: newPassword}, wantCode: http.StatusCreated},
		{name: "admin", body: CreateUserRequest{Username: "carol", Role: idev1alpha1.RoleAdmin, Password: newPassword},
			wantCode: http.StatusCreated},
		{name: "image maintainer", body: CreateUserRequest{Username: "carol", Role: idev1alpha1.RoleImageMaintainer,
			Password: newPassword}, wantCode: http.StatusCreated},
		{name: "taken name", body: CreateUserRequest{Username: "alice", Password: newPassword}, wantCode: http.StatusConflict},
		{name: "invalid name", body: CreateUserRequest{Username: "Carol-1", Password: newPassword}, wantCode: http.StatusBadRequest},
		{name: "reserved name", body: CreateUserRequest{Username: "admin", Password: newPassword}, wantCode: http.StatusBadRequest},
		{name: "short password", body: CreateUserRequest{Username: "carol", Password: "short"}, wantCode: http.StatusBadRequest},
		{name: "unknown role", body: CreateUserRequest{Username: "carol", Role: "owner", Password: newPassword},
			wantCode: http.StatusBadRequest},
		{name: "unknown field", body: map[string]string{"username": "carol", "password": newPassword, "authType": "oidc"},
			wantCode: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.do("root", http.MethodPost, "/api/users", tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.wantCode != http.StatusCreated {
				if tt.wantCode != http.StatusConflict {
					if _, err := e.store.GetUser(t.Context(), "carol"); err == nil {
						t.Error("a refused request created the user")
					}
				}
				hash, _ := e.store.PasswordHash(t.Context(), "alice")
				if !auth.VerifyPassword(hash, oldPassword) {
					t.Error("a refused request changed alice's password")
				}
				return
			}
			req := tt.body.(CreateUserRequest)
			u := e.user("carol")
			if u.Spec.Auth.Type != idev1alpha1.AuthLocal || !u.Status.MustChangePassword || string(u.Spec.Role) != string(defaultRole(req.Role)) {
				t.Errorf("created user = %+v %+v", u.Spec, u.Status)
			}
			hash, err := e.store.PasswordHash(t.Context(), "carol")
			if err != nil || !auth.VerifyPassword(hash, newPassword) {
				t.Errorf("password hash: %v", err)
			}
		})
	}
}

func defaultRole(r idev1alpha1.UserRole) idev1alpha1.UserRole {
	if r == "" {
		return idev1alpha1.RoleUser
	}
	return r
}

func TestUpdateUser_FP4_F_12(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		body       UpdateUserRequest
		wantCode   int
		wantRevoke bool
	}{
		{name: "disable", target: "alice", body: UpdateUserRequest{Disabled: new(true)}, wantCode: http.StatusOK, wantRevoke: true},
		{name: "grant admin", target: "alice", body: UpdateUserRequest{Role: new(idev1alpha1.RoleAdmin)}, wantCode: http.StatusOK},
		{name: "grant image maintainer", target: "alice", body: UpdateUserRequest{Role: new(idev1alpha1.RoleImageMaintainer)},
			wantCode: http.StatusOK},
		{name: "revoke admin of another admin", target: "boss", body: UpdateUserRequest{Role: new(idev1alpha1.RoleUser)},
			wantCode: http.StatusOK},
		{name: "profile", target: "dave", body: UpdateUserRequest{DisplayName: new("Dave"), Email: new("dave@example.test")},
			wantCode: http.StatusOK},
		{name: "own role", target: "root", body: UpdateUserRequest{Role: new(idev1alpha1.RoleUser)}, wantCode: http.StatusBadRequest},
		{name: "disable oneself", target: "root", body: UpdateUserRequest{Disabled: new(true)}, wantCode: http.StatusBadRequest},
		{name: "own profile", target: "root", body: UpdateUserRequest{DisplayName: new("Root")}, wantCode: http.StatusOK},
		{name: "long display name", target: "alice", body: UpdateUserRequest{DisplayName: new(strings.Repeat("x", 101))},
			wantCode: http.StatusBadRequest},
		{name: "unknown role", target: "alice", body: UpdateUserRequest{Role: new(idev1alpha1.UserRole("root"))},
			wantCode: http.StatusBadRequest},
		{name: "unknown user", target: "ghost", body: UpdateUserRequest{Disabled: new(true)}, wantCode: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.do("root", http.MethodPatch, "/api/users/"+tt.target, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.wantCode != http.StatusOK {
				return
			}
			u := e.user(tt.target)
			if tt.body.Role != nil && u.Spec.Role != *tt.body.Role || tt.body.Disabled != nil && u.Spec.Disabled != *tt.body.Disabled ||
				tt.body.DisplayName != nil && u.Spec.DisplayName != *tt.body.DisplayName {
				t.Errorf("user = %+v", u.Spec)
			}
			if got := u.Status.SessionsValidAfter != nil; got != tt.wantRevoke {
				t.Errorf("sessions revoked = %v, want %v", got, tt.wantRevoke)
			}
			if tt.wantRevoke && e.do(tt.target, http.MethodGet, "/api/users", nil).Code != http.StatusUnauthorized {
				t.Error("the disabled user's session still works")
			}
		})
	}
}

func TestResetPassword_FP4_F_12(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		password string
		wantCode int
	}{
		{name: "local user", target: "alice", password: newPassword, wantCode: http.StatusOK},
		{name: "OIDC user", target: "dave", password: newPassword, wantCode: http.StatusBadRequest},
		{name: "oneself", target: "root", password: newPassword, wantCode: http.StatusBadRequest},
		{name: "short password", target: "alice", password: "short", wantCode: http.StatusBadRequest},
		{name: "unknown user", target: "ghost", password: newPassword, wantCode: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.do("root", http.MethodPost, "/api/users/"+tt.target+"/password", ResetPasswordRequest{Password: tt.password})
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.wantCode != http.StatusOK {
				return
			}
			u := e.user(tt.target)
			if !u.Status.MustChangePassword || u.Status.SessionsValidAfter == nil {
				t.Errorf("status = %+v, want a forced change and revoked sessions", u.Status)
			}
			hash, _ := e.store.PasswordHash(t.Context(), tt.target)
			if !auth.VerifyPassword(hash, tt.password) || auth.VerifyPassword(hash, oldPassword) {
				t.Error("the password did not change")
			}
		})
	}
}

func TestDeleteUser_FP4_F_12(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		wantCode int
	}{
		{name: "user without data", target: "bob", wantCode: http.StatusNoContent},
		{name: "user with a workspace", target: "alice", wantCode: http.StatusConflict},
		{name: "user with a retained volume", target: "eve", wantCode: http.StatusConflict},
		{name: "oneself", target: "root", wantCode: http.StatusBadRequest},
		{name: "unknown user", target: "ghost", wantCode: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			rec := e.do("root", http.MethodDelete, "/api/users/"+tt.target, nil)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			_, err := e.store.GetUser(t.Context(), tt.target)
			_, secretErr := e.store.PasswordHash(t.Context(), tt.target)
			switch tt.wantCode {
			case http.StatusNoContent:
				if err == nil || secretErr == nil {
					t.Errorf("user or password Secret left: %v, %v", err, secretErr)
				}
				// A new user of the same name must not get the credentials (NF-01).
				secrets := &corev1.SecretList{}
				for _, ns := range []string{testGitNS, testBackupNS} {
					if err := e.store.Client.List(t.Context(), secrets, client.InNamespace(ns)); err != nil || len(secrets.Items) != 0 {
						t.Errorf("%d Secrets left in %s, %v", len(secrets.Items), ns, err)
					}
				}
			case http.StatusConflict:
				var resp httpx.ErrorResponse
				_ = json.Unmarshal(rec.Body.Bytes(), &resp)
				if err != nil || !strings.Contains(resp.Error, "disable the user instead") {
					t.Errorf("user = %v, error = %q", err, resp.Error)
				}
			}
		})
	}
}
