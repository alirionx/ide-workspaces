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

package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// ListTemplates returns all workspace templates from the cache.
func (s *Store) ListTemplates(ctx context.Context) ([]idev1alpha1.WorkspaceTemplate, error) {
	list := &idev1alpha1.WorkspaceTemplateList{}
	if err := s.Client.List(ctx, list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// GetTemplate returns a workspace template from the cache, or ErrNotFound.
func (s *Store) GetTemplate(ctx context.Context, name string) (*idev1alpha1.WorkspaceTemplate, error) {
	t := &idev1alpha1.WorkspaceTemplate{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: name}, t); err != nil {
		return nil, notFound(err)
	}
	return t, nil
}

// CreateTemplate creates a workspace template (FP8-F-07); it returns an AlreadyExists error when
// the name is taken.
func (s *Store) CreateTemplate(ctx context.Context, t *idev1alpha1.WorkspaceTemplate) error {
	return s.Client.Create(ctx, t, client.FieldOwner(FieldManager))
}

// UpdateTemplate writes a changed workspace template; a template changed in the meantime gives a
// Conflict error.
func (s *Store) UpdateTemplate(ctx context.Context, t *idev1alpha1.WorkspaceTemplate) error {
	return s.Client.Update(ctx, t, client.FieldOwner(FieldManager))
}

// DeleteTemplate deletes a workspace template.
func (s *Store) DeleteTemplate(ctx context.Context, t *idev1alpha1.WorkspaceTemplate) error {
	return client.IgnoreNotFound(s.Client.Delete(ctx, t))
}

// ListWorkspaces returns the workspaces of a user from the cache.
func (s *Store) ListWorkspaces(ctx context.Context, username string) ([]idev1alpha1.Workspace, error) {
	list := &idev1alpha1.WorkspaceList{}
	if err := s.Client.List(ctx, list, client.InNamespace(naming.Namespace(username))); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// ListAllWorkspaces returns the workspaces of all users from the cache, for admins (FP8-F-02).
// Workspaces outside user namespaces are left out: the operator never runs them.
func (s *Store) ListAllWorkspaces(ctx context.Context) ([]idev1alpha1.Workspace, error) {
	list := &idev1alpha1.WorkspaceList{}
	if err := s.Client.List(ctx, list); err != nil {
		return nil, err
	}
	out := list.Items[:0]
	for _, ws := range list.Items {
		if _, ok := naming.UsernameFromNamespace(ws.Namespace); ok {
			out = append(out, ws)
		}
	}
	return out, nil
}

// CreateWorkspace creates a workspace; it returns an AlreadyExists error when the name is taken,
// so an existing workspace is never changed by a create. With dryRun the API server validates and
// defaults the workspace without storing it, and ws holds the result.
func (s *Store) CreateWorkspace(ctx context.Context, ws *idev1alpha1.Workspace, dryRun bool) error {
	opts := []client.CreateOption{client.FieldOwner(FieldManager)}
	if dryRun {
		return s.Client.Create(ctx, ws, append(opts, client.DryRunAll)...)
	}
	if err := s.Client.Create(ctx, ws, opts...); err != nil {
		return err
	}
	// ApplyWorkspace repeats this when it fails here; the workspace exists either way.
	_ = s.adoptCreatedFields(ctx, ws)
	return nil
}

// adoptCreatedFields turns the web UI's ownership of the fields it set at creation into the
// ownership of its server-side apply (FP12-F-02). A create records them as an Update; a later
// apply that leaves a field out gives up only fields its Apply entry owns, so it could never
// remove, e.g., the Docker setting of a template switch or a cleared Git repository. It changes
// only the operation of the web UI's Update entry, and only while the web UI has no Apply entry
// yet: the state right after CreateWorkspace. The JSON patch tests the entry it changes, so a
// stale ws fails instead of changing another entry.
func (s *Store) adoptCreatedFields(ctx context.Context, ws *idev1alpha1.Workspace) error {
	update := -1
	for i, m := range ws.ManagedFields {
		if m.Manager != FieldManager || m.Subresource != "" {
			continue
		}
		if m.Operation == metav1.ManagedFieldsOperationApply {
			return nil
		}
		if m.Operation == metav1.ManagedFieldsOperationUpdate {
			update = i
		}
	}
	if update < 0 {
		return nil
	}
	type op struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	entry := fmt.Sprintf("/metadata/managedFields/%d", update)
	patch, err := json.Marshal([]op{
		{"test", entry + "/manager", FieldManager},
		{"test", entry + "/operation", metav1.ManagedFieldsOperationUpdate},
		{"replace", entry + "/operation", metav1.ManagedFieldsOperationApply},
	})
	if err != nil {
		return err
	}
	return s.Client.Patch(ctx, ws, client.RawPatch(types.JSONPatchType, patch), client.FieldOwner(FieldManager))
}

// ApplyWorkspace applies the web UI's part of a workspace with server-side apply (FP5-F-12): the
// whole spec and the annotations the web UI sets. Fields left out are given up, so callers always
// pass the complete desired state. With dryRun nothing is stored. It returns the result.
func (s *Store) ApplyWorkspace(ctx context.Context, ws *idev1alpha1.Workspace, dryRun bool) (*idev1alpha1.Workspace, error) {
	live := &idev1alpha1.Workspace{}
	if err := s.Client.Get(ctx, client.ObjectKeyFromObject(ws), live); err == nil {
		if err := s.adoptCreatedFields(ctx, live); err != nil {
			return nil, fmt.Errorf("taking over the fields set at creation: %w", err)
		}
	}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&ws.Spec)
	if err != nil {
		return nil, err
	}
	metadata := map[string]any{"name": ws.Name, "namespace": ws.Namespace}
	if len(ws.Annotations) > 0 {
		annotations := make(map[string]any, len(ws.Annotations))
		for k, v := range ws.Annotations {
			annotations[k] = v
		}
		metadata["annotations"] = annotations
	}
	u := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": idev1alpha1.GroupVersion.String(),
		"kind":       "Workspace",
		"metadata":   metadata,
		"spec":       spec,
	}}
	opts := []client.ApplyOption{client.FieldOwner(FieldManager), client.ForceOwnership}
	if dryRun {
		opts = append(opts, client.DryRunAll)
	}
	ac := client.ApplyConfigurationFromUnstructured(u)
	if err := s.Client.Apply(ctx, ac, opts...); err != nil {
		return nil, err
	}
	out := &idev1alpha1.Workspace{}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, out); err != nil {
		return nil, fmt.Errorf("reading the applied workspace: %w", err)
	}
	return out, nil
}

