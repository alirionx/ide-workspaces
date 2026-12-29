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
	"net/netip"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlbuilder "sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

// namespaceGoneRequeue is how often a deleted user checks whether its namespace is gone; namespace
// deletion also triggers a reconcile through the watch.
const namespaceGoneRequeue = 10 * time.Second

// namespaceConflictRequeue is how often a user whose namespace name is taken by a foreign namespace
// checks again; the operator does not watch foreign namespaces.
const namespaceConflictRequeue = 5 * time.Minute

// managedByOperator reports whether the operator created a namespace (or another object).
func managedByOperator(obj client.Object) bool {
	return obj.GetLabels()[naming.LabelManagedBy] == naming.ManagedByOperator
}

// The API server's own Service; its EndpointSlices hold the API server addresses (FP3-F-06).
const (
	apiServerNamespace = "default"
	apiServerService   = "kubernetes"
)

// WorkspaceUserReconciler reconciles a WorkspaceUser into its namespace ws-<username> with labels,
// a LimitRange, a NetworkPolicy and the ResourceQuotas of its limits (FP2-F-01, FP3-F-06, FP9-F-04,
// ADR-0004), and guards its deletion (FP2-F-02).
type WorkspaceUserReconciler struct {
	client.Client
	// APIReader reads past the cache, which holds only namespaces the operator manages, to find a
	// foreign namespace of the user's name; optional (then Client is used).
	APIReader client.Reader
	// Defaults are the Helm values that PlatformSettings can override: default limits, blocked
	// networks and container defaults (FP9-F-18, ADR-0027).
	Defaults platform.Values
	// Network holds the settings of the NetworkPolicy; the reconciler adds the blocked networks and
	// the API server addresses, which it looks up on every reconcile.
	Network builder.NetworkPolicyInput
	// PullSecretNamespace holds the pull Secrets of image repositories, which are copied into the
	// user namespaces that need them (FP11-F-07); empty disables the copies.
	PullSecretNamespace string
	// GitCredentialNamespace holds the users' Git credential Secrets, which are copied into their
	// namespaces (FP13-F-05, ADR-0021); empty disables the copies.
	GitCredentialNamespace string
}

// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaceusers/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=platformsettings,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=resourcequotas,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=limitranges,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
//
// Reading EndpointSlices is granted by the chart in the namespace default only (a Role), not here.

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
	if apierrors.IsNotFound(err) && r.APIReader != nil {
		err = r.APIReader.Get(ctx, types.NamespacedName{Name: nsName}, ns)
	}
	switch {
	case err == nil && !managedByOperator(ns):
		// FP6-F-05: never take over a namespace somebody else created, nor delete it later.
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionNamespaceReady,
			metav1.ConditionFalse, idev1alpha1.ReasonNamespaceConflict,
			fmt.Sprintf("namespace %s exists and is not managed by ide-workspaces; delete or rename it, or choose another username", nsName))
		return ctrl.Result{RequeueAfter: namespaceConflictRequeue}, r.patchStatus(ctx, orig, user)
	case err == nil && !ns.DeletionTimestamp.IsZero():
		// A namespace of an earlier user with this name is still terminating.
		setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionNamespaceReady,
			metav1.ConditionFalse, idev1alpha1.ReasonNamespaceTerminating,
			fmt.Sprintf("namespace %s is still being deleted", nsName))
		return ctrl.Result{RequeueAfter: namespaceGoneRequeue}, r.patchStatus(ctx, orig, user)
	case err != nil && !apierrors.IsNotFound(err):
		return ctrl.Result{}, err
	}

	docker, err := r.usesDocker(ctx, nsName)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := apply(ctx, r.Client, builder.Namespace(user, docker)); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying namespace %s: %w", nsName, err)
	}
	settings, err := r.settings(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := apply(ctx, r.Client, builder.LimitRange(user, builder.LimitRangeOptions{
		DefaultCPU: settings.ContainerDefaults.CPU, DefaultMemory: settings.ContainerDefaults.Memory,
	})); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying LimitRange in %s: %w", nsName, err)
	}
	if err := r.reconcileQuotas(ctx, user, limits.For(user, settings.UserLimits)); err != nil {
		return ctrl.Result{}, err
	}
	network := r.Network
	network.BlockedCIDRs = settings.BlockedCIDRs
	addrs, err := r.apiServerAddrs(ctx)
	if err != nil {
		return ctrl.Result{}, err
	}
	network.APIServerAddrs = addrs
	if err := apply(ctx, r.Client, builder.NetworkPolicy(user, network)); err != nil {
		return ctrl.Result{}, fmt.Errorf("applying NetworkPolicy in %s: %w", nsName, err)
	}
	if err := r.reconcilePullSecrets(ctx, user); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.reconcileGitCredentials(ctx, user); err != nil {
		return ctrl.Result{}, err
	}

	user.Status.Namespace = nsName
	setCondition(&user.Status.Conditions, user.Generation, idev1alpha1.ConditionNamespaceReady,
		metav1.ConditionTrue, idev1alpha1.ReasonNamespaceReady, "")
	return ctrl.Result{}, r.patchStatus(ctx, orig, user)
}

