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
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	baseImage   = "registry.test/base:2"
	oldImage    = "registry.test/base:1"
	pythonImage = "registry.test/python:1"
)

func q(s string) resource.Quantity { return resource.MustParse(s) }

func template(name, image string, defaults, limits [3]string) *idev1alpha1.WorkspaceTemplate {
	res := func(v [3]string) idev1alpha1.TemplateResources {
		return idev1alpha1.TemplateResources{CPU: q(v[0]), Memory: q(v[1]), Storage: q(v[2])}
	}
	return &idev1alpha1.WorkspaceTemplate{
		Name: name,
		Spec: idev1alpha1.WorkspaceTemplateSpec{DisplayName: strings.ToUpper(name), Image: image,
			Defaults: res(defaults), Limits: res(limits)},
	}
}

// workspace returns a running workspace of alice.
func workspace(name, tmpl, image string) *idev1alpha1.Workspace {
	const owner = "alice"
	return &idev1alpha1.Workspace{
		Name: name, Namespace: naming.Namespace(owner),
		Spec: idev1alpha1.WorkspaceSpec{Owner: owner, Template: tmpl, Image: image, Running: true,
			Resources: idev1alpha1.WorkspaceResources{CPU: q("1"), Memory: q("2Gi")}, Storage: q("10Gi")},
		Status: idev1alpha1.WorkspaceStatus{Phase: idev1alpha1.PhaseRunning},
	}
}

func homeVolume(owner, workspace, class, size string, isRetained bool) *corev1.PersistentVolumeClaim {
	labels := naming.WorkspaceLabels(owner, workspace)
	if isRetained {
		labels[naming.LabelRetained] = "true"
	}
	return &corev1.PersistentVolumeClaim{
		Name: naming.HomePVCName(workspace), Namespace: naming.Namespace(owner), Labels: labels,
		Annotations: map[string]string{naming.AnnotationRetainedAt: "2026-12-01T10:00:00Z"},
		Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: new(class),
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: q(size)}}},
	}
}

func storageClass(name string, expandable bool) *storagev1.StorageClass {
	return &storagev1.StorageClass{Name: name, Provisioner: "test", AllowVolumeExpansion: new(expandable)}
}

// event returns a warning of a resource in alice's namespace.
func event(kind, name, reason string, at time.Time) *corev1.Event {
	const owner = "alice"
	return &corev1.Event{
		Name: name + "." + reason, Namespace: naming.Namespace(owner),
		InvolvedObject: corev1.ObjectReference{Kind: kind, Name: name, Namespace: naming.Namespace(owner)},
		Type:           corev1.EventTypeWarning, Reason: reason, Message: reason + " of " + name, Count: 2,
		LastTimestamp: metav1.NewTime(at),
	}
}

// fakeLogs answers log requests; the init container has not started.
type fakeLogs struct{}

func (fakeLogs) ContainerLog(_ context.Context, _, pod, container string, _, _ int64) (string, error) {
	if container == "git-clone" {
		return "", errors.New(`container "git-clone" is waiting to start: ErrImagePull`)
	}
	return "log of " + pod + "/" + container, nil
}

