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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/utils/ptr"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/idle"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const annotationTrue = "true"

// Workspaces is the workspace API (FP-5). On /api/workspaces the owner and the namespace always
// come from the session (FP5-F-01, hard rule 5): another user's workspace does not exist there.
// Admins reach any user's workspaces through /api/admin with the same handlers and checks
// (FP8-F-01, ADR-0017).
type Workspaces struct {
	store      *k8s.Store
	auth       *auth.Service
	hub        *Hub
	baseDomain string
	log        *slog.Logger
	now        func() time.Time
}

// NewWorkspaces returns the workspace API; hub feeds the event stream.
func NewWorkspaces(store *k8s.Store, authn *auth.Service, hub *Hub, baseDomain string, log *slog.Logger) *Workspaces {
	return &Workspaces{store: store, auth: authn, hub: hub, baseDomain: baseDomain, log: log, now: time.Now}
}

// Register adds the routes; every one needs a session, those under /api/admin an admin.
func (a *Workspaces) Register(mux *http.ServeMux) {
	s := func(h http.HandlerFunc) http.Handler { return a.auth.RequireSession(h) }
	admin := func(h http.HandlerFunc) http.Handler { return a.auth.RequireSession(auth.RequireAdmin(h)) }
	// The owner of these routes comes from the path, and only after the admin check.
	of := func(h http.HandlerFunc) http.Handler { return admin(a.asOwner(h)) }
	mux.Handle("GET /api/templates", s(a.listTemplates))
	mux.Handle("GET /api/workspaces", s(a.list))
	mux.Handle("POST /api/workspaces", s(a.create))
	mux.Handle("GET /api/workspaces/{name}", s(a.get))
	mux.Handle("PATCH /api/workspaces/{name}", s(a.update))
	mux.Handle("POST /api/workspaces/{name}/restart", s(a.restart))
	mux.Handle("DELETE /api/workspaces/{name}", s(a.delete))
	mux.Handle("GET /api/workspaces/{name}/diagnostics", s(a.diagnostics))
	mux.Handle("GET /api/workspaces/{name}/yaml", s(a.yaml))
	mux.Handle("GET /api/volumes", s(a.listVolumes))
	mux.Handle("DELETE /api/volumes/{name}", s(a.deleteVolume))
	mux.Handle("GET /api/events", s(a.events))
	mux.Handle("GET /api/me/limits", s(a.limits))

	mux.Handle("GET /api/admin/workspaces", admin(a.listAll))
	mux.Handle("GET /api/admin/templates", admin(a.listAdminTemplates))
	mux.Handle("POST /api/admin/templates", admin(a.createTemplate))
	mux.Handle("PATCH /api/admin/templates/{name}", admin(a.updateTemplate))
	mux.Handle("DELETE /api/admin/templates/{name}", admin(a.deleteTemplate))
	mux.Handle("GET /api/admin/events", admin(a.adminEvents))
	mux.Handle("GET /api/admin/users/{owner}/workspaces", of(a.list))
	mux.Handle("POST /api/admin/users/{owner}/workspaces", of(a.create))
	mux.Handle("GET /api/admin/users/{owner}/workspaces/{name}", of(a.get))
	mux.Handle("PATCH /api/admin/users/{owner}/workspaces/{name}", of(a.update))
	mux.Handle("POST /api/admin/users/{owner}/workspaces/{name}/restart", of(a.restart))
	mux.Handle("DELETE /api/admin/users/{owner}/workspaces/{name}", of(a.delete))
	mux.Handle("GET /api/admin/users/{owner}/workspaces/{name}/diagnostics", of(a.diagnostics))
	mux.Handle("GET /api/admin/users/{owner}/workspaces/{name}/yaml", of(a.yaml))
	mux.Handle("GET /api/admin/users/{owner}/limits", of(a.limits))
	mux.Handle("GET /api/admin/users/{owner}/volumes", of(a.listVolumes))
	mux.Handle("DELETE /api/admin/users/{owner}/volumes/{name}", of(a.deleteVolume))
}

// ownerKey carries the owner of an admin route in the request context.
type ownerKey struct{}

// asOwner makes the user named in the path the owner of the request; it must run behind
// RequireAdmin. The user need not exist: an admin can still clean up what a removed user left.
func (a *Workspaces) asOwner(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("owner")
		if naming.ValidateUsername(name) != nil {
			httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "there is no user named "+name)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ownerKey{}, name)))
	}
}

// owner returns whose workspaces a request addresses: on the admin routes the user set by asOwner,
// everywhere else the signed-in user. A path value alone never selects an owner (hard rule 5).
func owner(r *http.Request) string {
	if o, ok := r.Context().Value(ownerKey{}).(string); ok {
		return o
	}
	return username(r)
}

// ownerHas starts a message about the owner's resources: "you have" or "alice has".
func ownerHas(r *http.Request) string {
	if o := owner(r); o != username(r) {
		return o + " has"
	}
	return "you have"
}

