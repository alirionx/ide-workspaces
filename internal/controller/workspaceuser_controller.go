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
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// namespaceGoneRequeue is how often a deleted user checks whether its namespace is gone; namespace
// deletion also triggers a reconcile through the watch.
const namespaceGoneRequeue = 10 * time.Second

// WorkspaceUserReconciler reconciles a WorkspaceUser into its namespace ws-<username> with labels
// and a LimitRange (FP2-F-01, ADR-0004), and guards its deletion (FP2-F-02).
type WorkspaceUserReconciler struct {
	client.Client
	LimitRange builder.LimitRangeOptions
}

// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=limitranges,verbs=get;list;watch;create;update;patch;delete

// Reconcile brings a user's namespace to the desired state.
func (r *WorkspaceUserReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	user := &idev1alpha1.WorkspaceUser{}
	if err := r.Get(ctx, req.NamespacedName, user); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !user.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, user)
	}

	if err := setFinalizer(ctx, r.Client, user, true); err != nil {
		return ctrl.Result{}, err
	}

	orig := user.DeepCopy()
	nsName := naming.Namespace(user.Name)
	ns := &corev1.Namespace{}
	err := r.Get(ctx, types.NamespacedName{Name: nsName}, ns)
	switch {
	case err == nil && !ns.DeletionTimestamp.IsZero():
		// A namespace of an earlier user with this name is still terminating.
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionNamespaceReady,
			metav1.ConditionFalse, idev1alpha1.ReasonNamespaceTerminating,
			fmt.Sprintf("namespace %s is still being deleted", nsName))
		return ctrl.Result{RequeueAfter: namespaceGoneRequeue}, r.patchStatus(ctx, orig, user)
	case err != nil && !apierrors.IsNotFound(err):
		return ctrl.Result{}, err
	}

	if err := apply(ctx, r.Client, builder.Namespace(user)); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying namespace %s: %w", nsName, err)
	}
	if err := apply(ctx, r.Client, builder.LimitRange(user, r.LimitRange)); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying LimitRange in %s: %w", nsName, err)
	}

	user.Status.Namespace = nsName
	setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionNamespaceReady,
		metav1.ConditionTrue, idev1alpha1.ReasonNamespaceReady, "")
	return ctrl.Result{}, r.patchStatus(ctx, orig, user)
}

// reconcileDelete keeps the user while workspaces or retained volumes exist; afterwards it deletes
// the namespace and, once it is gone, removes the finalizer (FP2-F-02, ADR-0004).
func (r *WorkspaceUserReconciler) reconcileDelete(ctx context.Context, user *idev1alpha1.WorkspaceUser) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(user, idev1alpha1.FinalizerCleanup) {
		return ctrl.Result{}, nil
	}
	orig := user.DeepCopy()
	nsName := naming.Namespace(user.Name)

	workspaces := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, workspaces, client.InNamespace(nsName)); err != nil {
		return ctrl.Result{}, err
	}
	volumes := &corev1.PersistentVolumeClaimList{}
	if err := r.List(ctx, volumes, client.InNamespace(nsName),
		client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator}); err != nil {
		return ctrl.Result{}, err
	}
	if n := len(workspaces.Items); n > 0 {
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionDeletionBlocked,
			metav1.ConditionTrue, idev1alpha1.ReasonWorkspacesExist,
			fmt.Sprintf("the user still has %d workspace(s); delete them first", n))
		return ctrl.Result{}, r.patchStatus(ctx, orig, user)
	}
	if n := len(volumes.Items); n > 0 {
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionDeletionBlocked,
			metav1.ConditionTrue, idev1alpha1.ReasonRetainedVolumesExist,
			fmt.Sprintf("the user still has %d retained home volume(s); delete them first", n))
		return ctrl.Result{}, r.patchStatus(ctx, orig, user)
	}

	ns := &corev1.Namespace{}
	err := r.Get(ctx, types.NamespacedName{Name: nsName}, ns)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if err == nil {
		if ns.DeletionTimestamp.IsZero() {
			log.FromContext(ctx).Info("Deleting user namespace", "namespace", nsName)
			if err := r.Delete(ctx, ns); client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, err
			}
		}
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionDeletionBlocked,
			metav1.ConditionTrue, idev1alpha1.ReasonNamespaceDeleting,
			fmt.Sprintf("waiting for namespace %s to be deleted", nsName))
		return ctrl.Result{RequeueAfter: namespaceGoneRequeue}, r.patchStatus(ctx, orig, user)
	}

	return ctrl.Result{}, setFinalizer(ctx, r.Client, user, false)
}

// patchStatus writes the status when it changed.
func (r *WorkspaceUserReconciler) patchStatus(ctx context.Context, orig, user *idev1alpha1.WorkspaceUser) error {
	if equality.Semantic.DeepEqual(orig.Status, user.Status) {
		return nil
	}
	return r.Status().Patch(ctx, user, client.MergeFrom(orig))
}

// userFromNamespacedObject maps objects in a user namespace to their user.
func userFromNamespacedObject(_ context.Context, obj client.Object) []reconcile.Request {
	if username, ok := naming.UsernameFromNamespace(obj.GetNamespace()); ok {
		return []reconcile.Request{{Name: username}}
	}
	return nil
}

// userFromNamespace maps a user namespace to its user.
func userFromNamespace(_ context.Context, obj client.Object) []reconcile.Request {
	if username, ok := naming.UsernameFromNamespace(obj.GetName()); ok {
		return []reconcile.Request{{Name: username}}
	}
	return nil
}

// SetupWithManager registers the reconciler. Workspaces, volumes and namespaces wake the user up,
// so a blocked deletion continues as soon as the namespace is empty.
func (r *WorkspaceUserReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&idev1alpha1.WorkspaceUser{}).
		Watches(&idev1alpha1.Workspace{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&corev1.PersistentVolumeClaim{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(userFromNamespace)).
		Named("workspaceuser").
		Complete(r)
}