// settings returns the Helm values with the changes made in the UI (FP9-F-18).
func (r *WorkspaceUserReconciler) settings(ctx context.Context) (platform.Values, error) {
	ps := &idev1alpha1.PlatformSettings{}
	if err := r.Get(ctx, types.NamespacedName{Name: idev1alpha1.PlatformSettingsName}, ps); apierrors.IsNotFound(err) {
		return r.Defaults, nil
	} else if err != nil {
		return platform.Values{}, fmt.Errorf("reading the PlatformSettings: %w", err)
	}
	values, err := r.Defaults.With(ps)
	if err != nil {
		return platform.Values{}, fmt.Errorf("PlatformSettings %s: %w", ps.Name, err)
	}
	return values, nil
}

// reconcileQuotas applies the ResourceQuotas of the user's limits and removes those without a limit
// (FP9-F-04). Lowering a quota never stops what runs (FP9-F-06).
func (r *WorkspaceUserReconciler) reconcileQuotas(ctx context.Context, user *idev1alpha1.WorkspaceUser, l idev1alpha1.UserLimits) error {
	for name, desired := range map[string]*corev1ac.ResourceQuotaApplyConfiguration{
		naming.LimitsQuotaName:  builder.LimitsQuota(user, l),
		naming.RunningQuotaName: builder.RunningQuota(user, l),
	} {
		if desired != nil {
			if err := apply(ctx, r.Client, desired); err != nil {
				return fmt.Errorf("applying ResourceQuota %s of %s: %w", name, user.Name, err)
			}
			continue
		}
		quota := &corev1.ResourceQuota{}
		err := r.Get(ctx, types.NamespacedName{Namespace: naming.Namespace(user.Name), Name: name}, quota)
		if apierrors.IsNotFound(err) || (err == nil && !managedByOperator(quota)) {
			continue
		}
		if err == nil {
			err = client.IgnoreNotFound(r.Delete(ctx, quota))
		}
		if err != nil {
			return fmt.Errorf("removing ResourceQuota %s of %s: %w", name, user.Name, err)
		}
	}
	return nil
}

// usesDocker reports whether a workspace of the namespace runs Docker; the namespace then enforces
// the Pod Security level privileged, which the Docker sidecar needs (FP12-F-03, ADR-0020). A
// workspace being deleted still counts until it is gone, so its pod is never refused midway.
func (r *WorkspaceUserReconciler) usesDocker(ctx context.Context, nsName string) (bool, error) {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.InNamespace(nsName)); err != nil {
		return false, fmt.Errorf("listing the workspaces in %s: %w", nsName, err)
	}
	for i := range list.Items {
		if list.Items[i].Spec.Docker != nil {
			return true, nil
		}
	}
	return false, nil
}

