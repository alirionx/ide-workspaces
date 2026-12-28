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
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
)

const (
	testBackupNS = "ide-backup-credentials"
	// The secrets of the tests; they must never show up in a response or the log.
	s3Key          = "AKTESTNEVERSHOWN"
	s3Secret       = "s3-secret-never-shown"
	backupPassword = "backup-password-never-shown"

	targetPath = "/api/me/backup-target"
)

var backupNow = time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)

// newBackupEnv is newWorkspaceEnv with the backup API; namespace "" turns backups off.
func newBackupEnv(t *testing.T, namespace string) *env {
	t.Helper()
	e, _ := newWorkspaceEnv(t)
	e.store.BackupCredentialNamespace = namespace
	log := slog.New(slog.NewJSONHandler(e.logs, nil))
	svc, err := auth.NewService(auth.Config{BaseDomain: testBase}, e.store, e.codec, log)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBackups(e.store, svc, log)
	b.now = func() time.Time { return backupNow }
	b.Register(e.mux)
	return e
}

func newTarget() PutBackupTargetRequest {
	return PutBackupTargetRequest{Endpoint: "https://s3.example.com/", Bucket: "backups", AccessKey: s3Key, SecretKey: s3Secret}
}

// target returns alice's stored target, nil without one.
func (e *env) target() *backup.Target {
	e.t.Helper()
	target, _, err := e.store.BackupTarget(e.t.Context(), "alice")
	if err != nil {
		e.t.Fatal(err)
	}
	return target
}