// DeleteWorkspace deletes a workspace; the operator removes its child resources and keeps or
// deletes the home volume (ADR-0005).
func (s *Store) DeleteWorkspace(ctx context.Context, ws *idev1alpha1.Workspace) error {
	return s.Client.Delete(ctx, ws, client.Preconditions{UID: &ws.UID})
}

// RetainedVolumes returns the retained home volumes of a user from the API server (ADR-0005).
func (s *Store) RetainedVolumes(ctx context.Context, username string) ([]corev1.PersistentVolumeClaim, error) {
	list := &corev1.PersistentVolumeClaimList{}
	if err := s.Client.List(ctx, list, client.InNamespace(naming.Namespace(username)), client.MatchingLabels{
		naming.LabelManagedBy: naming.ManagedByOperator, naming.LabelRetained: "true",
	}); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// HomeVolume returns the home volume of a user's workspace, retained or not, or ErrNotFound.
func (s *Store) HomeVolume(ctx context.Context, username, workspace string) (*corev1.PersistentVolumeClaim, error) {
	pvc := &corev1.PersistentVolumeClaim{}
	key := client.ObjectKey{Namespace: naming.Namespace(username), Name: naming.HomePVCName(workspace)}
	if err := s.Client.Get(ctx, key, pvc); err != nil {
		return nil, notFound(err)
	}
	return pvc, nil
}

// DeleteVolume deletes a home volume, but only the object read before (UID precondition). The
// caller checks that it is retained: this is the single deletion of a child resource by the web
// UI (hard rule 2, ADR-0005).
func (s *Store) DeleteVolume(ctx context.Context, pvc *corev1.PersistentVolumeClaim) error {
	return s.Client.Delete(ctx, pvc, client.Preconditions{UID: &pvc.UID, ResourceVersion: &pvc.ResourceVersion})
}

// VolumeExpandable reports whether the StorageClass of a volume allows expansion (FP5-F-06).
func (s *Store) VolumeExpandable(ctx context.Context, pvc *corev1.PersistentVolumeClaim) (bool, error) {
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName == "" {
		return false, nil
	}
	sc := &storagev1.StorageClass{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: *pvc.Spec.StorageClassName}, sc); err != nil {
		return false, notFound(err)
	}
	return sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion, nil
}

// WorkspacePods returns the pods of a workspace from the API server.
func (s *Store) WorkspacePods(ctx context.Context, username, workspace string) ([]corev1.Pod, error) {
	list := &corev1.PodList{}
	if err := s.Client.List(ctx, list, client.InNamespace(naming.Namespace(username)),
		client.MatchingLabels(naming.WorkspaceLabels(username, workspace))); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// NamespaceEvents returns the events of a user namespace from the API server; the caller picks
// those of one workspace.
func (s *Store) NamespaceEvents(ctx context.Context, username string) ([]corev1.Event, error) {
	list := &corev1.EventList{}
	if err := s.Client.List(ctx, list, client.InNamespace(naming.Namespace(username))); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// ContainerLog returns the last lines of a container's log.
func (s *Store) ContainerLog(ctx context.Context, pod *corev1.Pod, container string, tailLines, limitBytes int64) (string, error) {
	if s.Logs == nil {
		return "", fmt.Errorf("reading logs is not configured")
	}
	return s.Logs.ContainerLog(ctx, pod.Namespace, pod.Name, container, tailLines, limitBytes)
}

// LogReader reads container logs, which the controller-runtime client cannot.
type LogReader interface {
	ContainerLog(ctx context.Context, namespace, pod, container string, tailLines, limitBytes int64) (string, error)
}

// ClientsetLogs reads container logs through a Kubernetes clientset.
type ClientsetLogs struct {
	Clientset kubernetes.Interface
}

// ContainerLog implements LogReader.
func (c ClientsetLogs) ContainerLog(ctx context.Context, namespace, pod, container string, tailLines, limitBytes int64) (string, error) {
	req := c.Clientset.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container: container, TailLines: &tailLines, LimitBytes: &limitBytes,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = stream.Close() }()
	data, err := io.ReadAll(io.LimitReader(stream, limitBytes))
	return string(data), err
}
