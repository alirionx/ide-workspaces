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

package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

func getWorkspace(t *testing.T, ws *idev1alpha1.Workspace) {
	t.Helper()
	if err := get(ws, ws.Namespace, ws.Name); err != nil {
		t.Fatal(err)
	}
}

// waitCondition waits until the workspace has the condition with status and reason.
func waitCondition(t *testing.T, ws *idev1alpha1.Workspace, conditionType string, status metav1.ConditionStatus, reason string) {
	t.Helper()
	eventually(t, fmt.Sprintf("%s=%s (%s)", conditionType, status, reason), func() error {
		if err := get(ws, ws.Namespace, ws.Name); err != nil {
			return err
		}
		c := meta.FindStatusCondition(ws.Status.Conditions, conditionType)
		if c == nil || c.Status != status || c.Reason != reason {
			return fmt.Errorf("condition is %+v", c)
		}
		return nil
	})
}

func waitPhase(t *testing.T, ws *idev1alpha1.Workspace, phase idev1alpha1.WorkspacePhase) {
	t.Helper()
	eventually(t, "phase "+string(phase), func() error {
		if err := get(ws, ws.Namespace, ws.Name); err != nil {
			return err
		}
		if ws.Status.Phase != phase {
			return fmt.Errorf("phase is %q", ws.Status.Phase)
		}
		return nil
	})
}

func deploymentOf(ws *idev1alpha1.Workspace) (*appsv1.Deployment, error) {
	d := &appsv1.Deployment{}
	return d, get(d, ws.Namespace, naming.DeploymentName(ws.Name))
}

func waitReplicas(t *testing.T, ws *idev1alpha1.Workspace, want int32) *appsv1.Deployment {
	t.Helper()
	var d *appsv1.Deployment
	eventually(t, fmt.Sprintf("Deployment replicas %d", want), func() error {
		var err error
		if d, err = deploymentOf(ws); err != nil {
			return err
		}
		if *d.Spec.Replicas != want {
			return fmt.Errorf("replicas = %d", *d.Spec.Replicas)
		}
		return nil
	})
	return d
}

// markDeploymentReady plays the Deployment controller, which envtest does not run.
func markDeploymentReady(t *testing.T, ws *idev1alpha1.Workspace, replicas int32) {
	t.Helper()
	eventually(t, "Deployment status", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		d.Status = appsv1.DeploymentStatus{
			ObservedGeneration: d.Generation, Replicas: replicas, ReadyReplicas: replicas,
			UpdatedReplicas: replicas, AvailableReplicas: replicas,
		}
		return k8s.Status().Update(context.Background(), d)
	})
}

func update(t *testing.T, obj client.Object, mutate func()) {
	t.Helper()
	eventually(t, "updating "+obj.GetName(), func() error {
		if err := get(obj, obj.GetNamespace(), obj.GetName()); err != nil {
			return err
		}
		mutate()
		return k8s.Update(context.Background(), obj)
	})
}