// setTarget stores a target of alice and the operator's verdict on it.
func (e *env) setTarget(phase idev1alpha1.BackupTargetPhase, message string) {
	e.t.Helper()
	if rec := e.do("alice", http.MethodPut, targetPath, newTarget()); rec.Code != http.StatusOK {
		e.t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	e.verdict(phase, message)
}

func (e *env) verdict(phase idev1alpha1.BackupTargetPhase, message string) {
	e.t.Helper()
	target, alice := e.target(), e.user("alice")
	st := &idev1alpha1.BackupTargetStatus{TargetID: target.ID, Revision: target.Revision, Phase: phase, Message: message,
		CheckedAt: new(metav1.NewTime(backupNow))}
	if phase == idev1alpha1.BackupTargetReady {
		st.LastPruneTime = new(metav1.NewTime(backupNow))
	}
	alice.Status.Backup = st
	if err := e.store.Client.Status().Update(e.t.Context(), alice); err != nil {
		e.t.Fatal(err)
	}
}

// addBackup creates a backup of alice.
func (e *env) addBackup(name, workspace string, phase idev1alpha1.BackupPhase, size int64) {
	e.t.Helper()
	b := &idev1alpha1.WorkspaceBackup{
		Name:   name,
		Spec:   idev1alpha1.WorkspaceBackupSpec{Workspace: workspace, Trigger: idev1alpha1.BackupScheduled},
		Status: idev1alpha1.WorkspaceBackupStatus{Phase: phase, Size: size},
	}
	if err := e.store.CreateBackup(e.t.Context(), "alice", b); err != nil {
		e.t.Fatal(err)
	}
}

// secretFree fails when a response or the log shows a key or password.
func (e *env) secretFree(rec *httptest.ResponseRecorder, secrets ...string) {
	e.t.Helper()
	for _, s := range append(secrets, s3Key, s3Secret, backupPassword) {
		if rec != nil && strings.Contains(rec.Body.String(), s) {
			e.t.Errorf("the response shows a secret: %s", rec.Body)
		}
		if strings.Contains(e.logs.String(), s) {
			e.t.Error("the log shows a secret")
		}
	}
}

// TestBackupTargetInvalid_FP14_F_01 refuses invalid targets and stores nothing.
func TestBackupTargetInvalid_FP14_F_01(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	pending := e.user("bob")
	pending.Status.MustChangePassword = true
	if err := e.store.Client.Status().Update(t.Context(), pending); err != nil {
		t.Fatal(err)
	}
	with := func(change func(*PutBackupTargetRequest)) PutBackupTargetRequest {
		r := newTarget()
		change(&r)
		return r
	}
	for _, tt := range []struct {
		name, actor string
		body        any
		want        int
	}{
		{"not signed in", "", newTarget(), http.StatusUnauthorized},
		{"password change pending", "bob", newTarget(), http.StatusForbidden},
		{"http endpoint", "alice", with(func(r *PutBackupTargetRequest) { r.Endpoint = "http://s3.example.com" }), http.StatusUnprocessableEntity},
		{"endpoint with a path", "alice", with(func(r *PutBackupTargetRequest) { r.Endpoint += "bucket" }), http.StatusUnprocessableEntity},
		{"no bucket", "alice", with(func(r *PutBackupTargetRequest) { r.Bucket = "" }), http.StatusUnprocessableEntity},
		{"prefix leaving the bucket", "alice", with(func(r *PutBackupTargetRequest) { r.Prefix = "a/../b" }), http.StatusUnprocessableEntity},
		{"no secret key", "alice", with(func(r *PutBackupTargetRequest) { r.SecretKey = "" }), http.StatusUnprocessableEntity},
		{"password with a line break", "alice", with(func(r *PutBackupTargetRequest) { r.Password = "a\nb" }), http.StatusUnprocessableEntity},
		{"unknown field", "alice", map[string]string{"owner": "bob"}, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do(tt.actor, http.MethodPut, targetPath, tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			e.secretFree(rec)
			if e.target() != nil {
				t.Error("a target was stored")
			}
		})
	}
}

// TestBackupTarget_FP14_F_02 sets, checks, changes and removes a target: the generated password
// appears once, keys never, and the location of a used repository is fixed.
func TestBackupTarget_FP14_F_02(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	rec := e.do("alice", http.MethodPut, targetPath, newTarget())
	got := decodeBody[BackupTargetState](t, rec)
	first := e.target()
	if rec.Code != http.StatusOK || got.Password == "" || got.Password != first.Password || !first.Create {
		t.Fatalf("new target: %d, password returned %t, create %t", rec.Code, got.Password != "", first.Create)
	}
	if got.Target.Endpoint != "https://s3.example.com" || got.Target.Prefix != "alice" || got.Target.Phase != "Checking" {
		t.Errorf("new target = %+v", got.Target)
	}
	e.secretFree(rec)
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: testBackupNS, Name: naming.BackupCredentialSecretName("alice")}
	if err := e.store.Client.Get(t.Context(), key, secret); err != nil {
		t.Fatal(err)
	}
	if len(secret.OwnerReferences) != 1 || secret.OwnerReferences[0].Name != "alice" || secret.Labels[naming.LabelUser] != "alice" {
		t.Errorf("owner %+v, labels %v", secret.OwnerReferences, secret.Labels)
	}

	get := func() *BackupTargetResponse {
		t.Helper()
		rec := e.do("alice", http.MethodGet, targetPath, nil)
		e.secretFree(rec, first.Password)
		return decodeBody[BackupTargetState](t, rec).Target
	}
	e.verdict(idev1alpha1.BackupTargetFailed, "access denied")
	if st := get(); st.Phase != "Failed" || st.Message != "access denied" || st.CheckedAt == nil {
		t.Errorf("after a failed check: %+v", st)
	}

	// Before the repository was opened once, a wrong location can be corrected; the password the
	// user has noted stays.
	moved := newTarget()
	moved.Bucket = "other"
	rec = e.do("alice", http.MethodPut, targetPath, moved)
	second := e.target()
	if got := decodeBody[BackupTargetState](t, rec); rec.Code != http.StatusOK || got.Password != "" || got.Target.Phase != "Checking" {
		t.Errorf("corrected target: %d %+v", rec.Code, got.Target)
	}
	if second.Bucket != "other" || second.Password != first.Password || !second.Create || second.ID != first.ID || second.Revision == first.Revision {
		t.Error("the corrected target lost its password or identity")
	}
	e.secretFree(nil, first.Password)
}

// TestBackupTargetCA_FP14_F_01 sets, shows and removes the CA certificate of a target, also of a used
// one, and never takes a private key.
func TestBackupTargetCA_FP14_F_01(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	e := newBackupEnv(t, testBackupNS)
	e.setTarget(idev1alpha1.BackupTargetReady, "")

	req := PutBackupTargetRequest{Endpoint: "https://s3.example.com", Bucket: "backups", Prefix: "alice"}
	req.CACertificate = "comment\n" + ca
	rec := e.do("alice", http.MethodPut, targetPath, req)
	if got := decodeBody[BackupTargetState](t, rec); rec.Code != http.StatusOK || got.Target.CACertificate != ca || got.Target.Phase != "Checking" {
		t.Errorf("set the CA: %d %s", rec.Code, rec.Body)
	}
	if e.target().CACertificate != ca {
		t.Error("the CA certificate was not stored")
	}
	e.secretFree(rec)

	const marker = "bm90IGEga2V5"
	req.CACertificate = "-----BEGIN PRIVATE KEY-----\n" + marker + "\n-----END PRIVATE KEY-----\n"
	rec = e.do("alice", http.MethodPut, targetPath, req)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "CA certificate") {
		t.Errorf("private key: %d %s", rec.Code, rec.Body)
	}
	e.secretFree(rec, marker)

	req.CACertificate = ""
	if rec = e.do("alice", http.MethodPut, targetPath, req); rec.Code != http.StatusOK || e.target().CACertificate != "" {
		t.Errorf("remove the CA: %d %s", rec.Code, rec.Body)
	}
}

