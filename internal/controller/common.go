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

// Package controller holds the reconcilers of the operator: WorkspaceUser into the user namespace,
// Workspace into home volume, Deployment and Service (FP-2). Child resources come from the pure
// builders in internal/builder and are applied with server-side apply.
package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// managed passes only objects the operator manages; the operator's cache already holds only those,
// the predicate keeps the reconcilers correct with any cache.
var managed = predicate.NewPredicateFuncs(func(obj client.Object) bool {
	return obj.GetLabels()[naming.LabelManagedBy] == naming.ManagedByOperator
})

// apply applies an apply configuration with the operator's field manager, taking over fields that
// another manager changed by hand (drift is repaired, ADR-0004).
func apply(ctx context.Context, c client.Client, obj runtime.ApplyConfiguration) error {
	return c.Apply(ctx, obj, client.FieldOwner(builder.FieldManager), client.ForceOwnership)
}

// setCondition sets a condition on a status condition list.
func setCondition(conditions *[]metav1.Condition, generation int64, conditionType string,
	status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               conditionType,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: generation,
	})
}

// boolStatus converts a bool into a condition status.
func boolStatus(b bool) metav1.ConditionStatus {
	if b {
		return metav1.ConditionTrue
	}
	return metav1.ConditionFalse
}

// setFinalizer adds or removes the cleanup finalizer with an optimistic-lock merge patch, so the
// operator needs only patch rights on its custom resources.
func setFinalizer(ctx context.Context, c client.Client, obj client.Object, present bool) error {
	orig, ok := obj.DeepCopyObject().(client.Object)
	if !ok {
		return nil
	}
	var changed bool
	if present {
		changed = controllerutil.AddFinalizer(obj, idev1alpha1.FinalizerCleanup)
	} else {
		changed = controllerutil.RemoveFinalizer(obj, idev1alpha1.FinalizerCleanup)
	}
	if !changed {
		return nil
	}
	return c.Patch(ctx, obj, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}))
}