// newWorkspaceEnv: templates base and python; alice has backend (fixed storage class), api (an
// expandable volume and an old image), legacy (template gone) and leaving (a finalizer keeps it
// while it is deleted); bob has nothing, eve a retained volume "old" of 30Gi.
func newWorkspaceEnv(t *testing.T) (*env, *Hub) {
	t.Helper()
	now := time.Now()
	backend := workspace("backend", "base", baseImage)
	api := workspace("api", "base", oldImage)
	api.Status.UpdateAvailable = true
	legacy := workspace("legacy", "removed", oldImage)
	leaving := workspace("leaving", "base", baseImage)
	leaving.Finalizers = []string{"ide.appscape.xyz/test"}
	pod := &corev1.Pod{
		Name: "ws-backend-5d8f7c9b4-x2k9p", Namespace: naming.Namespace("alice"),
		Labels:            naming.WorkspaceLabels("alice", "backend"),
		CreationTimestamp: metav1.NewTime(now),
		ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubelet", Operation: metav1.ManagedFieldsOperationUpdate,
			APIVersion: "v1", FieldsType: "FieldsV1", FieldsV1: metav1.NewFieldsV1(`{"f:status":{}}`)}},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "git-clone", Image: baseImage}},
			Containers:     []corev1.Container{{Name: "ide", Image: baseImage}},
		},
	}
	objs := []client.Object{
		user("alice", idev1alpha1.RoleUser), user("bob", idev1alpha1.RoleUser), user("eve", idev1alpha1.RoleUser),
		user("root", idev1alpha1.RoleAdmin),
		template("base", baseImage, [3]string{"1", "2Gi", "10Gi"}, [3]string{"4", "8Gi", "50Gi"}),
		template("python", pythonImage, [3]string{"500m", "1Gi", "5Gi"}, [3]string{"2", "4Gi", "20Gi"}),
		backend, api, legacy, leaving, pod,
		homeVolume("alice", "backend", "fixed", "10Gi", false),
		homeVolume("alice", "api", "grow", "10Gi", false),
		homeVolume("eve", "old", "grow", "30Gi", true),
		storageClass("fixed", false), storageClass("grow", true),
		event("Pod", pod.Name, "Failed", now.Add(-time.Minute)),
		event("PersistentVolumeClaim", naming.HomePVCName("backend"), "Provisioning", now.Add(-time.Hour)),
		event("Workspace", "backend", "VolumeAdopted", now.Add(-2*time.Hour)),
		event("Pod", "ws-backend-2-5d8f7c9b4-x2k9p", "Other", now),
		event("ReplicaSet", "ws-backend-2-5d8f7c9b4", "Other", now),
	}
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&idev1alpha1.WorkspaceUser{}, &idev1alpha1.Workspace{}).
		WithIndex(&idev1alpha1.WorkspaceUser{}, k8s.OIDCIdentityIndex, k8s.IndexOIDCIdentity).
		WithInterceptorFuncs(interceptor.Funcs{Apply: dryRunApply}).WithReturnManagedFields().Build()
	store := &k8s.Store{Client: c, SystemNamespace: testSystemNS, Logs: fakeLogs{}}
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
	hub := NewHub()
	a := NewWorkspaces(store, svc, hub, testBase, log)
	a.now = func() time.Time { return time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC) }
	a.Register(e.mux)
	NewUsers(store, svc, log).Register(e.mux)
	NewSettings(store, svc, testOIDC, testBase, log).Register(e.mux)
	return e, hub
}

// dryRunApply makes the fake client honour dry runs of server-side apply like the API server does:
// the fake ignores the option there and would store the change.
func dryRunApply(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	o := &client.ApplyOptions{}
	o.ApplyOptions(opts)
	if slices.Contains(o.DryRun, metav1.DryRunAll) {
		return nil // the result is the applied configuration itself
	}
	return c.Apply(ctx, obj, opts...)
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}
	return v
}

func (e *env) workspace(owner, name string) *idev1alpha1.Workspace {
	e.t.Helper()
	ws, err := e.store.GetWorkspace(e.t.Context(), owner, name)
	if err != nil {
		e.t.Fatalf("workspace %s/%s: %v", owner, name, err)
	}
	return ws
}

