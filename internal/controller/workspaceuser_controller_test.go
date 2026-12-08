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
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// TestUserNamespace_FP2_F_01 checks namespace, LimitRange, status and finalizer of a new user.
func TestUserNamespace_FP2_F_01(t *testing.T) {
	requireEnvtest(t)
	user := createUser(t, "nsuser")

	ns := &corev1.Namespace{}
	if err := get(ns, "", "ws-nsuser"); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		naming.LabelUser:                     "nsuser",
		naming.LabelManagedBy:                naming.ManagedByOperator,
		"pod-security.kubernetes.io/enforce": "restricted",
	} {
		if ns.Labels[key] != want {
			t.Errorf("namespace label %s = %q, want %q", key, ns.Labels[key], want)
		}
	}
	if err := get(&corev1.LimitRange{}, "ws-nsuser", naming.LimitRangeName); err != nil {
		t.Errorf("LimitRange: %v", err)
	}
	if !meta.IsStatusConditionTrue(user.Status.Conditions, idev1alpha1.ConditionNamespaceReady) {
		t.Errorf("NamespaceReady is not true: %+v", user.Status.Conditions)
	}
	if !slices.Contains(user.Finalizers, idev1alpha1.FinalizerCleanup) {
		t.Errorf("finalizer missing: %v", user.Finalizers)
	}
}

// TestUserDeletion_FP2_F_02 walks a user deletion: blocked by a workspace, then by its retained
// volume, then the namespace is deleted. envtest runs no namespace controller, so the test ends
// with the namespace terminating and the user still waiting for it.
func TestUserDeletion_FP2_F_02(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	user := createUser(t, "deluser")
	ws := newWorkspace("deluser", "app", "none")
	create(t, ws)
	eventually(t, "workspace volume", func() error {
		return get(&corev1.PersistentVolumeClaim{}, "ws-deluser", naming.HomePVCName("app"))
	})

	if err := k8s.Delete(ctx, user); err != nil {
		t.Fatal(err)
	}
	waitBlocked := func(reason string) {
		t.Helper()
		eventually(t, "DeletionBlocked "+reason, func() error {
			if err := get(user, "", "deluser"); err != nil {
				return err
			}
			c := meta.FindStatusCondition(user.Status.Conditions, idev1alpha1.ConditionDeletionBlocked)
			if c == nil || c.Status != metav1.ConditionTrue || c.Reason != reason {
				return fmt.Errorf("condition is %+v", c)
			}
			return nil
		})
	}
	waitBlocked(idev1alpha1.ReasonWorkspacesExist)

	if err := k8s.Delete(ctx, ws); err != nil {
		t.Fatal(err)
	}
	waitBlocked(idev1alpha1.ReasonRetainedVolumesExist)

	// The retained volume is deleted by hand (in the UI later). envtest has no controller that
	// removes the pvc-protection finalizer, so the test drops it.
	pvc := &corev1.PersistentVolumeClaim{}
	if err := get(pvc, "ws-deluser", naming.HomePVCName("app")); err != nil {
		t.Fatal(err)
	}
	if err := k8s.Delete(ctx, pvc); err != nil {
		t.Fatal(err)
	}
	removeFinalizers(t, pvc)

	waitBlocked(idev1alpha1.ReasonNamespaceDeleting)
	ns := &corev1.Namespace{}
	if err := get(ns, "", "ws-deluser"); err != nil {
		t.Fatal(err)
	}
	if ns.DeletionTimestamp.IsZero() {
		t.Fatal("the namespace was not deleted")
	}
	if !slices.Contains(user.Finalizers, idev1alpha1.FinalizerCleanup) {
		t.Fatal("the finalizer was removed before the namespace was gone")
	}
}

func removeFinalizers(t *testing.T, obj client.Object) {
	t.Helper()
	eventually(t, "removing finalizers", func() error {
		if err := get(obj, obj.GetNamespace(), obj.GetName()); err != nil {
			return client.IgnoreNotFound(err)
		}
		obj.SetFinalizers(nil)
		return k8s.Update(context.Background(), obj)
	})
}

// TestForeignNamespace checks that the operator never takes over a namespace somebody else
// created under a user namespace's name, runs no workspace in it and never deletes it (FP6-F-05).
func TestForeignNamespace(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	create(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ws-foreign", Labels: map[string]string{"team": "x"}}})
	user := newUser("foreign")
	create(t, user)
	eventually(t, "NamespaceConflict", func() error {
		if err := get(user, "", "foreign"); err != nil {
			return err
		}
		c := meta.FindStatusCondition(user.Status.Conditions, idev1alpha1.ConditionNamespaceReady)
		if c == nil || c.Status != metav1.ConditionFalse || c.Reason != idev1alpha1.ReasonNamespaceConflict {
			return fmt.Errorf("NamespaceReady is %+v", c)
		}
		return nil
	})
	ns := &corev1.Namespace{}
	if err := get(ns, "", "ws-foreign"); err != nil {
		t.Fatal(err)
	}
	if _, ok := ns.Labels[naming.LabelManagedBy]; ok || ns.Labels["team"] != "x" {
		t.Errorf("the foreign namespace was changed: labels %v", ns.Labels)
	}
	if err := get(&corev1.LimitRange{}, "ws-foreign", naming.LimitRangeName); err == nil {
		t.Error("a LimitRange was created in the foreign namespace")
	}

	ws := newWorkspace("foreign", "app", "none")
	create(t, ws)
	waitCondition(t, ws, idev1alpha1.ConditionOwnerActive, metav1.ConditionFalse, idev1alpha1.ReasonNamespaceConflict)
	if _, err := deploymentOf(ws); err == nil {
		t.Error("a Deployment was created in the foreign namespace")
	}
	if err := get(&corev1.PersistentVolumeClaim{}, "ws-foreign", naming.HomePVCName("app")); err == nil {
		t.Error("a home volume was created in the foreign namespace")
	}
	if err := k8s.Delete(ctx, ws); err != nil {
		t.Fatal(err)
	}

	// Deleting the user leaves the foreign namespace alone.
	if err := k8s.Delete(ctx, user); err != nil {
		t.Fatal(err)
	}
	eventually(t, "user gone", func() error {
		if err := get(user, "", "foreign"); client.IgnoreNotFound(err) != nil || err == nil {
			return fmt.Errorf("user still exists (%v)", err)
		}
		return nil
	})
	if err := get(ns, "", "ws-foreign"); err != nil || !ns.DeletionTimestamp.IsZero() {
		t.Errorf("the foreign namespace was deleted: %v", err)
	}
}