// Resources are CPU, memory and storage as quantities, e.g. "2", "4Gi", "20Gi".
type Resources struct {
	CPU     string `json:"cpu"`
	Memory  string `json:"memory"`
	Storage string `json:"storage"`
}

func templateResources(r idev1alpha1.TemplateResources) Resources {
	return Resources{CPU: r.CPU.String(), Memory: r.Memory.String(), Storage: r.Storage.String()}
}

// TemplateResponse is a workspace template.
type TemplateResponse struct {
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	Description string    `json:"description,omitempty"`
	Image       string    `json:"image"`
	Defaults    Resources `json:"defaults"`
	Limits      Resources `json:"limits"`
	// Docker is set when the template runs Docker in its workspaces, with the sidecar's fixed
	// resources (FP12-F-01, FP12-F-06).
	Docker *DockerResources `json:"docker,omitempty"`
	// IdleTimeout is set when the template stops unused workspaces (FP7-F-01).
	IdleTimeout *IdleTimeout `json:"idleTimeout,omitempty"`
	// Deprecated templates are refused for new workspaces and switches (FP8-F-09); they stay
	// listed, as the workspaces using them need their limits.
	Deprecated bool `json:"deprecated"`
}

// DockerResources are the fixed resources of the Docker sidecar (FP12-F-01).
type DockerResources struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

func dockerResources(d *idev1alpha1.DockerSpec) *DockerResources {
	if d == nil {
		return nil
	}
	return &DockerResources{CPU: d.CPU.String(), Memory: d.Memory.String()}
}

// ConditionResponse is a status condition of a workspace.
type ConditionResponse struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// WorkspaceResponse is a workspace as the API shows it.
type WorkspaceResponse struct {
	Owner     string    `json:"owner"`
	Name      string    `json:"name"`
	Template  string    `json:"template"`
	Image     string    `json:"image"`
	Running   bool      `json:"running"`
	Resources Resources `json:"resources"`
	GitRepo   string    `json:"gitRepo,omitempty"`
	// DotfilesRepo was applied once at the first start (FP12-F-07); it cannot be changed.
	DotfilesRepo string `json:"dotfilesRepo,omitempty"`
	// Docker is set when the workspace runs Docker (FP12-F-02, FP12-F-06).
	Docker *DockerResources `json:"docker,omitempty"`
	Phase  string           `json:"phase"`
	Host   string           `json:"host"`
	URL    string           `json:"url"`
	// PortURLTemplate is the URL of the port hosts with "{port}" in place of the port (FP10-F-09).
	PortURLTemplate string `json:"portUrlTemplate"`
	UpdateAvailable bool   `json:"updateAvailable"`
	// TemplateDeprecated is set while the workspace's template is deprecated (FP8-F-09).
	TemplateDeprecated bool                `json:"templateDeprecated"`
	Deleting           bool                `json:"deleting"`
	Conditions         []ConditionResponse `json:"conditions"`
	CreatedAt          time.Time           `json:"createdAt"`
	// StorageExpandable is set by GET /api/workspaces/{name} only: false when the StorageClass of
	// the home volume does not allow growing it (FP5-F-06).
	StorageExpandable *bool `json:"storageExpandable,omitempty"`
	// BackupSchedule is unset while no backups are scheduled (FP14-F-07).
	BackupSchedule *BackupSchedule `json:"backupSchedule,omitempty"`
	// Backup summarizes the backups of the workspace (FP14-F-11), unset without any.
	Backup *BackupSummary `json:"backup,omitempty"`
	// RestoreFrom is the backup the workspace was created from, Restore its progress (FP14-F-10).
	RestoreFrom string           `json:"restoreFrom,omitempty"`
	Restore     *RestoreResponse `json:"restore,omitempty"`
	// IdleTimeoutMinutes is the workspace's own timeout, 0 for none (FP7-F-02).
	IdleTimeoutMinutes int32 `json:"idleTimeoutMinutes"`
	// Idle is the idle shutdown as it applies, unset without a timeout and a stop (FP7-F-14).
	Idle *IdleResponse `json:"idle,omitempty"`
}

// IdleResponse is the idle shutdown of a workspace (FP7-F-14). The time of the last use is left
// out on purpose, so nobody's working hours are on display.
type IdleResponse struct {
	// TimeoutMinutes is the timeout that applies, at most the template's maximum; 0 for none.
	TimeoutMinutes int32 `json:"timeoutMinutes"`
	// StoppedAt and StoppedAfterMinutes are set while the workspace is stopped by the operator.
	StoppedAt           *time.Time `json:"stoppedAt,omitempty"`
	StoppedAfterMinutes int32      `json:"stoppedAfterMinutes,omitempty"`
	// Message explains why the last use is unknown; the workspace keeps running meanwhile.
	Message string `json:"message,omitempty"`
}