// TestWorkspaceLifecycle_FP2_F_04 covers children, status, start and stop, restart and templates
// (FP2-F-04, FP2-F-06 to FP2-F-09).
func TestWorkspaceLifecycle_FP2_F_04(t *testing.T) {
	requireEnvtest(t)
	createUser(t, "life")
	tmpl := newTemplate("life-tmpl", "img:1")
	create(t, tmpl)
	ws := newWorkspace("life", "backend", "life-tmpl")
	create(t, ws)

	waitCondition(t, ws, idev1alpha1.ConditionOwnerActive, metav1.ConditionTrue, idev1alpha1.ReasonOwnerActive)
	waitCondition(t, ws, idev1alpha1.ConditionTemplateFound, metav1.ConditionTrue, idev1alpha1.ReasonTemplateFound)
	waitCondition(t, ws, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse, idev1alpha1.ReasonVolumePending)
	if !slices.Contains(ws.Finalizers, idev1alpha1.FinalizerCleanup) {
		t.Errorf("finalizer missing: %v", ws.Finalizers)
	}
	if ws.Status.UpdateAvailable {
		t.Error("updateAvailable is true for the template's own image")
	}

	pvc := &corev1.PersistentVolumeClaim{}
	if err := get(pvc, ws.Namespace, naming.HomePVCName(ws.Name)); err != nil {
		t.Fatal(err)
	}
	if got := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; got.Cmp(resource.MustParse("10Gi")) != 0 {
		t.Errorf("PVC size %s, want 10Gi", got.String())
	}
	if len(pvc.OwnerReferences) != 0 {
		t.Errorf("the PVC must not have owner references (ADR-0005): %v", pvc.OwnerReferences)
	}
	if err := get(&corev1.Service{}, ws.Namespace, naming.ServiceName(ws.Name)); err != nil {
		t.Errorf("Service: %v", err)
	}
	d := waitReplicas(t, ws, 1)
	env := d.Spec.Template.Spec.Containers[0].Env
	if !slices.Contains(env, corev1.EnvVar{Name: "TZ", Value: "Europe/Berlin"}) {
		t.Errorf("template env missing: %v", env)
	}

	// FP2-F-09: phase follows the Deployment.
	markDeploymentReady(t, ws, 1)
	waitPhase(t, ws, idev1alpha1.PhaseRunning)
	waitCondition(t, ws, idev1alpha1.ConditionPodReady, metav1.ConditionTrue, idev1alpha1.ReasonPodReady)
	if ws.Status.ObservedGeneration != ws.Generation {
		t.Errorf("observedGeneration %d, generation %d", ws.Status.ObservedGeneration, ws.Generation)
	}

	// FP2-F-08: stop, then start.
	update(t, ws, func() { ws.Spec.Running = false })
	waitReplicas(t, ws, 0)
	waitPhase(t, ws, idev1alpha1.PhaseStopping)
	markDeploymentReady(t, ws, 0)
	waitPhase(t, ws, idev1alpha1.PhaseStopped)
	update(t, ws, func() { ws.Spec.Running = true })
	waitReplicas(t, ws, 1)

	// FP2-F-08: restart through the annotation.
	update(t, ws, func() {
		ws.Annotations = map[string]string{idev1alpha1.AnnotationRestartRequestedAt: "2026-12-04T12:00:00Z"}
	})
	eventually(t, "restart annotation in the pod template", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		if d.Spec.Template.Annotations[idev1alpha1.AnnotationRestartRequestedAt] != "2026-12-04T12:00:00Z" {
			return fmt.Errorf("pod template annotations %v", d.Spec.Template.Annotations)
		}
		return nil
	})

	// FP2-F-07: a new template image makes an update available.
	update(t, tmpl, func() { tmpl.Spec.Image = "img:2" })
	eventually(t, "updateAvailable", func() error {
		getWorkspace(t, ws)
		if !ws.Status.UpdateAvailable {
			return fmt.Errorf("updateAvailable is false")
		}
		return nil
	})

	// FP2-F-06: a deleted template leaves the workspace and its environment alone.
	if err := k8s.Delete(context.Background(), tmpl); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, ws, idev1alpha1.ConditionTemplateFound, metav1.ConditionFalse, idev1alpha1.ReasonTemplateNotFound)
	consistently(t, "environment kept without template", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		if !slices.Contains(d.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: "TZ", Value: "Europe/Berlin"}) ||
			*d.Spec.Replicas != 1 {
			return fmt.Errorf("Deployment changed: replicas %d, env %v", *d.Spec.Replicas, d.Spec.Template.Spec.Containers[0].Env)
		}
		return nil
	})
}

// TestDisabledOwner_FP2_F_03 stops the workspaces of a disabled owner without touching
// spec.running, and restores them when the owner is enabled again (ADR-0007).
func TestDisabledOwner_FP2_F_03(t *testing.T) {
	requireEnvtest(t)
	user := createUser(t, "disabled")
	ws := newWorkspace("disabled", "app", "none")
	create(t, ws)
	waitReplicas(t, ws, 1)

	update(t, user, func() { user.Spec.Disabled = true })
	waitReplicas(t, ws, 0)
	waitCondition(t, ws, idev1alpha1.ConditionOwnerActive, metav1.ConditionFalse, idev1alpha1.ReasonOwnerDisabled)
	waitPhase(t, ws, idev1alpha1.PhaseStopped)
	if !ws.Spec.Running {
		t.Fatal("spec.running was changed")
	}

	update(t, user, func() { user.Spec.Disabled = false })
	waitReplicas(t, ws, 1)
	waitCondition(t, ws, idev1alpha1.ConditionOwnerActive, metav1.ConditionTrue, idev1alpha1.ReasonOwnerActive)
}