// TestBackupTargetUsed_FP14_F_01 changes the keys and region of a used target, whose location and
// password are fixed, and removes it.
func TestBackupTargetUsed_FP14_F_01(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	e.setTarget(idev1alpha1.BackupTargetReady, "")
	first := e.target()

	// Keys left out stay.
	keep := PutBackupTargetRequest{Endpoint: "https://s3.example.com", Region: "eu", Bucket: "backups", Prefix: "alice"}
	if rec := e.do("alice", http.MethodPut, targetPath, keep); rec.Code != http.StatusOK {
		t.Errorf("change the region: %d %s", rec.Code, rec.Body)
	}
	if third := e.target(); third.Region != "eu" || third.SecretKey != s3Secret {
		t.Error("the keys were not kept")
	}
	e.verdict(idev1alpha1.BackupTargetReady, "")
	other, password := keep, keep
	other.Prefix, password.Password = "bob", backupPassword
	for name, req := range map[string]PutBackupTargetRequest{"prefix": other, "password": password} {
		rec := e.do("alice", http.MethodPut, targetPath, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("changed %s of a used target: %d, want 409", name, rec.Code)
		}
		e.secretFree(rec)
	}

	if rec := e.do("alice", http.MethodDelete, targetPath, nil); rec.Code != http.StatusNoContent || e.target() != nil {
		t.Errorf("remove: %d", rec.Code)
	}
	if rec := e.do("alice", http.MethodDelete, targetPath, nil); rec.Code != http.StatusNotFound {
		t.Errorf("remove twice: %d, want 404", rec.Code)
	}
	e.secretFree(nil, first.Password)
	for _, msg := range []string{`"msg":"Backup target saved"`, `"msg":"Backup target removed"`} {
		if !strings.Contains(e.logs.String(), msg) {
			t.Errorf("the audit log lacks %s", msg)
		}
	}
}

// TestBackupTargetConnect_FP14_F_04: a target with a password is connected, never created, and
// the password is not returned; a wrong one can be corrected.
func TestBackupTargetConnect_FP14_F_04(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	req := newTarget()
	req.Password = "a-wrong-password"
	rec := e.do("alice", http.MethodPut, targetPath, req)
	if got := decodeBody[BackupTargetState](t, rec); rec.Code != http.StatusOK || got.Password != "" {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	if e.target().Create {
		t.Error("a connected target may create a repository")
	}
	e.verdict(idev1alpha1.BackupTargetFailed, "wrong password")
	fix := PutBackupTargetRequest{Endpoint: "https://s3.example.com", Bucket: "backups", Password: backupPassword}
	rec = e.do("alice", http.MethodPut, targetPath, fix)
	if target := e.target(); rec.Code != http.StatusOK || target.Password != backupPassword || target.Create || target.SecretKey != s3Secret {
		t.Errorf("corrected password: %d %s", rec.Code, rec.Body)
	}
	e.secretFree(rec)
}

// TestBackupTargetSecret_FP14_F_01: a damaged Secret is replaced, an outdated version is refused.
func TestBackupTargetSecret_FP14_F_01(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	e.setTarget(idev1alpha1.BackupTargetReady, "")
	target, version, err := e.store.BackupTarget(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if rec := e.do("alice", http.MethodPut, targetPath, newTarget()); rec.Code != http.StatusOK {
		t.Fatalf("second change: %d %s", rec.Code, rec.Body)
	}
	if err := e.store.SaveBackupTarget(t.Context(), e.user("alice"), target, version); !apierrors.IsConflict(err) {
		t.Errorf("save with an outdated version = %v, want a conflict", err)
	}

	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: testBackupNS, Name: naming.BackupCredentialSecretName("alice")}
	if err := e.store.Client.Get(t.Context(), key, secret); err != nil {
		t.Fatal(err)
	}
	secret.Data[backup.DataKey] = []byte("{")
	if err := e.store.Client.Update(t.Context(), secret); err != nil {
		t.Fatal(err)
	}
	rec := e.do("alice", http.MethodPut, targetPath, newTarget())
	if got := decodeBody[BackupTargetState](t, rec); rec.Code != http.StatusOK || got.Password == "" || e.target() == nil {
		t.Errorf("replace a damaged target: %d", rec.Code)
	}
}

// TestBackupsOff_FP14_F_01: without the namespace the target is marked as off and refused.
func TestBackupsOff_FP14_F_01(t *testing.T) {
	e := newBackupEnv(t, "")
	rec := e.do("alice", http.MethodGet, targetPath, nil)
	if got := decodeBody[BackupTargetState](t, rec); rec.Code != http.StatusOK || got.Enabled || got.Target != nil {
		t.Errorf("get = %d %+v", rec.Code, got)
	}
	for method, body := range map[string]any{http.MethodPut: newTarget(), http.MethodDelete: nil} {
		if rec := e.do("alice", method, targetPath, body); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s = %d, want 503", method, rec.Code)
		}
	}
}