// apiServerAddrs returns the addresses of the Kubernetes API server from the EndpointSlices of the
// Service default/kubernetes, so workspaces cannot reach it even at a public address.
func (r *WorkspaceUserReconciler) apiServerAddrs(ctx context.Context) ([]netip.Addr, error) {
	list := &discoveryv1.EndpointSliceList{}
	if err := r.List(ctx, list, client.InNamespace(apiServerNamespace),
		client.MatchingLabels{discoveryv1.LabelServiceName: apiServerService}); err != nil {
		return nil, fmt.Errorf("listing the API server's EndpointSlices: %w", err)
	}
	var addrs []netip.Addr
	for _, slice := range list.Items {
		for _, ep := range slice.Endpoints {
			for _, a := range ep.Addresses {
				if addr, err := netip.ParseAddr(a); err == nil {
					addrs = append(addrs, addr)
				}
			}
		}
	}
	return addrs, nil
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
	if err == nil && managedByOperator(ns) {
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

// allUsers maps a change that concerns every user namespace, such as a new API server address, to
// all users.
func (r *WorkspaceUserReconciler) allUsers(ctx context.Context, _ client.Object) []reconcile.Request {
	users := &idev1alpha1.WorkspaceUserList{}
	if err := r.List(ctx, users); err != nil {
		log.FromContext(ctx).Error(err, "Listing users")
		return nil
	}
	out := make([]reconcile.Request, 0, len(users.Items))
	for i := range users.Items {
		out = append(out, reconcile.Request{Name: users.Items[i].Name})
	}
	return out
}

// usersOfTemplate maps a template to the users with a workspace of it, whose pull Secret copies
// may change (FP11-F-07).
func (r *WorkspaceUserReconciler) usersOfTemplate(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list); err != nil {
		log.FromContext(ctx).Error(err, "Listing workspaces")
		return nil
	}
	var out []reconcile.Request
	for i := range list.Items {
		if list.Items[i].Spec.Template != obj.GetName() {
			continue
		}
		if username, ok := naming.UsernameFromNamespace(list.Items[i].Namespace); ok {
			req := reconcile.Request{Name: username}
			if !slices.Contains(out, req) {
				out = append(out, req)
			}
		}
	}
	return out
}

// usersOfSecret maps a pull Secret in the pull-secret namespace to all users, a Git credential
// Secret to its user, and a copy of either to the user of its namespace.
func (r *WorkspaceUserReconciler) usersOfSecret(ctx context.Context, obj client.Object) []reconcile.Request {
	if r.PullSecretNamespace != "" && obj.GetNamespace() == r.PullSecretNamespace {
		return r.allUsers(ctx, obj)
	}
	if r.GitCredentialNamespace != "" && obj.GetNamespace() == r.GitCredentialNamespace {
		if username, ok := naming.UsernameFromGitCredentialSecret(obj.GetName()); ok {
			return []reconcile.Request{{Name: username}}
		}
		return nil
	}
	if managedByOperator(obj) &&
		(obj.GetLabels()[naming.LabelImageRepository] != "" || obj.GetName() == naming.GitCredentialCopyName) {
		return userFromNamespacedObject(ctx, obj)
	}
	return nil
}

// quotaChanged leaves out the updates of a quota's use, which come with every pod and volume.
var quotaChanged = predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
	before, ok := e.ObjectOld.(*corev1.ResourceQuota)
	after, ok2 := e.ObjectNew.(*corev1.ResourceQuota)
	return ok && ok2 && !equality.Semantic.DeepEqual(before.Spec, after.Spec)
}}

// SetupWithManager registers the reconciler. Workspaces, volumes and namespaces wake the user up,
// so a blocked deletion continues as soon as the namespace is empty; changed LimitRanges,
// ResourceQuotas and NetworkPolicies are repaired at once; changed PlatformSettings reach every
// user (FP9-F-19); a change of the API server's addresses updates every
// NetworkPolicy. Templates, image repositories, pull Secrets, their copies and the Deployments
// that reference them keep the copies in step (FP11-F-07); Deployments only count when created,
// deleted or changed in spec. Git credential Secrets and their copies keep those in step
// (FP13-F-05).
func (r *WorkspaceUserReconciler) SetupWithManager(mgr ctrl.Manager) error {
	apiServer := predicate.NewPredicateFuncs(func(obj client.Object) bool {
		return obj.GetNamespace() == apiServerNamespace &&
			obj.GetLabels()[discoveryv1.LabelServiceName] == apiServerService
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&idev1alpha1.WorkspaceUser{}).
		Watches(&idev1alpha1.Workspace{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&corev1.PersistentVolumeClaim{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(userFromNamespace)).
		Watches(&corev1.LimitRange{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject),
			ctrlbuilder.WithPredicates(managed)).
		Watches(&corev1.ResourceQuota{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject),
			ctrlbuilder.WithPredicates(managed, quotaChanged)).
		Watches(&idev1alpha1.PlatformSettings{}, handler.EnqueueRequestsFromMapFunc(r.allUsers)).
		Watches(&networkingv1.NetworkPolicy{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject),
			ctrlbuilder.WithPredicates(managed)).
		Watches(&discoveryv1.EndpointSlice{}, handler.EnqueueRequestsFromMapFunc(r.allUsers),
			ctrlbuilder.WithPredicates(apiServer)).
		Watches(&appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject),
			ctrlbuilder.WithPredicates(managed, predicate.GenerationChangedPredicate{})).
		Watches(&idev1alpha1.WorkspaceTemplate{}, handler.EnqueueRequestsFromMapFunc(r.usersOfTemplate)).
		Watches(&idev1alpha1.ImageRepository{}, handler.EnqueueRequestsFromMapFunc(r.allUsers)).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.usersOfSecret)).
		Named("workspaceuser").
		Complete(r)
}