// TestOwnerMismatch_FP2_F_05 fails a workspace whose owner does not match the namespace.
func TestOwnerMismatch_FP2_F_05(t *testing.T) {
	requireEnvtest(t)
	createUser(t, "mismatch")
	createUser(t, "other")
	ws := newWorkspace("other", "foreign", "none")
	ws.Namespace = "ws-mismatch"
	create(t, ws)

	waitCondition(t, ws, idev1alpha1.ConditionOwnerActive, metav1.ConditionFalse, idev1alpha1.ReasonOwnerMismatch)
	waitPhase(t, ws, idev1alpha1.PhaseFailed)
	if _, err := deploymentOf(ws); !apierrors.IsNotFound(err) {
		t.Fatalf("a Deployment was created for a mismatched owner: %v", err)
	}
}

// TestFailingContainer_FP2_F_09 fails a workspace as soon as its container crash-loops, and
// recovers once the pod runs (ADR-0018). envtest runs no kubelet, so the test plays it.
func TestFailingContainer_FP2_F_09(t *testing.T) {
	requireEnvtest(t)
	createUser(t, "crash")
	ws := newWorkspace("crash", "plain", "none")
	create(t, ws)
	d := waitReplicas(t, ws, 1)
	// Let the reconciles of the creation settle, so only the pod's status can trigger the next one.
	// Without a Deployment controller in envtest, the phase stays Pending.
	waitPhase(t, ws, idev1alpha1.PhasePending)
	consistently(t, "phase Pending", func() error {
		if err := get(ws, ws.Namespace, ws.Name); err != nil {
			return err
		}
		if ws.Status.Phase != idev1alpha1.PhasePending {
			return fmt.Errorf("phase %s", ws.Status.Phase)
		}
		return nil
	})

	pod := &corev1.Pod{
		Name: "plain-pod", Namespace: ws.Namespace, Labels: d.Spec.Template.Labels,
		Spec: d.Spec.Template.Spec,
	}
	create(t, pod)
	pod.Status = corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{crashed("ide", corev1.ContainerStateTerminated{
		ExitCode: 128, Reason: "StartError", Message: `exec: "code-server": executable file not found in $PATH`,
	})}}
	if err := k8s.Status().Update(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, ws, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonContainerFailing)
	waitPhase(t, ws, idev1alpha1.PhaseFailed)
	if c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionPodReady); !strings.Contains(c.Message, "code-server") {
		t.Errorf("PodReady message %q lacks the kubelet's message", c.Message)
	}

	eventually(t, "pod running", func() error {
		if err := get(pod, pod.Namespace, pod.Name); err != nil {
			return err
		}
		pod.Status = corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "ide", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}}
		return k8s.Status().Update(context.Background(), pod)
	})
	markDeploymentReady(t, ws, 1)
	waitPhase(t, ws, idev1alpha1.PhaseRunning)
}

// TestRetainAndAdopt_FP2_F_11 covers ADR-0005: retain on delete, conflict, adopt, delete-data.
func TestRetainAndAdopt_FP2_F_11(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	createUser(t, "retain")
	ws := newWorkspace("retain", "data", "none")
	create(t, ws)
	waitReplicas(t, ws, 1)

	// Delete without delete-data: the volume stays, labelled as retained.
	if err := k8s.Delete(ctx, ws); err != nil {
		t.Fatal(err)
	}
	eventually(t, "workspace gone", func() error {
		if err := get(&idev1alpha1.Workspace{}, ws.Namespace, ws.Name); !apierrors.IsNotFound(err) {
			return fmt.Errorf("still there: %v", err)
		}
		return nil
	})
	pvc := &corev1.PersistentVolumeClaim{}
	if err := get(pvc, "ws-retain", naming.HomePVCName("data")); err != nil {
		t.Fatalf("retained PVC: %v", err)
	}
	if pvc.Labels[naming.LabelRetained] != "true" || pvc.Annotations[naming.AnnotationRetainedAt] != "2026-12-04T12:00:00Z" {
		t.Fatalf("PVC not marked as retained: labels %v, annotations %v", pvc.Labels, pvc.Annotations)
	}

	// A new workspace of the same name conflicts until it adopts the volume.
	again := newWorkspace("retain", "data", "none")
	create(t, again)
	waitCondition(t, again, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse, idev1alpha1.ReasonVolumeConflict)
	waitPhase(t, again, idev1alpha1.PhaseFailed)
	// envtest runs no garbage collector, so the Deployment of the deleted workspace may still exist;
	// it must not belong to the new one.
	if d, err := deploymentOf(again); err == nil && ownedBy(d, again) {
		t.Fatal("a Deployment was created despite the conflict")
	}

	update(t, again, func() { again.Annotations = map[string]string{idev1alpha1.AnnotationAdoptVolume: "true"} })
	eventually(t, "Deployment of the adopting workspace", func() error {
		d, err := deploymentOf(again)
		if err != nil {
			return err
		}
		if !ownedBy(d, again) {
			return fmt.Errorf("owner references %v", d.OwnerReferences)
		}
		return nil
	})
	if err := get(pvc, "ws-retain", naming.HomePVCName("data")); err != nil {
		t.Fatal(err)
	}
	if _, ok := pvc.Labels[naming.LabelRetained]; ok {
		t.Fatalf("adopted PVC still labelled as retained: %v", pvc.Labels)
	}

	// Delete with delete-data: the volume goes.
	update(t, again, func() { again.Annotations[idev1alpha1.AnnotationDeleteData] = "true" })
	if err := k8s.Delete(ctx, again); err != nil {
		t.Fatal(err)
	}
	eventually(t, "PVC deleted", func() error {
		err := get(pvc, "ws-retain", naming.HomePVCName("data"))
		if apierrors.IsNotFound(err) || (err == nil && !pvc.DeletionTimestamp.IsZero()) {
			return nil
		}
		return fmt.Errorf("PVC not deleted: %v", err)
	})
}