// TestWorkspaceIsolation_FP5_F_01: the namespace comes from the session; another user's workspace
// does not exist for the API (acceptance criterion: 404).
func TestWorkspaceIsolation_FP5_F_01(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	for _, tt := range []struct {
		actor, method, path string
		body                any
		want                int
	}{
		{"", http.MethodGet, "/api/workspaces", nil, http.StatusUnauthorized},
		{"bob", http.MethodGet, "/api/workspaces/backend", nil, http.StatusNotFound},
		{"bob", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{Running: new(false)}, http.StatusNotFound},
		{"bob", http.MethodPost, "/api/workspaces/backend/restart", nil, http.StatusNotFound},
		{"bob", http.MethodDelete, "/api/workspaces/backend", nil, http.StatusNotFound},
		{"bob", http.MethodGet, "/api/workspaces/backend/diagnostics", nil, http.StatusNotFound},
		{"bob", http.MethodGet, "/api/workspaces/backend/yaml", nil, http.StatusNotFound},
		{"bob", http.MethodDelete, "/api/volumes/old", nil, http.StatusNotFound},
		{"root", http.MethodGet, "/api/workspaces/backend", nil, http.StatusNotFound},
		{"alice", http.MethodGet, "/api/workspaces/backend", nil, http.StatusOK},
	} {
		t.Run(tt.actor+" "+tt.method+" "+tt.path, func(t *testing.T) {
			if rec := e.do(tt.actor, tt.method, tt.path, tt.body); rec.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
	if !e.workspace("alice", "backend").Spec.Running {
		t.Error("bob stopped alice's workspace")
	}

	list := decodeBody[[]WorkspaceResponse](t, e.do("bob", http.MethodGet, "/api/workspaces", nil))
	if len(list) != 0 {
		t.Errorf("bob sees %v", list)
	}
	list = decodeBody[[]WorkspaceResponse](t, e.do("alice", http.MethodGet, "/api/workspaces", nil))
	if len(list) != 4 || list[0].Name != "api" || !list[0].UpdateAvailable ||
		list[1].URL != "https://alice-backend."+testBase ||
		list[1].PortURLTemplate != "https://{port}-alice-backend."+testBase || list[1].Phase != "Running" {
		t.Errorf("alice sees %+v", list)
	}
}

func TestTemplates_FP5_F_03(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	got := decodeBody[[]TemplateResponse](t, e.do("bob", http.MethodGet, "/api/templates", nil))
	if len(got) != 2 || got[0].Name != "base" || got[0].Limits.Memory != "8Gi" || got[1].Defaults.CPU != "500m" {
		t.Errorf("templates = %+v", got)
	}
}

func TestCreateWorkspace_FP5_F_03_F_12(t *testing.T) {
	tests := []struct {
		name     string
		actor    string
		query    string
		body     CreateWorkspaceRequest
		wantCode int
		check    func(t *testing.T, e *env, rec *httptest.ResponseRecorder)
	}{
		{name: "template defaults and image", actor: "bob", body: CreateWorkspaceRequest{Name: "web", Template: "python"},
			wantCode: http.StatusCreated, check: func(t *testing.T, e *env, _ *httptest.ResponseRecorder) {
				ws := e.workspace("bob", "web")
				if ws.Spec.Owner != "bob" || ws.Spec.Image != pythonImage || ws.Spec.Resources.CPU.String() != "500m" ||
					ws.Spec.Storage.String() != "5Gi" || !ws.Spec.Running {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "chosen values within the limits", actor: "bob",
			body: CreateWorkspaceRequest{Name: "web", Template: "python", CPU: "2", Memory: "4Gi", Storage: "20Gi",
				GitRepo: "https://github.com/org/repo.git"},
			wantCode: http.StatusCreated, check: func(t *testing.T, e *env, _ *httptest.ResponseRecorder) {
				ws := e.workspace("bob", "web")
				if ws.Spec.Resources.Memory.String() != "4Gi" || ws.Spec.GitRepo != "https://github.com/org/repo.git" {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "preview stores nothing", actor: "bob", query: "?dryRun=true",
			body: CreateWorkspaceRequest{Name: "web", Template: "python"}, wantCode: http.StatusOK,
			check: func(t *testing.T, e *env, rec *httptest.ResponseRecorder) {
				p := decodeBody[PreviewResponse](t, rec)
				if p.Workspace.Host != "bob-web."+testBase || !strings.Contains(p.After, "image: "+pythonImage) || p.Before != "" {
					t.Errorf("preview = %+v", p)
				}
				if _, err := e.store.GetWorkspace(t.Context(), "bob", "web"); !errors.Is(err, k8s.ErrNotFound) {
					t.Error("the preview created the workspace")
				}
			}},
		{name: "invalid name", actor: "bob", body: CreateWorkspaceRequest{Name: "Web", Template: "python"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "unknown template", actor: "bob", body: CreateWorkspaceRequest{Name: "web", Template: "nope"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "cpu above the limit", actor: "bob", body: CreateWorkspaceRequest{Name: "web", Template: "python", CPU: "3"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "storage above the limit", actor: "bob",
			body: CreateWorkspaceRequest{Name: "web", Template: "python", Storage: "21Gi"}, wantCode: http.StatusUnprocessableEntity},
		{name: "not a quantity", actor: "bob", body: CreateWorkspaceRequest{Name: "web", Template: "python", Memory: "lots"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "zero memory", actor: "bob", body: CreateWorkspaceRequest{Name: "web", Template: "python", Memory: "0"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "git over http", actor: "bob",
			body:     CreateWorkspaceRequest{Name: "web", Template: "python", GitRepo: "http://github.com/org/repo.git"},
			wantCode: http.StatusUnprocessableEntity},
		{name: "git with credentials", actor: "bob",
			body:     CreateWorkspaceRequest{Name: "web", Template: "python", GitRepo: "https://me:token@github.com/org/repo.git"}, //nolint:gosec // G101: a refused example URL
			wantCode: http.StatusUnprocessableEntity},
		{name: "name taken", actor: "alice", body: CreateWorkspaceRequest{Name: "backend", Template: "base"},
			wantCode: http.StatusConflict},
		{name: "retained volume without reuse", actor: "eve", body: CreateWorkspaceRequest{Name: "old", Template: "base"},
			wantCode: http.StatusConflict},
		{name: "preview offers the retained volume", actor: "eve", query: "?dryRun=true",
			body: CreateWorkspaceRequest{Name: "old", Template: "base"}, wantCode: http.StatusOK,
			check: func(t *testing.T, _ *env, rec *httptest.ResponseRecorder) {
				p := decodeBody[PreviewResponse](t, rec)
				if p.RetainedVolume == nil || p.RetainedVolume.Size != "30Gi" || p.RetainedVolume.RetainedAt == nil {
					t.Errorf("retained volume = %+v", p.RetainedVolume)
				}
			}},
		{name: "reuse of the retained volume", actor: "eve",
			body: CreateWorkspaceRequest{Name: "old", Template: "base", AdoptVolume: true}, wantCode: http.StatusCreated,
			check: func(t *testing.T, e *env, _ *httptest.ResponseRecorder) {
				ws := e.workspace("eve", "old")
				if ws.Annotations[idev1alpha1.AnnotationAdoptVolume] != "true" || ws.Spec.Storage.String() != "30Gi" {
					t.Errorf("workspace = %+v %+v", ws.Annotations, ws.Spec)
				}
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := newWorkspaceEnv(t)
			rec := e.do(tt.actor, http.MethodPost, "/api/workspaces"+tt.query, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.check != nil {
				tt.check(t, e, rec)
			}
		})
	}
}

func TestUpdateWorkspace_FP5_F_04_to_F_07(t *testing.T) {
	tests := []struct {
		name     string
		target   string
		query    string
		body     UpdateWorkspaceRequest
		wantCode int
		check    func(t *testing.T, ws *idev1alpha1.Workspace, rec *httptest.ResponseRecorder)
	}{
		{name: "stop", target: "backend", body: UpdateWorkspaceRequest{Running: new(false)}, wantCode: http.StatusOK,
			check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.Running || ws.Spec.Image != baseImage || ws.Spec.Storage.String() != "10Gi" {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "resize within the limits", target: "backend", body: UpdateWorkspaceRequest{CPU: new("4"), Memory: new("8Gi")},
			wantCode: http.StatusOK, check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.Resources.CPU.String() != "4" || ws.Spec.Resources.Memory.String() != "8Gi" {
					t.Errorf("resources = %+v", ws.Spec.Resources)
				}
			}},
		{name: "cpu above the limit", target: "backend", body: UpdateWorkspaceRequest{CPU: new("5")},
			wantCode: http.StatusUnprocessableEntity},
		{name: "shrinking storage", target: "api", body: UpdateWorkspaceRequest{Storage: new("5Gi")},
			wantCode: http.StatusUnprocessableEntity},
		{name: "growing a fixed volume", target: "backend", body: UpdateWorkspaceRequest{Storage: new("20Gi")},
			wantCode: http.StatusUnprocessableEntity},
		{name: "growing an expandable volume", target: "api", body: UpdateWorkspaceRequest{Storage: new("20Gi")},
			wantCode: http.StatusOK, check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.Storage.String() != "20Gi" {
					t.Errorf("storage = %s", ws.Spec.Storage.String())
				}
			}},
		{name: "update to the template's image", target: "api", body: UpdateWorkspaceRequest{Image: new(baseImage)},
			wantCode: http.StatusOK, check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.Image != baseImage {
					t.Errorf("image = %s", ws.Spec.Image)
				}
			}},
		{name: "a foreign image", target: "api", body: UpdateWorkspaceRequest{Image: new("evil.test/miner:1")},
			wantCode: http.StatusUnprocessableEntity},
		{name: "the image of another template", target: "api", body: UpdateWorkspaceRequest{Image: new(pythonImage)},
			wantCode: http.StatusUnprocessableEntity},
		{name: "switch template", target: "backend",
			body:     UpdateWorkspaceRequest{Template: new("python"), CPU: new("2"), Memory: new("4Gi"), Storage: new("20Gi")},
			wantCode: http.StatusUnprocessableEntity}, // the fixed volume cannot grow to 20Gi
		{name: "switch template within its limits", target: "backend",
			body: UpdateWorkspaceRequest{Template: new("python"), CPU: new("2"), Memory: new("4Gi")}, wantCode: http.StatusOK,
			check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.Template != "python" || ws.Spec.Image != pythonImage {
					t.Errorf("spec = %+v", ws.Spec)
				}
			}},
		{name: "switch to a template whose limits are too small", target: "backend",
			body: UpdateWorkspaceRequest{Template: new("python")}, wantCode: http.StatusOK},
		{name: "switch template keeping a foreign image", target: "backend",
			body: UpdateWorkspaceRequest{Template: new("python"), Image: new(baseImage)}, wantCode: http.StatusUnprocessableEntity},
		{name: "resize with a removed template", target: "legacy", body: UpdateWorkspaceRequest{CPU: new("2")},
			wantCode: http.StatusUnprocessableEntity},
		{name: "stop with a removed template", target: "legacy", body: UpdateWorkspaceRequest{Running: new(false)},
			wantCode: http.StatusOK},
		{name: "git repository", target: "backend", body: UpdateWorkspaceRequest{GitRepo: new("https://git.test/a.git")},
			wantCode: http.StatusOK, check: func(t *testing.T, ws *idev1alpha1.Workspace, _ *httptest.ResponseRecorder) {
				if ws.Spec.GitRepo != "https://git.test/a.git" {
					t.Errorf("gitRepo = %q", ws.Spec.GitRepo)
				}
			}},
		{name: "preview with diff", target: "backend", query: "?dryRun=true", body: UpdateWorkspaceRequest{CPU: new("3")},
			wantCode: http.StatusOK, check: func(t *testing.T, ws *idev1alpha1.Workspace, rec *httptest.ResponseRecorder) {
				p := decodeBody[PreviewResponse](t, rec)
				if !strings.Contains(p.Before, "cpu: \"1\"") || !strings.Contains(p.After, "cpu: \"3\"") ||
					p.Workspace.Resources.CPU != "3" {
					t.Errorf("preview = %+v", p)
				}
				if ws.Spec.Resources.CPU.String() != "1" {
					t.Error("the preview changed the workspace")
				}
			}},
		{name: "being deleted", target: "leaving", body: UpdateWorkspaceRequest{Running: new(false)}, wantCode: http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := newWorkspaceEnv(t)
			if tt.target == "leaving" {
				if err := e.store.DeleteWorkspace(t.Context(), e.workspace("alice", "leaving")); err != nil {
					t.Fatal(err)
				}
			}
			before := e.workspace("alice", tt.target)
			rec := e.do("alice", http.MethodPatch, "/api/workspaces/"+tt.target+tt.query, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body)
			}
			after := e.workspace("alice", tt.target)
			if rec.Code != http.StatusOK && after.ResourceVersion != before.ResourceVersion {
				t.Error("a refused change was written")
			}
			if tt.check != nil {
				tt.check(t, after, rec)
			}
		})
	}
}

func TestRestartWorkspace_FP5_F_04(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	if rec := e.do("alice", http.MethodPost, "/api/workspaces/backend/restart", nil); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	ws := e.workspace("alice", "backend")
	if ws.Annotations[idev1alpha1.AnnotationRestartRequestedAt] != "2026-12-07T09:00:00Z" || !ws.Spec.Running {
		t.Errorf("workspace = %+v %+v", ws.Annotations, ws.Spec)
	}
	// A later change keeps the annotation, so the pod does not restart again.
	if rec := e.do("alice", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{CPU: new("2")}); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if e.workspace("alice", "backend").Annotations[idev1alpha1.AnnotationRestartRequestedAt] == "" {
		t.Error("the restart annotation was dropped")
	}

	e.do("alice", http.MethodPatch, "/api/workspaces/backend", UpdateWorkspaceRequest{Running: new(false)})
	if rec := e.do("alice", http.MethodPost, "/api/workspaces/backend/restart", nil); rec.Code != http.StatusConflict {
		t.Errorf("restart of a stopped workspace: status = %d", rec.Code)
	}
}

func TestDeleteWorkspace_FP5_F_09(t *testing.T) {
	for _, deleteData := range []bool{false, true} {
		t.Run(map[bool]string{false: "keep data", true: "delete data"}[deleteData], func(t *testing.T) {
			e, _ := newWorkspaceEnv(t)
			path := "/api/workspaces/leaving"
			if deleteData {
				path += "?deleteData=true"
			}
			if rec := e.do("alice", http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			ws := e.workspace("alice", "leaving") // the finalizer keeps it
			if ws.DeletionTimestamp == nil {
				t.Error("the workspace was not deleted")
			}
			if got := ws.Annotations[idev1alpha1.AnnotationDeleteData] == "true"; got != deleteData {
				t.Errorf("delete-data = %v, want %v", got, deleteData)
			}
		})
	}
}

func TestRetainedVolumes_FP5_F_09(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	got := decodeBody[[]VolumeResponse](t, e.do("eve", http.MethodGet, "/api/volumes", nil))
	if len(got) != 1 || got[0].Name != "old" || got[0].Size != "30Gi" || got[0].StorageClass != "grow" {
		t.Fatalf("volumes = %+v", got)
	}
	if got := decodeBody[[]VolumeResponse](t, e.do("alice", http.MethodGet, "/api/volumes", nil)); len(got) != 0 {
		t.Errorf("alice's live volumes are listed as retained: %+v", got)
	}
	// The volume of a live workspace is never deleted here (hard rule 8).
	if rec := e.do("alice", http.MethodDelete, "/api/volumes/backend", nil); rec.Code != http.StatusNotFound {
		t.Errorf("deleting a live volume: status = %d", rec.Code)
	}
	if _, err := e.store.HomeVolume(t.Context(), "alice", "backend"); err != nil {
		t.Error("the live volume is gone")
	}
	if rec := e.do("eve", http.MethodDelete, "/api/volumes/old", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if _, err := e.store.HomeVolume(t.Context(), "eve", "old"); !errors.Is(err, k8s.ErrNotFound) {
		t.Error("the retained volume still exists")
	}
}

func TestWorkspaceDetails_FP5_F_06(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	for name, want := range map[string]*bool{"backend": new(false), "api": new(true), "legacy": nil} {
		got := decodeBody[WorkspaceResponse](t, e.do("alice", http.MethodGet, "/api/workspaces/"+name, nil))
		if (got.StorageExpandable == nil) != (want == nil) || (want != nil && *got.StorageExpandable != *want) {
			t.Errorf("%s: storageExpandable = %v, want %v", name, got.StorageExpandable, want)
		}
	}
}

func TestDiagnostics_FP5_F_08(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	got := decodeBody[DiagnosticsResponse](t, e.do("alice", http.MethodGet, "/api/workspaces/backend/diagnostics", nil))
	reasons := make([]string, 0, len(got.Events))
	for _, ev := range got.Events {
		reasons = append(reasons, ev.Reason)
	}
	// Newest first; the events of backend-2 are not those of backend.
	if strings.Join(reasons, ",") != "Failed,Provisioning,VolumeAdopted" || got.Events[0].Count != 2 {
		t.Errorf("events = %+v", got.Events)
	}
	if len(got.Logs) != 2 || !got.Logs[0].Init || !strings.Contains(got.Logs[0].Error, "ErrImagePull") ||
		got.Logs[1].Container != "ide" || got.Logs[1].Log != "log of ws-backend-5d8f7c9b4-x2k9p/ide" {
		t.Errorf("logs = %+v", got.Logs)
	}
}

func TestYAML_FP5_F_11(t *testing.T) {
	e, _ := newWorkspaceEnv(t)
	got := decodeBody[[]YAMLDocument](t, e.do("alice", http.MethodGet, "/api/workspaces/backend/yaml", nil))
	kinds := make([]string, 0, len(got))
	for _, d := range got {
		kinds = append(kinds, d.Kind)
		if strings.Contains(d.YAML, "managedFields") {
			t.Errorf("%s has managed fields", d.Kind)
		}
	}
	if strings.Join(kinds, ",") != "Workspace,PersistentVolumeClaim,Pod" ||
		!strings.Contains(got[0].YAML, "kind: Workspace") || !strings.Contains(got[0].YAML, "phase: Running") {
		t.Errorf("documents = %+v", got)
	}
}

func TestEventMatcher_FP5_F_08(t *testing.T) {
	m := newEventMatcher("backend")
	for _, tt := range []struct {
		kind, name string
		want       bool
	}{
		{"Workspace", "backend", true},
		{"Workspace", "backend-2", false},
		{"PersistentVolumeClaim", "ws-backend-home", true},
		{"Deployment", "ws-backend", true},
		{"ReplicaSet", "ws-backend-5d8f7c9b4", true},
		{"ReplicaSet", "ws-backend-2-5d8f7c9b4", false},
		{"Pod", "ws-backend-5d8f7c9b4-x2k9p", true},
		{"Pod", "ws-backend-2-5d8f7c9b4-x2k9p", false},
		{"Pod", "ws-backend-2-5d8f7", false},
		{"Service", "ws-backend", false},
	} {
		if got := m.matches(corev1.ObjectReference{Kind: tt.kind, Name: tt.name}); got != tt.want {
			t.Errorf("%s/%s: %v, want %v", tt.kind, tt.name, got, tt.want)
		}
	}
}

func TestCheckGitRepo(t *testing.T) {
	for _, tt := range []struct {
		repo string
		ok   bool
	}{
		{"", true},
		{"https://github.com/org/repo.git", true},
		{"https://git.example.test:8443/a/b", true},
		{"http://github.com/org/repo.git", false},
		{"git@github.com:org/repo.git", false},
		{"https://user:token@github.com/org/repo.git", false},
		{"https://", false},
		{"https:opaque", false},
		{"https://x.test/" + strings.Repeat("a", maxGitRepoLength), false},
	} {
		if err := checkGitRepo(tt.repo); (err == nil) != tt.ok {
			t.Errorf("checkGitRepo(%q) = %v, want ok=%v", tt.repo, err, tt.ok)
		}
	}
}
