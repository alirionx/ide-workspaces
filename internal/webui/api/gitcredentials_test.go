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
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	testGitNS = "ide-git-credentials"
	// gitToken is the token of the tests; it must never show up in a response or the log.
	gitToken = "github_pat_test_never_shown" //nolint:gosec // G101: a test fixture, not a credential
)

var gitNow = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// newGitEnv: users alice, carol, bob (password change pending) and the admin root; gitNamespace ""
// turns Git credentials off.
func newGitEnv(t *testing.T, gitNamespace string) *env {
	t.Helper()
	alice := user("alice", idev1alpha1.RoleUser)
	alice.UID = "alice-uid"
	bob := user("bob", idev1alpha1.RoleUser)
	bob.Status.MustChangePassword = true
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(alice, bob, user("carol", idev1alpha1.RoleUser), user("root", idev1alpha1.RoleAdmin)).
		WithStatusSubresource(&idev1alpha1.WorkspaceUser{}).
		WithIndex(&idev1alpha1.WorkspaceUser{}, k8s.OIDCIdentityIndex, k8s.IndexOIDCIdentity).Build()
	store := &k8s.Store{Client: c, SystemNamespace: testSystemNS, GitCredentialNamespace: gitNamespace}
	codec, err := auth.NewCodec([]byte(strings.Repeat("k", auth.MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	svc, err := auth.NewService(auth.Config{BaseDomain: testBase}, store, codec, log)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, store: store, codec: codec, mux: http.NewServeMux(), logs: logs}
	g := NewGitCredentials(store, svc, log)
	g.now = func() time.Time { return gitNow }
	g.Register(e.mux)
	return e
}

// gitSecret returns the stored entries of a user, nil when the Secret is missing.
func (e *env) gitSecret(username string) (*corev1.Secret, []gitcred.Entry) {
	e.t.Helper()
	secret := &corev1.Secret{}
	err := e.store.Client.Get(e.t.Context(), client.ObjectKey{Namespace: testGitNS, Name: naming.GitCredentialSecretName(username)}, secret)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	entries, err := gitcred.Decode(secret.Data[gitcred.DataKey])
	if err != nil {
		e.t.Fatal(err)
	}
	return secret, entries
}

func put(token string) PutGitCredentialRequest {
	return PutGitCredentialRequest{Username: " alice ", Token: token}
}

// TestGitCredentials_FP13_F_01 adds, replaces and deletes entries of the own user and refuses
// invalid values; the token is stored but never returned or logged (FP13-F-02, FP13-F-04).
func TestGitCredentials_FP13_F_01(t *testing.T) {
	e := newGitEnv(t, testGitNS)
	for _, tt := range []struct {
		name         string
		actor        string
		method, path string
		body         any
		want         int
		hosts        []string // alice's stored hosts afterwards
	}{
		{"not signed in", "", http.MethodGet, "/api/me/git-credentials", nil, http.StatusUnauthorized, nil},
		{"none yet", "alice", http.MethodGet, "/api/me/git-credentials", nil, http.StatusOK, nil},
		{"password change pending", "bob", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken), http.StatusForbidden, nil},
		{"host with uppercase", "alice", http.MethodPut, "/api/me/git-credentials/GitHub.com", put(gitToken), http.StatusUnprocessableEntity, nil},
		{"host with bad port", "alice", http.MethodPut, "/api/me/git-credentials/github.com:99999", put(gitToken), http.StatusUnprocessableEntity, nil},
		{"no token", "alice", http.MethodPut, "/api/me/git-credentials/github.com", put(""), http.StatusUnprocessableEntity, nil},
		{"token with spaces", "alice", http.MethodPut, "/api/me/git-credentials/github.com", put("a b"), http.StatusUnprocessableEntity, nil},
		{"no username", "alice", http.MethodPut, "/api/me/git-credentials/github.com", PutGitCredentialRequest{Token: gitToken}, http.StatusUnprocessableEntity, nil},
		{"unknown field", "alice", http.MethodPut, "/api/me/git-credentials/github.com", map[string]string{"token": gitToken, "owner": "bob"}, http.StatusBadRequest, nil},
		{"add", "alice", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken), http.StatusOK, []string{"github.com"}},
		{"add a host with port", "alice", http.MethodPut, "/api/me/git-credentials/gitea.example.com:3000", put(gitToken), http.StatusOK, []string{"gitea.example.com:3000", "github.com"}},
		{"replace", "alice", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken + "2"), http.StatusOK, []string{"gitea.example.com:3000", "github.com"}},
		{"delete a missing host", "alice", http.MethodDelete, "/api/me/git-credentials/gitlab.com", nil, http.StatusNotFound, []string{"gitea.example.com:3000", "github.com"}},
		{"delete", "alice", http.MethodDelete, "/api/me/git-credentials/gitea.example.com:3000", nil, http.StatusNoContent, []string{"github.com"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.actor, tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if strings.Contains(rec.Body.String(), gitToken) {
				t.Errorf("the response shows the token: %s", rec.Body)
			}
			_, entries := e.gitSecret("alice")
			hosts := make([]string, 0, len(entries))
			for _, en := range entries {
				hosts = append(hosts, en.Host)
			}
			if fmt.Sprint(hosts) != fmt.Sprint(append([]string{}, tt.hosts...)) {
				t.Errorf("stored hosts = %v, want %v", hosts, tt.hosts)
			}
			if rec.Code == http.StatusOK {
				got := decodeBody[GitCredentialsResponse](t, rec)
				if !got.Enabled || len(got.Credentials) != len(tt.hosts) {
					t.Errorf("response = %+v, want %d entries", got, len(tt.hosts))
				}
			}
		})
	}

	secret, entries := e.gitSecret("alice")
	want := gitcred.Entry{Host: "github.com", Username: "alice", Token: gitToken + "2", UpdatedAt: gitNow}
	if len(entries) != 1 || entries[0] != want {
		t.Errorf("stored entries = %+v, want %+v", entries, want)
	}
	if len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].Kind != "WorkspaceUser" ||
		secret.OwnerReferences[0].UID != "alice-uid" || secret.Labels[naming.LabelUser] != "alice" {
		t.Errorf("owner %+v, labels %v", secret.OwnerReferences, secret.Labels)
	}
	if _, others := e.gitSecret("carol"); others != nil {
		t.Errorf("carol has entries: %+v", others)
	}
	logs := e.logs.String()
	if strings.Contains(logs, gitToken) {
		t.Error("the log shows the token")
	}
	for _, msg := range []string{`"msg":"Git credential saved"`, `"msg":"Git credential deleted"`, `"host":"github.com"`, `"replaced":true`} {
		if !strings.Contains(logs, msg) {
			t.Errorf("the audit log lacks %s:\n%s", msg, logs)
		}
	}

	// Deleting the last entry removes the Secret.
	if rec := e.do("alice", http.MethodDelete, "/api/me/git-credentials/github.com", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if secret, _ := e.gitSecret("alice"); secret != nil {
		t.Error("the Secret is left without entries")
	}
}

