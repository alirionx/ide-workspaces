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
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Backups lets users set their backup target, back up workspaces and delete backups (FP-14,
// ADR-0022). The web UI only writes resources: the operator's Jobs talk to the S3 server, the web
// UI never does. Keys and password are written, never returned or logged, except that a generated
// password is returned once.
type Backups struct {
	store *k8s.Store
	auth  *auth.Service
	log   *slog.Logger
	now   func() time.Time
}

// NewBackups returns the backup API.
func NewBackups(store *k8s.Store, authn *auth.Service, log *slog.Logger) *Backups {
	return &Backups{store: store, auth: authn, log: log, now: time.Now}
}

// Register adds the routes: the own backups for every signed-in user, a read-only view for admins
// (FP14-F-12). The user always comes from the session, on the admin route from the path after the
// admin check (hard rule 5).
func (b *Backups) Register(mux *http.ServeMux) {
	self := func(h http.HandlerFunc) http.Handler { return b.auth.RequireSession(h) }
	admin := func(h http.HandlerFunc) http.Handler { return b.auth.RequireSession(auth.RequireAdmin(h)) }
	mux.Handle("GET /api/me/backup-target", self(b.getTarget))
	mux.Handle("PUT /api/me/backup-target", self(b.putTarget))
	mux.Handle("DELETE /api/me/backup-target", self(b.deleteTarget))
	mux.Handle("GET /api/backups", self(b.listOwn))
	mux.Handle("POST /api/backups", self(b.create))
	mux.Handle("DELETE /api/backups/{name}", self(b.delete))
	mux.Handle("GET /api/admin/users/{owner}/backups", admin(b.listOf))
}

// BackupTargetResponse is a backup target as the API shows it: never the keys or the password
// (hard rule 10).
type BackupTargetResponse struct {
	Endpoint  string    `json:"endpoint"`
	Region    string    `json:"region,omitempty"`
	Bucket    string    `json:"bucket"`
	Prefix    string    `json:"prefix"`
	UpdatedAt time.Time `json:"updatedAt"`
	// CACertificate is public, so the form can show it.
	CACertificate string `json:"caCertificate,omitempty"`
	// Phase is Checking, Ready or Failed, Message explains a failure (FP14-F-03).
	Phase     string     `json:"phase"`
	Message   string     `json:"message,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
}

// BackupTargetState answers the target routes. Enabled is false while backups are turned off.
type BackupTargetState struct {
	Enabled bool                  `json:"enabled"`
	Target  *BackupTargetResponse `json:"target"`
	// Password is the generated encryption password, only in the response that creates the target
	// (FP14-F-02).
	Password string `json:"password,omitempty"`
}

// BackupResponse is one backup.
type BackupResponse struct {
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
	// WorkspaceExists is false for backups of deleted workspaces (FP14-F-11).
	WorkspaceExists bool       `json:"workspaceExists"`
	Trigger         string     `json:"trigger"`
	Phase           string     `json:"phase"`
	SnapshotID      string     `json:"snapshotId,omitempty"`
	Size            int64      `json:"size"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt,omitempty"`
	EndedAt         *time.Time `json:"endedAt,omitempty"`
	Message         string     `json:"message,omitempty"`
	Deleting        bool       `json:"deleting"`
}

// BackupsResponse lists a user's backups, newest first, with the state of the target.
type BackupsResponse struct {
	BackupTargetState

	Backups []BackupResponse `json:"backups"`
}

// PutBackupTargetRequest is the body of PUT /api/me/backup-target. Without a password a new target
// gets a generated one; with it, an existing repository is connected (FP14-F-04). For the stored
// target empty keys keep the stored ones; an empty CA certificate removes the stored one.
type PutBackupTargetRequest struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	Password  string `json:"password"`
	// CACertificate holds the CA certificates (PEM) of an endpoint with a private CA.
	CACertificate string `json:"caCertificate"`
}

// CreateBackupRequest is the body of POST /api/backups.
type CreateBackupRequest struct {
	Workspace string `json:"workspace"`
}