// TestCreateBackup_FP14_F_05 starts a backup of an own workspace, one at a time per workspace.
func TestCreateBackup_FP14_F_05(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	post := func(actor, workspace string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := e.do(actor, http.MethodPost, "/api/backups", CreateBackupRequest{Workspace: workspace})
		if rec.Code != want {
			t.Errorf("%s backs up %s: %d, want %d: %s", actor, workspace, rec.Code, want, rec.Body)
		}
		return rec
	}
	post("", "backend", http.StatusUnauthorized)
	post("alice", "backend", http.StatusConflict) // no target
	e.setTarget(idev1alpha1.BackupTargetFailed, "access denied")
	if rec := post("alice", "backend", http.StatusConflict); !strings.Contains(rec.Body.String(), "access denied") {
		t.Errorf("the reason is missing: %s", rec.Body)
	}
	e.verdict(idev1alpha1.BackupTargetReady, "")
	post("alice", "missing", http.StatusNotFound)
	if err := e.store.DeleteWorkspace(t.Context(), e.workspace("alice", "leaving")); err != nil {
		t.Fatal(err)
	}
	post("alice", "leaving", http.StatusConflict)

	got := decodeBody[BackupResponse](t, post("alice", "backend", http.StatusCreated))
	if got.Workspace != "backend" || got.Trigger != "manual" || got.Phase != "Pending" || !got.WorkspaceExists {
		t.Errorf("created = %+v", got)
	}
	stored, err := e.store.GetBackup(t.Context(), "alice", got.Name)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Labels[naming.LabelUser] != "alice" || len(stored.Finalizers) != 1 || stored.Spec.Imported != nil {
		t.Errorf("stored = %+v", stored)
	}
	post("alice", "backend", http.StatusConflict) // still waiting
	post("alice", "api", http.StatusCreated)

	e.addBackup("legacy-1", "legacy", idev1alpha1.BackupCompleted, 1)
	post("alice", "legacy", http.StatusCreated) // a finished one does not count
}