// TestGitCredentialsLimit_FP13_F_01 refuses a 21st host but still replaces an existing one.
func TestGitCredentialsLimit_FP13_F_01(t *testing.T) {
	e := newGitEnv(t, testGitNS)
	for i := range gitcred.MaxEntries {
		if rec := e.do("alice", http.MethodPut, fmt.Sprintf("/api/me/git-credentials/git%d.example.com", i), put(gitToken)); rec.Code != http.StatusOK {
			t.Fatalf("entry %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/one-more.example.com", put(gitToken)); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("21st entry: %d, want 422", rec.Code)
	}
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/git0.example.com", put(gitToken)); rec.Code != http.StatusOK {
		t.Errorf("replacing at the limit: %d %s", rec.Code, rec.Body)
	}
}

// TestGitCredentialsAccess_FP13_F_03: admins see hosts and usernames of another user, never the
// token, and cannot change them; users see only their own.
func TestGitCredentialsAccess_FP13_F_03(t *testing.T) {
	e := newGitEnv(t, testGitNS)
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken)); rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	for _, tt := range []struct {
		name         string
		actor        string
		method, path string
		want         int
		entries      int
	}{
		{"own list of another user", "carol", http.MethodGet, "/api/me/git-credentials", http.StatusOK, 0},
		{"admin route as a user", "carol", http.MethodGet, "/api/admin/users/alice/git-credentials", http.StatusForbidden, 0},
		{"admin route signed out", "", http.MethodGet, "/api/admin/users/alice/git-credentials", http.StatusUnauthorized, 0},
		{"admin view", "root", http.MethodGet, "/api/admin/users/alice/git-credentials", http.StatusOK, 1},
		{"admin view of an invalid name", "root", http.MethodGet, "/api/admin/users/Alice/git-credentials", http.StatusNotFound, 0},
		{"admin cannot write", "root", http.MethodPut, "/api/admin/users/alice/git-credentials/github.com", http.StatusNotFound, 0},
		{"admin cannot delete", "root", http.MethodDelete, "/api/admin/users/alice/git-credentials/github.com", http.StatusNotFound, 0},
		{"admin's own list", "root", http.MethodGet, "/api/me/git-credentials", http.StatusOK, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.actor, tt.method, tt.path, put(gitToken))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if strings.Contains(rec.Body.String(), gitToken) {
				t.Errorf("the response shows the token: %s", rec.Body)
			}
			if rec.Code == http.StatusOK {
				got := decodeBody[GitCredentialsResponse](t, rec)
				if len(got.Credentials) != tt.entries {
					t.Errorf("entries = %+v, want %d", got.Credentials, tt.entries)
				}
				if tt.entries == 1 && (got.Credentials[0].Host != "github.com" || got.Credentials[0].Username != "alice" ||
					!got.Credentials[0].UpdatedAt.Equal(gitNow)) {
					t.Errorf("entry = %+v", got.Credentials[0])
				}
			}
		})
	}
	if _, entries := e.gitSecret("alice"); len(entries) != 1 || entries[0].Token != gitToken {
		t.Errorf("alice's entries changed: %d", len(entries))
	}
}