// TestConflictNeverDeletesRetainedVolume makes sure that deleting a workspace in conflict, even with
// delete-data, never removes the retained volume it never adopted (hard rule 8).
func TestConflictNeverDeletesRetainedVolume(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	createUser(t, "keep")
	first := newWorkspace("keep", "data", "none")
	create(t, first)
	waitReplicas(t, first, 1)
	if err := k8s.Delete(ctx, first); err != nil {
		t.Fatal(err)
	}
	eventually(t, "first workspace gone", func() error {
		if err := get(&idev1alpha1.Workspace{}, "ws-keep", "data"); !apierrors.IsNotFound(err) {
			return fmt.Errorf("still there: %v", err)
		}
		return nil
	})

	second := newWorkspace("keep", "data", "none")
	second.Annotations = map[string]string{idev1alpha1.AnnotationDeleteData: "true"}
	create(t, second)
	waitCondition(t, second, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse, idev1alpha1.ReasonVolumeConflict)
	if err := k8s.Delete(ctx, second); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second workspace gone", func() error {
		if err := get(&idev1alpha1.Workspace{}, "ws-keep", "data"); !apierrors.IsNotFound(err) {
			return fmt.Errorf("still there: %v", err)
		}
		return nil
	})
	pvc := &corev1.PersistentVolumeClaim{}
	if err := get(pvc, "ws-keep", naming.HomePVCName("data")); err != nil || !pvc.DeletionTimestamp.IsZero() {
		t.Fatalf("the retained volume was deleted: %v", err)
	}
}

// TestStorageGrowth_FP2_F_10 grows the home volume when the StorageClass allows it and reports
// ExpansionNotSupported otherwise.
func TestStorageGrowth_FP2_F_10(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	sc := &storagev1.StorageClass{
		Name:                 testStorageClass,
		Provisioner:          "example.org/test",
		AllowVolumeExpansion: new(false),
	}
	if err := k8s.Create(ctx, sc); err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}
	createUser(t, "grow")
	ws := newWorkspace("grow", "data", "none")
	create(t, ws)
	waitReplicas(t, ws, 1)

	update(t, ws, func() { ws.Spec.Storage = resource.MustParse("20Gi") })
	waitCondition(t, ws, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse, idev1alpha1.ReasonExpansionNotSupported)
	pvc := &corev1.PersistentVolumeClaim{}
	if err := get(pvc, "ws-grow", naming.HomePVCName("data")); err != nil {
		t.Fatal(err)
	}
	if got := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; got.Cmp(resource.MustParse("10Gi")) != 0 {
		t.Fatalf("PVC size %s, want 10Gi", got.String())
	}
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != testStorageClass {
		t.Fatalf("PVC StorageClass %v, want %s", pvc.Spec.StorageClassName, testStorageClass)
	}
}

// ownedBy reports whether obj has a controller owner reference to the workspace.
func ownedBy(obj client.Object, ws *idev1alpha1.Workspace) bool {
	ref := metav1.GetControllerOf(obj)
	return ref != nil && ref.UID == ws.UID
}