// TestListAndDeleteBackups_FP14_F_09 lists backups newest first, also of deleted workspaces, and
// marks a deleted one so that its snapshot goes too. Admins only read (FP14-F-12).
func TestListAndDeleteBackups_FP14_F_09(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	e.setTarget(idev1alpha1.BackupTargetReady, "")
	e.addBackup("backend-1", "backend", idev1alpha1.BackupCompleted, 1024)
	e.addBackup("gone-1", "gone", idev1alpha1.BackupCompleted, 2048)
	e.addBackup("backend-2", "backend", idev1alpha1.BackupRunning, 0)
	newest := &idev1alpha1.WorkspaceBackup{}
	if err := e.store.Client.Get(t.Context(), client.ObjectKey{Namespace: naming.Namespace("alice"), Name: "gone-1"}, newest); err != nil {
		t.Fatal(err)
	}
	newest.Status.StartTime = new(metav1.NewTime(time.Now().Add(time.Hour)))
	if err := e.store.Client.Update(t.Context(), newest); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		actor, method, path string
		want, backups       int
	}{
		{"alice", http.MethodGet, "/api/backups", http.StatusOK, 3},
		{"bob", http.MethodGet, "/api/backups", http.StatusOK, 0},
		{"root", http.MethodGet, "/api/admin/users/alice/backups", http.StatusOK, 3},
		{"root", http.MethodGet, "/api/admin/users/nobody/backups", http.StatusNotFound, 0},
		{"bob", http.MethodGet, "/api/admin/users/alice/backups", http.StatusForbidden, 0},
		{"root", http.MethodPost, "/api/admin/users/alice/backups", http.StatusMethodNotAllowed, 0},
		{"root", http.MethodDelete, "/api/admin/users/alice/backups/gone-1", http.StatusNotFound, 0},
		{"root", http.MethodDelete, "/api/backups/gone-1", http.StatusNotFound, 0},
		{"bob", http.MethodDelete, "/api/backups/gone-1", http.StatusNotFound, 0},
		{"alice", http.MethodDelete, "/api/backups/backend-2", http.StatusConflict, 0}, // running
	} {
		rec := e.do(tt.actor, tt.method, tt.path, nil)
		if rec.Code != tt.want {
			t.Errorf("%s %s %s = %d, want %d: %s", tt.actor, tt.method, tt.path, rec.Code, tt.want, rec.Body)
			continue
		}
		e.secretFree(rec, e.target().Password)
		if rec.Code != http.StatusOK {
			continue
		}
		got := decodeBody[BackupsResponse](t, rec)
		if len(got.Backups) != tt.backups {
			t.Errorf("%s sees %d backups, want %d", tt.actor, len(got.Backups), tt.backups)
		}
		if tt.backups == 0 {
			continue
		}
		if b := got.Backups[0]; b.Name != "gone-1" || b.WorkspaceExists || b.Size != 2048 || b.Trigger != "scheduled" {
			t.Errorf("first = %+v", b)
		}
		if got.Target == nil || got.Target.Phase != "Ready" {
			t.Errorf("target = %+v", got.Target)
		}
	}

	if rec := e.do("alice", http.MethodDelete, "/api/backups/gone-1", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	b, err := e.store.GetBackup(t.Context(), "alice", "gone-1") // the finalizer keeps it for the operator
	if err != nil {
		t.Fatal(err)
	}
	if b.DeletionTimestamp == nil || b.Annotations[idev1alpha1.AnnotationDeleteData] != annotationTrue {
		t.Errorf("deleted backup: %v %v", b.DeletionTimestamp, b.Annotations)
	}
	if !strings.Contains(e.logs.String(), `"msg":"Backup deleted"`) {
		t.Error("the audit log lacks the deletion")
	}
}

// TestRestore_FP14_F_10 creates workspaces from a backup.
func TestRestore_FP14_F_10(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	e.addBackup("gone-1", "gone", idev1alpha1.BackupCompleted, 12<<30)
	e.addBackup("gone-2", "gone", idev1alpha1.BackupFailed, 0)
	req := func(name, from, storage string) CreateWorkspaceRequest {
		return CreateWorkspaceRequest{Name: name, Template: "base", Storage: storage, RestoreFrom: from}
	}
	adopt := req("r1", "gone-1", "20Gi")
	adopt.AdoptVolume = true
	namespaceReady(t, e, "alice")
	for _, tt := range []struct {
		name, actor, path string
		body              CreateWorkspaceRequest
		want              int
	}{
		{"missing backup", "alice", "/api/workspaces", req("r1", "nope", "20Gi"), http.StatusUnprocessableEntity},
		{"failed backup", "alice", "/api/workspaces", req("r1", "gone-2", "20Gi"), http.StatusConflict},
		{"too small", "alice", "/api/workspaces", req("r1", "gone-1", "10Gi"), http.StatusUnprocessableEntity},
		{"with a kept volume", "alice", "/api/workspaces", adopt, http.StatusUnprocessableEntity},
		{"another user's backup", "bob", "/api/workspaces", req("r1", "gone-1", "20Gi"), http.StatusUnprocessableEntity},
		{"admin for a user", "root", "/api/admin/users/alice/workspaces", req("r1", "gone-1", "20Gi"), http.StatusForbidden},
		{"restore", "alice", "/api/workspaces", req("r1", "gone-1", "20Gi"), http.StatusCreated},
	} {
		if rec := e.do(tt.actor, http.MethodPost, tt.path, tt.body); rec.Code != tt.want {
			t.Errorf("%s: %d, want %d: %s", tt.name, rec.Code, tt.want, rec.Body)
		}
	}
	ws := e.workspace("alice", "r1")
	if ws.Spec.RestoreFrom == nil || ws.Spec.RestoreFrom.Backup != "gone-1" {
		t.Fatalf("restoreFrom = %+v", ws.Spec.RestoreFrom)
	}

	// Until the restore is over, the backup cannot be deleted and the workspace not backed up.
	e.setTarget(idev1alpha1.BackupTargetReady, "")
	if rec := e.do("alice", http.MethodDelete, "/api/backups/gone-1", nil); rec.Code != http.StatusConflict {
		t.Errorf("delete during the restore: %d, want 409", rec.Code)
	}
	if rec := e.do("alice", http.MethodPost, "/api/backups", CreateBackupRequest{Workspace: "r1"}); rec.Code != http.StatusConflict {
		t.Errorf("back up during the restore: %d, want 409", rec.Code)
	}
	ws.Status.Restore = &idev1alpha1.RestoreStatus{Phase: idev1alpha1.RestoreCompleted}
	if err := e.store.Client.Status().Update(t.Context(), ws); err != nil {
		t.Fatal(err)
	}
	got := decodeBody[WorkspaceResponse](t, e.do("alice", http.MethodGet, "/api/workspaces/r1", nil))
	if got.RestoreFrom != "gone-1" || got.Restore == nil || got.Restore.Phase != "Completed" {
		t.Errorf("response = %+v", got)
	}
	if rec := e.do("alice", http.MethodDelete, "/api/backups/gone-1", nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete after the restore: %d", rec.Code)
	}
}