// idleResponse shows the idle shutdown of a workspace; t is nil while its template is missing.
func idleResponse(ws *idev1alpha1.Workspace, t *idev1alpha1.WorkspaceTemplate) *IdleResponse {
	r := IdleResponse{TimeoutMinutes: idle.Timeout(ws, t)}
	if st := ws.Status.Idle; st != nil && ws.Spec.Running && r.TimeoutMinutes > 0 {
		r.Message = st.Message
	} else if st != nil && !ws.Spec.Running && st.StoppedAt != nil {
		at := st.StoppedAt.UTC()
		r.StoppedAt, r.StoppedAfterMinutes = &at, st.TimeoutMinutes
	}
	if r == (IdleResponse{}) {
		return nil
	}
	return &r
}

// workspaceResponse shows a workspace; its template is read from the cache.
func (a *Workspaces) workspaceResponse(ctx context.Context, ws *idev1alpha1.Workspace) WorkspaceResponse {
	r := WorkspaceResponse{
		Owner: ws.Spec.Owner, Name: ws.Name, Template: ws.Spec.Template, Image: ws.Spec.Image, Running: ws.Spec.Running,
		Resources: Resources{
			CPU: ws.Spec.Resources.CPU.String(), Memory: ws.Spec.Resources.Memory.String(), Storage: ws.Spec.Storage.String(),
		},
		GitRepo: ws.Spec.GitRepo, DotfilesRepo: ws.Spec.DotfilesRepo, Docker: dockerResources(ws.Spec.Docker),
		Phase:           string(ws.Status.Phase),
		Host:            naming.WorkspaceHost(ws.Spec.Owner, ws.Name, a.baseDomain),
		URL:             naming.WorkspaceURL(ws.Spec.Owner, ws.Name, a.baseDomain),
		PortURLTemplate: naming.PortURLTemplate(ws.Spec.Owner, ws.Name, a.baseDomain),
		UpdateAvailable: ws.Status.UpdateAvailable, Deleting: ws.DeletionTimestamp != nil,
		Conditions: make([]ConditionResponse, 0, len(ws.Status.Conditions)), CreatedAt: ws.CreationTimestamp.UTC(),
		IdleTimeoutMinutes: ptr.Deref(ws.Spec.IdleTimeoutMinutes, 0),
	}
	if r.Phase == "" {
		r.Phase = string(idev1alpha1.PhasePending)
	}
	t, err := a.store.GetTemplate(ctx, ws.Spec.Template)
	if err != nil {
		t = nil
	} else {
		r.TemplateDeprecated = t.Spec.Deprecated
	}
	r.Idle = idleResponse(ws, t)
	addBackupInfo(&r, ws)
	for _, c := range ws.Status.Conditions {
		r.Conditions = append(r.Conditions, ConditionResponse{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return r
}

// VolumeResponse is a retained home volume of a deleted workspace (ADR-0005).
type VolumeResponse struct {
	// Name is the name of the deleted workspace; a new workspace of this name can reuse it.
	Name         string     `json:"name"`
	Size         string     `json:"size"`
	StorageClass string     `json:"storageClass,omitempty"`
	RetainedAt   *time.Time `json:"retainedAt,omitempty"`
}

func volumeResponse(pvc *corev1.PersistentVolumeClaim) VolumeResponse {
	size := pvc.Status.Capacity[corev1.ResourceStorage]
	if size.IsZero() {
		size = pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	}
	r := VolumeResponse{Name: pvc.Labels[naming.LabelWorkspace], Size: size.String()}
	if pvc.Spec.StorageClassName != nil {
		r.StorageClass = *pvc.Spec.StorageClassName
	}
	if at, err := time.Parse(time.RFC3339, pvc.Annotations[naming.AnnotationRetainedAt]); err == nil {
		at = at.UTC()
		r.RetainedAt = &at
	}
	return r
}

func retained(pvc *corev1.PersistentVolumeClaim) bool {
	return pvc.Labels[naming.LabelRetained] == annotationTrue
}

// username returns the signed-in user; RequireSession guarantees one.
func username(r *http.Request) string {
	p, _ := auth.PrincipalFrom(r.Context())
	return p.User.Name
}

// audit logs a change with the acting user, and the owner when an admin acts on another user's
// workspace (NF-21, FP8-F-06).
func (a *Workspaces) audit(r *http.Request, msg, workspace string, kv ...any) {
	args := []any{logKeyAudit, true, logKeyUser, username(r)}
	if o := owner(r); o != username(r) {
		args = append(args, "owner", o)
	}
	args = append(args, "workspace", workspace)
	a.log.Info(msg, append(args, kv...)...)
}

func (a *Workspaces) listTemplates(w http.ResponseWriter, r *http.Request) {
	templates, err := a.store.ListTemplates(r.Context())
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing the templates", err)
		return
	}
	out := make([]TemplateResponse, 0, len(templates))
	for i := range templates {
		out = append(out, templateResponse(&templates[i]))
	}
	slices.SortFunc(out, func(x, y TemplateResponse) int { return strings.Compare(x.DisplayName, y.DisplayName) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (a *Workspaces) list(w http.ResponseWriter, r *http.Request) {
	out, err := a.snapshot(r)
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing your workspaces", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// snapshot returns the owner's workspaces, sorted by name.
func (a *Workspaces) snapshot(r *http.Request) ([]WorkspaceResponse, error) {
	list, err := a.store.ListWorkspaces(r.Context(), owner(r))
	if err != nil {
		return nil, err
	}
	return a.responses(r.Context(), list), nil
}

// snapshotAll returns the workspaces of all users, sorted by owner and name (FP8-F-02).
func (a *Workspaces) snapshotAll(r *http.Request) ([]WorkspaceResponse, error) {
	list, err := a.store.ListAllWorkspaces(r.Context())
	if err != nil {
		return nil, err
	}
	return a.responses(r.Context(), list), nil
}

func (a *Workspaces) responses(ctx context.Context, list []idev1alpha1.Workspace) []WorkspaceResponse {
	out := make([]WorkspaceResponse, 0, len(list))
	for i := range list {
		out = append(out, a.workspaceResponse(ctx, &list[i]))
	}
	slices.SortFunc(out, func(x, y WorkspaceResponse) int {
		if c := strings.Compare(x.Owner, y.Owner); c != 0 {
			return c
		}
		return strings.Compare(x.Name, y.Name)
	})
	return out
}

// listAll lists the workspaces of all users for admins (FP8-F-02).
func (a *Workspaces) listAll(w http.ResponseWriter, r *http.Request) {
	out, err := a.snapshotAll(r)
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing all workspaces", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// target reads the workspace named in the path from the owner's namespace; it writes the error
// response itself. A workspace of another user is simply not found (FP5 acceptance criterion).
func (a *Workspaces) target(w http.ResponseWriter, r *http.Request) (*idev1alpha1.Workspace, bool) {
	name := r.PathValue("name")
	ws, err := a.store.GetWorkspace(r.Context(), owner(r), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, ownerHas(r)+" no workspace named "+name)
		return nil, false
	case err != nil:
		httpx.WriteKubeError(w, a.log, "reading the workspace "+name, err)
		return nil, false
	}
	return ws, true
}

func (a *Workspaces) get(w http.ResponseWriter, r *http.Request) {
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	resp := a.workspaceResponse(r.Context(), ws)
	if pvc, err := a.store.HomeVolume(r.Context(), ws.Spec.Owner, ws.Name); err == nil {
		expandable, err := a.store.VolumeExpandable(r.Context(), pvc)
		if err != nil && !errors.Is(err, k8s.ErrNotFound) {
			httpx.WriteKubeError(w, a.log, "reading the storage class of "+ws.Name, err)
			return
		}
		resp.StorageExpandable = &expandable
	} else if !errors.Is(err, k8s.ErrNotFound) {
		httpx.WriteKubeError(w, a.log, "reading the home volume of "+ws.Name, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// writeError answers a missing user with 404, a forbidden action with 403, a refused value with 422,
// a conflicting state or an exceeded limit with 409 and everything else as a Kubernetes error.
func (a *Workspaces) writeError(w http.ResponseWriter, what string, err error) {
	var invalid invalidError
	var conflict conflictError
	var missing notFoundError
	var forbidden forbiddenError
	var limit limitError
	switch {
	case errors.As(err, &limit):
		httpx.WriteError(w, http.StatusConflict, httpx.CodeLimitExceeded, limit.msg)
	case errors.As(err, &forbidden):
		httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, forbidden.msg)
	case errors.As(err, &missing):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, missing.msg)
	case errors.As(err, &invalid):
		httpx.WriteError(w, http.StatusUnprocessableEntity, httpx.CodeInvalid, invalid.msg)
	case errors.As(err, &conflict):
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, conflict.msg)
	default:
		httpx.WriteKubeError(w, a.log, what, err)
	}
}

// template reads the template of a write; a missing one is a refused value.
func (a *Workspaces) template(r *http.Request, name string) (*idev1alpha1.WorkspaceTemplate, error) {
	if name == "" {
		return nil, invalidf("choose a template")
	}
	t, err := a.store.GetTemplate(r.Context(), name)
	if errors.Is(err, k8s.ErrNotFound) {
		return nil, invalidf("the template %s does not exist", name)
	}
	return t, err
}

// desired returns the web UI's part of an existing workspace: the spec and the annotations it
// manages. Server-side apply gives up every field left out, so every write starts from here.
func desired(ws *idev1alpha1.Workspace) *idev1alpha1.Workspace {
	d := &idev1alpha1.Workspace{Name: ws.Name, Namespace: ws.Namespace, Spec: *ws.Spec.DeepCopy()}
	for _, key := range []string{
		idev1alpha1.AnnotationRestartRequestedAt, idev1alpha1.AnnotationAdoptVolume, idev1alpha1.AnnotationDeleteData,
	} {
		if v, ok := ws.Annotations[key]; ok {
			if d.Annotations == nil {
				d.Annotations = map[string]string{}
			}
			d.Annotations[key] = v
		}
	}
	return d
}

// PreviewResponse answers a dry run (NF-09): the workspace as it would be and the manifests before
// and after as YAML, for a preview or a diff.
type PreviewResponse struct {
	Workspace WorkspaceResponse `json:"workspace"`
	Before    string            `json:"before,omitempty"`
	After     string            `json:"after"`
	// RetainedVolume is a kept home volume of an earlier workspace of the same name, which the new
	// workspace can reuse (FP5-F-09).
	RetainedVolume *VolumeResponse `json:"retainedVolume,omitempty"`
}

// CreateWorkspaceRequest is the body of POST /api/workspaces. Empty resources take the template's
// defaults; the image always comes from the template (FP5-F-12).
type CreateWorkspaceRequest struct {
	Name     string `json:"name"`
	Template string `json:"template"`
	CPU      string `json:"cpu"`
	Memory   string `json:"memory"`
	Storage  string `json:"storage"`
	GitRepo  string `json:"gitRepo"`
	// DotfilesRepo is applied once at the first start; the wizard prefills the owner's setting
	// (FP12-F-07, FP12-F-08).
	DotfilesRepo string `json:"dotfilesRepo"`
	AdoptVolume  bool   `json:"adoptVolume"`
	// RestoreFrom is the name of a completed backup of the user; the home is restored from it
	// before the workspace starts (FP14-F-10).
	RestoreFrom string `json:"restoreFrom"`
	// IdleTimeoutMinutes left out takes the template's default, 0 switches the idle shutdown off
	// (FP7-F-02).
	IdleTimeoutMinutes *int32 `json:"idleTimeoutMinutes"`
}

func (a *Workspaces) create(w http.ResponseWriter, r *http.Request) {
	var req CreateWorkspaceRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	dryRun := r.URL.Query().Get("dryRun") == annotationTrue
	user := owner(r)
	what := "creating the workspace " + req.Name
	if user != username(r) {
		if err := a.checkNewOwner(r, user); err != nil {
			a.writeError(w, what, err)
			return
		}
	}

	ws, volume, err := a.newWorkspace(r, user, &req)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	if volume != nil && !req.AdoptVolume && !dryRun {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "a home volume of an earlier workspace "+req.Name+
			" was kept; reuse it or delete it under retained volumes first")
		return
	}
	if err := a.checkUserLimits(r.Context(), nil, ws, false); err != nil {
		a.writeError(w, what, err)
		return
	}
	if err := a.store.CreateWorkspace(r.Context(), ws, dryRun); err != nil {
		a.writeError(w, what, err)
		return
	}
	if dryRun {
		after, err := manifestYAML(ws, false)
		if err != nil {
			a.writeError(w, what, err)
			return
		}
		resp := PreviewResponse{Workspace: a.workspaceResponse(r.Context(), ws), After: after}
		if volume != nil {
			v := volumeResponse(volume)
			resp.RetainedVolume = &v
		}
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	a.audit(r, "Workspace created", ws.Name, "template", ws.Spec.Template, "adoptVolume", req.AdoptVolume,
		"restoreFrom", req.RestoreFrom)
	httpx.WriteJSON(w, http.StatusCreated, a.workspaceResponse(r.Context(), ws))
}

// checkNewOwner refuses a workspace that an admin creates for a user who does not exist, is
// disabled, or has no namespace yet (FP8-F-04).
func (a *Workspaces) checkNewOwner(r *http.Request, name string) error {
	u, err := a.store.GetUser(r.Context(), name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		return notFoundError{msg: "there is no user named " + name}
	case err != nil:
		return err
	case u.Spec.Disabled:
		return conflictError{msg: name + " is disabled; enable the user first"}
	case !meta.IsStatusConditionTrue(u.Status.Conditions, idev1alpha1.ConditionNamespaceReady):
		return conflictError{msg: "the namespace of " + name + " is not ready yet; try again in a moment"}
	}
	return nil
}

// notFoundError refuses a write with 404.
type notFoundError struct{ msg string }

func (e notFoundError) Error() string { return e.msg }

// newWorkspace validates a create request and returns the workspace to create and a retained
// volume of the same name, if any.
func (a *Workspaces) newWorkspace(r *http.Request, user string, req *CreateWorkspaceRequest) (
	*idev1alpha1.Workspace, *corev1.PersistentVolumeClaim, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.GitRepo = strings.TrimSpace(req.GitRepo)
	req.DotfilesRepo = strings.TrimSpace(req.DotfilesRepo)
	if err := naming.ValidateWorkspaceName(req.Name); err != nil {
		return nil, nil, invalidError{msg: strings.TrimPrefix(err.Error(), naming.ErrInvalidName.Error()+": ")}
	}
	t, err := a.template(r, req.Template)
	if err != nil {
		return nil, nil, err
	}
	if t.Spec.Deprecated {
		return nil, nil, deprecatedError(t)
	}
	var res idev1alpha1.WorkspaceResources
	if res.CPU, err = parseQuantity(fieldCPU, req.CPU, t.Spec.Defaults.CPU); err != nil {
		return nil, nil, err
	}
	if res.Memory, err = parseQuantity(fieldMemory, req.Memory, t.Spec.Defaults.Memory); err != nil {
		return nil, nil, err
	}
	storage, err := parseQuantity(fieldStorage, req.Storage, t.Spec.Defaults.Storage)
	if err != nil {
		return nil, nil, err
	}
	if err := checkLimits(t, res, storage); err != nil {
		return nil, nil, err
	}
	if err := checkGitRepo(req.GitRepo); err != nil {
		return nil, nil, err
	}
	if err := checkDotfilesRepo(req.DotfilesRepo); err != nil {
		return nil, nil, err
	}

	if err := a.checkRestore(r, user, req, storage); err != nil {
		return nil, nil, err
	}

	var idleMinutes *int32
	if req.IdleTimeoutMinutes != nil {
		if idleMinutes, err = workspaceIdleTimeout(*req.IdleTimeoutMinutes, t); err != nil {
			return nil, nil, err
		}
	} else if t.Spec.IdleTimeout != nil {
		idleMinutes = new(t.Spec.IdleTimeout.DefaultMinutes)
	}

	// The template's image and Docker setting are copied, so the workspace stays self-contained
	// (FP5-F-12, FP12-F-02).
	ws := &idev1alpha1.Workspace{
		Name: req.Name, Namespace: naming.Namespace(user),
		Spec: idev1alpha1.WorkspaceSpec{
			Owner: user, Template: t.Name, Image: t.Spec.Image, Running: true,
			Resources: res, Storage: storage, GitRepo: req.GitRepo, DotfilesRepo: req.DotfilesRepo,
			Docker: t.Spec.Docker.DeepCopy(), IdleTimeoutMinutes: idleMinutes,
		},
	}
	if req.RestoreFrom != "" {
		ws.Spec.RestoreFrom = &idev1alpha1.RestoreSource{Backup: req.RestoreFrom}
	}
	if _, err := a.store.GetWorkspace(r.Context(), user, req.Name); err == nil {
		return nil, nil, conflictError{msg: "there is already a workspace named " + req.Name}
	} else if !errors.Is(err, k8s.ErrNotFound) {
		return nil, nil, err
	}

	pvc, err := a.store.HomeVolume(r.Context(), user, req.Name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		return ws, nil, nil
	case err != nil:
		return nil, nil, err
	case !retained(pvc):
		// The volume of a workspace that is still being deleted.
		return nil, nil, conflictError{msg: "the workspace " + req.Name + " is still being deleted; try again in a moment"}
	}
	if req.AdoptVolume {
		ws.Annotations = map[string]string{idev1alpha1.AnnotationAdoptVolume: annotationTrue}
		// The operator never shrinks a volume; the workspace shows its real size.
		if size := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; size.Cmp(ws.Spec.Storage) > 0 {
			ws.Spec.Storage = size
		}
	}
	return ws, pvc, nil
}

// deprecatedError refuses a deprecated template for a new workspace or a switch (FP8-F-09).
func deprecatedError(t *idev1alpha1.WorkspaceTemplate) error {
	return invalidf("the template %s is deprecated; choose another template", t.Name)
}

// conflictError is a state that refuses a write with 409.
type conflictError struct{ msg string }

func (e conflictError) Error() string { return e.msg }

// UpdateWorkspaceRequest is the body of PATCH /api/workspaces/{name}; fields left out stay
// unchanged.
type UpdateWorkspaceRequest struct {
	Running  *bool   `json:"running"`
	CPU      *string `json:"cpu"`
	Memory   *string `json:"memory"`
	Storage  *string `json:"storage"`
	Template *string `json:"template"`
	// Image may only be the current image of the (new) template (FP5-F-05, FP5-F-12). The
	// template's current image applies the template's update: its Docker setting is copied too
	// (FP12-F-02).
	Image   *string `json:"image"`
	GitRepo *string `json:"gitRepo"`
	// BackupSchedule sets the schedule; the frequency "off" removes it (FP14-F-07).
	BackupSchedule *BackupSchedule `json:"backupSchedule"`
	// IdleTimeoutMinutes sets the time without use, 0 switches the idle shutdown off where the
	// template has no maximum (FP7-F-02).
	IdleTimeoutMinutes *int32 `json:"idleTimeoutMinutes"`
}

func (a *Workspaces) update(w http.ResponseWriter, r *http.Request) {
	var req UpdateWorkspaceRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, httpx.CodeInvalid, err.Error())
		return
	}
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	what := "changing the workspace " + ws.Name
	if ws.DeletionTimestamp != nil {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the workspace "+ws.Name+" is being deleted")
		return
	}
	d, err := a.applyChanges(r, ws, &req)
	if err == nil {
		err = a.checkUserLimits(r.Context(), ws, d, false)
	}
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	a.apply(w, r, ws, d, what, "Workspace changed")
}

// applyChanges validates a change and returns the desired workspace (FP5-F-04 to FP5-F-07,
// FP5-F-12).
func (a *Workspaces) applyChanges(r *http.Request, ws *idev1alpha1.Workspace, req *UpdateWorkspaceRequest) (*idev1alpha1.Workspace, error) {
	d := desired(ws)
	spec := &d.Spec
	if req.Running != nil {
		spec.Running = *req.Running
	}
	if req.GitRepo != nil {
		repo := strings.TrimSpace(*req.GitRepo)
		if err := checkGitRepo(repo); err != nil {
			return nil, err
		}
		spec.GitRepo = repo
	}

	if req.BackupSchedule != nil {
		if err := a.setSchedule(r, spec, req.BackupSchedule); err != nil {
			return nil, err
		}
	}

	if err := a.setIdleTimeout(r, spec, req); err != nil {
		return nil, err
	}

	resourcesChange := req.CPU != nil || req.Memory != nil || req.Storage != nil
	templateChange := req.Template != nil && *req.Template != ws.Spec.Template
	// An update may change only the Docker setting, with the image unchanged (FP12-F-02).
	imageChange := req.Image != nil && (*req.Image != ws.Spec.Image || ws.Status.UpdateAvailable)
	if !resourcesChange && !templateChange && !imageChange {
		return d, nil
	}

	// Template, image and resources are checked against the template the workspace will use.
	if templateChange {
		spec.Template = *req.Template
	}
	t, err := a.template(r, spec.Template)
	if err != nil {
		if errors.As(err, new(invalidError)) && !templateChange {
			return nil, invalidf("the template %s of this workspace no longer exists; switch to another template", spec.Template)
		}
		return nil, err
	}
	if templateChange && t.Spec.Deprecated {
		return nil, deprecatedError(t)
	}
	if err := takeTemplate(spec, ws, t, req.Image, templateChange); err != nil {
		return nil, err
	}

	if spec.Resources.CPU, err = parseQuantity(fieldCPU, deref(req.CPU), ws.Spec.Resources.CPU); err != nil {
		return nil, err
	}
	if spec.Resources.Memory, err = parseQuantity(fieldMemory, deref(req.Memory), ws.Spec.Resources.Memory); err != nil {
		return nil, err
	}
	if spec.Storage, err = parseQuantity(fieldStorage, deref(req.Storage), ws.Spec.Storage); err != nil {
		return nil, err
	}
	if spec.Storage.Cmp(ws.Spec.Storage) < 0 {
		return nil, invalidf("storage can only grow, never shrink (now %s)", ws.Spec.Storage.String())
	}
	if err := checkLimits(t, spec.Resources, spec.Storage); err != nil {
		return nil, err
	}
	if spec.Storage.Cmp(ws.Spec.Storage) > 0 {
		if err := a.checkExpandable(r, ws); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// setIdleTimeout applies the timeout of a change, checked against the template the workspace will
// use; a missing template sets no bounds (FP7-F-02).
func (a *Workspaces) setIdleTimeout(r *http.Request, spec *idev1alpha1.WorkspaceSpec, req *UpdateWorkspaceRequest) error {
	if req.IdleTimeoutMinutes == nil {
		return nil
	}
	name := spec.Template
	if req.Template != nil {
		name = *req.Template
	}
	t, err := a.store.GetTemplate(r.Context(), name)
	if errors.Is(err, k8s.ErrNotFound) {
		t = nil
	} else if err != nil {
		return err
	}
	spec.IdleTimeoutMinutes, err = workspaceIdleTimeout(*req.IdleTimeoutMinutes, t)
	return err
}

// takeTemplate applies the image rule (FP5-F-12): the current image of the template, or the image
// the workspace has. A template switch or the template's current image also takes the template's
// Docker setting (FP12-F-02).
func takeTemplate(spec *idev1alpha1.WorkspaceSpec, ws *idev1alpha1.Workspace, t *idev1alpha1.WorkspaceTemplate,
	image *string, templateChange bool) error {
	switch {
	case templateChange:
		if image != nil && *image != t.Spec.Image {
			return invalidf("switching to the template %s also switches to its image %s", t.Name, t.Spec.Image)
		}
		spec.Image, spec.Docker = t.Spec.Image, t.Spec.Docker.DeepCopy()
	case image != nil:
		if *image != t.Spec.Image && *image != ws.Spec.Image {
			return invalidf("the image must be the current image of the template %s", t.Name)
		}
		spec.Image = *image
		if *image == t.Spec.Image {
			spec.Docker = t.Spec.Docker.DeepCopy()
		}
	}
	return nil
}

// checkExpandable refuses growing storage when the StorageClass of the home volume does not allow
// it (FP5-F-06).
func (a *Workspaces) checkExpandable(r *http.Request, ws *idev1alpha1.Workspace) error {
	pvc, err := a.store.HomeVolume(r.Context(), ws.Spec.Owner, ws.Name)
	if errors.Is(err, k8s.ErrNotFound) {
		return nil // not created yet: the operator creates it with the new size
	}
	if err != nil {
		return err
	}
	expandable, err := a.store.VolumeExpandable(r.Context(), pvc)
	if err != nil && !errors.Is(err, k8s.ErrNotFound) {
		return err
	}
	if !expandable {
		return invalidf("the storage class of the home volume does not allow growing it; ask an admin")
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// apply writes the desired workspace with server-side apply, or previews it with ?dryRun=true.
func (a *Workspaces) apply(w http.ResponseWriter, r *http.Request, ws, d *idev1alpha1.Workspace, what, auditMsg string) {
	dryRun := r.URL.Query().Get("dryRun") == annotationTrue
	result, err := a.store.ApplyWorkspace(r.Context(), d, dryRun)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	if !dryRun {
		a.audit(r, auditMsg, ws.Name, "running", result.Spec.Running, "template", result.Spec.Template,
			"image", result.Spec.Image, "docker", result.Spec.Docker != nil, fieldCPU, result.Spec.Resources.CPU.String(),
			fieldMemory, result.Spec.Resources.Memory.String(), fieldStorage, result.Spec.Storage.String(),
			"idleTimeoutMinutes", ptr.Deref(result.Spec.IdleTimeoutMinutes, 0))
		httpx.WriteJSON(w, http.StatusOK, a.workspaceResponse(r.Context(), result))
		return
	}
	before, err := manifestYAML(ws, false)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	after, err := manifestYAML(result, false)
	if err != nil {
		a.writeError(w, what, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, PreviewResponse{Workspace: a.workspaceResponse(r.Context(), result), Before: before, After: after})
}

// restart restarts a running workspace's pod (FP5-F-04); the operator copies the annotation into
// the pod template (FP2-F-08).
func (a *Workspaces) restart(w http.ResponseWriter, r *http.Request) {
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	if !ws.Spec.Running || ws.DeletionTimestamp != nil {
		httpx.WriteError(w, http.StatusConflict, httpx.CodeConflict, "the workspace "+ws.Name+" is not running; start it instead")
		return
	}
	d := desired(ws)
	if d.Annotations == nil {
		d.Annotations = map[string]string{}
	}
	d.Annotations[idev1alpha1.AnnotationRestartRequestedAt] = a.now().UTC().Format(time.RFC3339Nano)
	what := "restarting the workspace " + ws.Name
	if err := a.checkUserLimits(r.Context(), ws, d, true); err != nil {
		// The workspace keeps running; without this check its new pod would be refused.
		a.writeError(w, what, err)
		return
	}
	a.apply(w, r, ws, d, what, "Workspace restarted")
}

// delete deletes a workspace; with deleteData=true its home volume as well, otherwise the operator
// keeps the volume (FP5-F-09, ADR-0005).
func (a *Workspaces) delete(w http.ResponseWriter, r *http.Request) {
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	deleteData := r.URL.Query().Get("deleteData") == annotationTrue
	what := "deleting the workspace " + ws.Name
	if (ws.Annotations[idev1alpha1.AnnotationDeleteData] == annotationTrue) != deleteData {
		d := desired(ws)
		if deleteData {
			if d.Annotations == nil {
				d.Annotations = map[string]string{}
			}
			d.Annotations[idev1alpha1.AnnotationDeleteData] = annotationTrue
		} else {
			delete(d.Annotations, idev1alpha1.AnnotationDeleteData)
		}
		if _, err := a.store.ApplyWorkspace(r.Context(), d, false); err != nil {
			httpx.WriteKubeError(w, a.log, what, err)
			return
		}
	}
	if ws.DeletionTimestamp == nil {
		if err := a.store.DeleteWorkspace(r.Context(), ws); err != nil {
			httpx.WriteKubeError(w, a.log, what, err)
			return
		}
	}
	a.audit(r, "Workspace deleted", ws.Name, "deleteData", deleteData)
	w.WriteHeader(http.StatusNoContent)
}

func (a *Workspaces) listVolumes(w http.ResponseWriter, r *http.Request) {
	pvcs, err := a.store.RetainedVolumes(r.Context(), owner(r))
	if err != nil {
		httpx.WriteKubeError(w, a.log, "listing your retained volumes", err)
		return
	}
	out := make([]VolumeResponse, 0, len(pvcs))
	for i := range pvcs {
		out = append(out, volumeResponse(&pvcs[i]))
	}
	slices.SortFunc(out, func(x, y VolumeResponse) int { return strings.Compare(x.Name, y.Name) })
	httpx.WriteJSON(w, http.StatusOK, out)
}

// deleteVolume deletes a retained home volume of the user (FP5-F-09); the only child resource the
// web UI deletes itself (ADR-0005).
func (a *Workspaces) deleteVolume(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	what := "deleting the retained volume " + name
	pvc, err := a.store.HomeVolume(r.Context(), owner(r), name)
	if errors.Is(err, k8s.ErrNotFound) || (err == nil && !retained(pvc)) {
		// A volume of a live workspace is not a retained volume (hard rule 8).
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, ownerHas(r)+" no retained volume named "+name)
		return
	}
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if err := a.store.DeleteVolume(r.Context(), pvc); err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	a.audit(r, "Retained volume deleted", name)
	w.WriteHeader(http.StatusNoContent)
}