func utc(t *metav1.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// targetState shows a target with the operator's verdict on it. A verdict on an earlier revision
// does not count: the target is being checked again.
func (b *Backups) targetState(target *backup.Target, st *idev1alpha1.BackupTargetStatus) BackupTargetState {
	out := BackupTargetState{Enabled: b.store.BackupCredentialNamespace != ""}
	if target == nil {
		return out
	}
	out.Target = &BackupTargetResponse{
		Endpoint: target.Endpoint, Region: target.Region, Bucket: target.Bucket, Prefix: target.Prefix,
		CACertificate: target.CACertificate,
		UpdatedAt:     target.UpdatedAt.UTC(), Phase: string(idev1alpha1.BackupTargetChecking),
	}
	if st != nil && st.TargetID == target.ID && st.Revision == target.Revision {
		out.Target.Phase, out.Target.Message, out.Target.CheckedAt = string(st.Phase), st.Message, utc(st.CheckedAt)
	}
	return out
}

func (b *Backups) getTarget(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	target, _, err := b.store.BackupTarget(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, "reading your backup target", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, b.targetState(target, p.User.Status.Backup))
}

// mayWrite refuses writes while the password change is pending.
func mayWrite(w http.ResponseWriter, p auth.Principal) bool {
	if p.User.Status.MustChangePassword {
		httpx.WriteError(w, http.StatusForbidden, httpx.CodePasswordChangeRequired, "change your password first")
		return false
	}
	return true
}

// putTarget sets the backup target or changes its keys (FP14-F-01, FP14-F-02, FP14-F-04).
func (b *Backups) putTarget(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if !mayWrite(w, p) {
		return
	}
	var req PutBackupTargetRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	stored, version, err := b.store.BackupTarget(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, "reading your backup target", err)
		return
	}
	target, generated, err := b.nextTarget(p.User, stored, &req)
	if err != nil {
		if conflict, ok := errors.AsType[conflictError](err); ok {
			httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, conflict.msg)
			return
		}
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, strings.ReplaceAll(err.Error(), "\n", "; "))
		return
	}
	err = b.store.SaveBackupTarget(r.Context(), p.User, target, version)
	switch {
	case errors.Is(err, k8s.ErrBackupsOff):
		httpx.WriteError(w, http.StatusServiceUnavailable, httpx.CodeInternal, err.Error())
		return
	case err != nil:
		httpx.WriteKubeError(w, b.log, "saving your backup target", err)
		return
	}
	b.log.Info("Backup target saved", logKeyAudit, true, logKeyUser, p.User.Name, "endpoint", target.Endpoint,
		"bucket", target.Bucket, "prefix", target.Prefix, "new", stored == nil)
	resp := b.targetState(target, p.User.Status.Backup)
	if generated {
		resp.Password = target.Password
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// nextTarget returns the target to store, and whether its password was generated just now. Once
// the repository was open, its location and password are fixed: other ones would silently orphan
// its backups or lock them.
func (b *Backups) nextTarget(user *idev1alpha1.WorkspaceUser, stored *backup.Target, req *PutBackupTargetRequest) (*backup.Target, bool, error) {
	ca, err := backup.NormalizeCA(req.CACertificate)
	if err != nil {
		return nil, false, err
	}
	t := &backup.Target{
		ID: backup.NewID(), Revision: backup.NewID(), UpdatedAt: b.now().UTC().Truncate(time.Second),
		Endpoint: strings.TrimSuffix(strings.TrimSpace(req.Endpoint), "/"), Region: strings.TrimSpace(req.Region),
		Bucket: strings.TrimSpace(req.Bucket), Prefix: strings.Trim(strings.TrimSpace(req.Prefix), "/"),
		AccessKey: strings.TrimSpace(req.AccessKey), SecretKey: strings.TrimSpace(req.SecretKey), Password: req.Password,
		CACertificate: ca,
	}
	if t.Prefix == "" {
		t.Prefix = user.Name
	}
	generated := false
	if stored == nil {
		if t.Password == "" {
			t.Password, t.Create, generated = backup.NewPassword(), true, true
		}
		return t, generated, t.Validate()
	}

	st := user.Status.Backup
	opened := st != nil && st.TargetID == stored.ID && st.LastPruneTime != nil
	switch {
	case opened && !t.SameLocation(*stored):
		return nil, false, conflictError{msg: "endpoint, bucket and prefix of a used target cannot be changed; " +
			"remove the target and set a new one, the existing backups stay in the bucket"}
	case opened && t.Password != "":
		return nil, false, conflictError{msg: "the repository is connected; its password cannot be changed"}
	}
	t.ID = stored.ID
	if t.Password == "" {
		t.Password, t.Create = stored.Password, stored.Create
	}
	if t.AccessKey == "" && t.SecretKey == "" && t.Endpoint == stored.Endpoint {
		t.AccessKey, t.SecretKey = stored.AccessKey, stored.SecretKey
	}
	return t, false, t.Validate()
}

// deleteTarget removes the target; the backups stay in the bucket (FP14-F-01).
func (b *Backups) deleteTarget(w http.ResponseWriter, r *http.Request) {
	name := username(r)
	err := b.store.DeleteBackupTarget(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrBackupsOff):
		httpx.WriteError(w, http.StatusServiceUnavailable, httpx.CodeInternal, err.Error())
		return
	case apierrors.IsNotFound(err):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "you have no backup target")
		return
	case err != nil:
		httpx.WriteKubeError(w, b.log, "removing your backup target", err)
		return
	}
	b.log.Info("Backup target removed", logKeyAudit, true, logKeyUser, name)
	w.WriteHeader(http.StatusNoContent)
}