// TestGitCredentialsOff_FP13_F_02: without a Git credential namespace the list is empty and
// marked as off, and changes are refused.
func TestGitCredentialsOff_FP13_F_02(t *testing.T) {
	e := newGitEnv(t, "")
	rec := e.do("alice", http.MethodGet, "/api/me/git-credentials", nil)
	if got := decodeBody[GitCredentialsResponse](t, rec); rec.Code != http.StatusOK || got.Enabled || len(got.Credentials) != 0 {
		t.Errorf("list = %d %+v", rec.Code, got)
	}
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken)); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("put = %d, want 503: %s", rec.Code, rec.Body)
	}
}

// TestGitCredentialsConflict_FP13_F_02: a change based on an outdated version fails instead of
// overwriting another change.
func TestGitCredentialsConflict_FP13_F_02(t *testing.T) {
	e := newGitEnv(t, testGitNS)
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/github.com", put(gitToken)); rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	alice := e.user("alice")
	entries, version, err := e.store.GitCredentials(t.Context(), "alice")
	if err != nil || version == "" {
		t.Fatalf("read: %v %q", err, version)
	}
	if rec := e.do("alice", http.MethodPut, "/api/me/git-credentials/gitlab.com", put(gitToken)); rec.Code != http.StatusOK {
		t.Fatalf("second change: %d %s", rec.Code, rec.Body)
	}
	if err := e.store.SaveGitCredentials(t.Context(), alice, entries, version); !apierrors.IsConflict(err) {
		t.Errorf("save with an outdated version = %v, want a conflict", err)
	}
	if err := e.store.SaveGitCredentials(t.Context(), alice, nil, ""); err != nil {
		t.Errorf("deleting nothing = %v", err)
	}
}