// TestBackupSchedule_FP14_F_07 sets, keeps and removes the schedule of a workspace.
func TestBackupSchedule_FP14_F_07(t *testing.T) {
	e := newBackupEnv(t, testBackupNS)
	patch := func(actor, path string, s BackupSchedule) *httptest.ResponseRecorder {
		return e.do(actor, http.MethodPatch, path, UpdateWorkspaceRequest{BackupSchedule: &s})
	}
	const own, admin = "/api/workspaces/backend", "/api/admin/users/alice/workspaces/backend"
	if rec := patch("alice", own, BackupSchedule{Frequency: "daily"}); rec.Code != http.StatusConflict {
		t.Errorf("without a target: %d, want 409", rec.Code)
	}
	e.setTarget(idev1alpha1.BackupTargetReady, "")
	for _, tt := range []struct {
		name, actor, path string
		schedule          BackupSchedule
		want              int
		stored            *idev1alpha1.BackupSchedule
	}{
		{"unknown frequency", "alice", own, BackupSchedule{Frequency: "hourly"}, http.StatusUnprocessableEntity, nil},
		{"hour 24", "alice", own, BackupSchedule{Frequency: "daily", Hour: 24}, http.StatusUnprocessableEntity, nil},
		{"weekday 7", "alice", own, BackupSchedule{Frequency: "weekly", Weekday: 7}, http.StatusUnprocessableEntity, nil},
		{"by an admin", "root", admin, BackupSchedule{Frequency: "daily"}, http.StatusForbidden, nil},
		{"daily", "alice", own, BackupSchedule{Frequency: "daily", Hour: 3, Weekday: 5}, http.StatusOK,
			&idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupDaily, Hour: 3}},
		{"weekly", "alice", own, BackupSchedule{Frequency: "weekly", Hour: 4, Weekday: 1}, http.StatusOK,
			&idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupWeekly, Hour: 4, Weekday: 1}},
	} {
		rec := patch(tt.actor, tt.path, tt.schedule)
		if rec.Code != tt.want {
			t.Errorf("%s: %d, want %d: %s", tt.name, rec.Code, tt.want, rec.Body)
		}
		got, want := asJSON(t, e.workspace("alice", "backend").Spec.BackupSchedule), asJSON(t, tt.stored)
		if got != want {
			t.Errorf("%s: stored %s, want %s", tt.name, got, want)
		}
	}

	// Other changes, also by an admin, keep the schedule.
	if rec := e.do("root", http.MethodPatch, admin, UpdateWorkspaceRequest{Running: new(false)}); rec.Code != http.StatusOK {
		t.Errorf("stop: %d %s", rec.Code, rec.Body)
	}
	if e.workspace("alice", "backend").Spec.BackupSchedule == nil {
		t.Error("stopping removed the schedule")
	}
	rec := patch("alice", own, BackupSchedule{Frequency: "off"})
	if got := decodeBody[WorkspaceResponse](t, rec); rec.Code != http.StatusOK || got.BackupSchedule != nil ||
		e.workspace("alice", "backend").Spec.BackupSchedule != nil {
		t.Errorf("off: %d %+v", rec.Code, got.BackupSchedule)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