func (b *Backups) listOwn(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	b.list(w, r, p.User)
}

// listOf shows an admin a user's backups and the state of the target, read-only (FP14-F-12).
func (b *Backups) listOf(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("owner")
	u, err := b.store.GetUser(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no user named "+name)
	case err != nil:
		httpx.WriteKubeError(w, b.log, "reading the user "+name, err)
	default:
		b.list(w, r, u)
	}
}

func (b *Backups) list(w http.ResponseWriter, r *http.Request, user *idev1alpha1.WorkspaceUser) {
	const what = "listing the backups"
	target, _, err := b.store.BackupTarget(r.Context(), user.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	backups, err := b.store.ListBackups(r.Context(), user.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	workspaces, err := b.store.ListWorkspaces(r.Context(), user.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	out := BackupsResponse{
		BackupTargetState: b.targetState(target, user.Status.Backup), Backups: make([]BackupResponse, 0, len(backups)),
	}
	for i := range backups {
		resp := backupResponse(&backups[i])
		resp.WorkspaceExists = slices.ContainsFunc(workspaces, func(ws idev1alpha1.Workspace) bool { return ws.Name == resp.Workspace })
		out.Backups = append(out.Backups, resp)
	}
	slices.SortFunc(out.Backups, func(x, y BackupResponse) int {
		if c := y.when().Compare(x.when()); c != 0 {
			return c
		}
		return strings.Compare(x.Name, y.Name)
	})
	httpx.WriteJSON(w, http.StatusOK, out)
}

// when is the time a backup is listed under: that of the snapshot for an imported one.
func (r BackupResponse) when() time.Time {
	if r.StartedAt != nil {
		return *r.StartedAt
	}
	return r.CreatedAt
}

func backupResponse(b *idev1alpha1.WorkspaceBackup) BackupResponse {
	r := BackupResponse{
		Name: b.Name, Workspace: b.Spec.Workspace, Trigger: string(b.Spec.Trigger), Phase: string(b.Status.Phase),
		SnapshotID: b.Status.SnapshotID, Size: b.Status.Size, CreatedAt: b.CreationTimestamp.UTC(),
		StartedAt: utc(b.Status.StartTime), EndedAt: utc(b.Status.EndTime), Message: b.Status.Message,
		Deleting: b.DeletionTimestamp != nil,
	}
	if r.Phase == "" {
		r.Phase = string(idev1alpha1.BackupPending)
	}
	return r
}

// create asks for a backup of a workspace now (FP14-F-05).
func (b *Backups) create(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if !mayWrite(w, p) {
		return
	}
	var req CreateBackupRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	what := "backing up " + req.Workspace
	refuse := func(msg string) { httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, msg) }

	target, _, err := b.store.BackupTarget(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	state := b.targetState(target, p.User.Status.Backup).Target
	switch {
	case state == nil:
		refuse("set a backup target on the Account page first")
		return
	case state.Phase == string(idev1alpha1.BackupTargetFailed):
		refuse("the backup target cannot be used: " + state.Message)
		return
	}
	ws, err := b.store.GetWorkspace(r.Context(), p.User.Name, req.Workspace)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "you have no workspace named "+req.Workspace)
		return
	case err != nil:
		httpx.WriteKubeError(w, b.log, what, err)
		return
	case ws.DeletionTimestamp != nil:
		refuse("the workspace " + ws.Name + " is being deleted")
		return
	case ws.Spec.RestoreFrom != nil && (ws.Status.Restore == nil || ws.Status.Restore.Phase != idev1alpha1.RestoreCompleted):
		refuse("the workspace " + ws.Name + " is not restored yet")
		return
	}
	backups, err := b.store.ListBackups(r.Context(), p.User.Name)
	if err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	if slices.ContainsFunc(backups, func(o idev1alpha1.WorkspaceBackup) bool {
		return o.Spec.Workspace == ws.Name && o.DeletionTimestamp == nil &&
			o.Status.Phase != idev1alpha1.BackupCompleted && o.Status.Phase != idev1alpha1.BackupFailed
	}) {
		refuse("a backup of " + ws.Name + " is already waiting or running")
		return
	}
	created := &idev1alpha1.WorkspaceBackup{
		Name: naming.BackupName(ws.Name, naming.BackupTimeSuffix(b.now())),
		Spec: idev1alpha1.WorkspaceBackupSpec{Workspace: ws.Name, Trigger: idev1alpha1.BackupManual},
	}
	if err := b.store.CreateBackup(r.Context(), p.User.Name, created); err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	}
	b.log.Info("Backup requested", logKeyAudit, true, logKeyUser, p.User.Name, "workspace", ws.Name, "backup", created.Name)
	resp := backupResponse(created)
	resp.WorkspaceExists = true
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

// delete deletes a backup from the list and its snapshot from the bucket (FP14-F-09).
func (b *Backups) delete(w http.ResponseWriter, r *http.Request) {
	name, user := r.PathValue("name"), username(r)
	what := "deleting the backup " + name
	found, err := b.store.GetBackup(r.Context(), user, name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "you have no backup named "+name)
		return
	case err != nil:
		httpx.WriteKubeError(w, b.log, what, err)
		return
	case found.Status.Phase == idev1alpha1.BackupRunning:
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the backup "+name+" is still running")
		return
	}
	if restoring, err := b.restoring(r.Context(), user, name); err != nil {
		httpx.WriteKubeError(w, b.log, what, err)
		return
	} else if restoring != "" {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the workspace "+restoring+" is being restored from this backup")
		return
	}
	if found.DeletionTimestamp == nil {
		if err := b.store.DeleteBackup(r.Context(), found); err != nil {
			httpx.WriteKubeError(w, b.log, what, err)
			return
		}
		b.log.Info("Backup deleted", logKeyAudit, true, logKeyUser, user, "workspace", found.Spec.Workspace, "backup", name)
	}
	w.WriteHeader(http.StatusNoContent)
}

// restoring returns the workspace that still waits for or runs its restore from a backup, or "".
func (b *Backups) restoring(ctx context.Context, user, name string) (string, error) {
	list, err := b.store.ListWorkspaces(ctx, user)
	if err != nil {
		return "", err
	}
	for i := range list {
		ws := &list[i]
		if ws.Spec.RestoreFrom != nil && ws.Spec.RestoreFrom.Backup == name && ws.DeletionTimestamp == nil &&
			(ws.Status.Restore == nil || ws.Status.Restore.Phase == idev1alpha1.RestoreRunning) {
			return ws.Name, nil
		}
	}
	return "", nil
}
