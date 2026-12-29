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
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// valueTrue is the value of the boolean annotations and of the retained label.
const valueTrue = "true"

// templateIndex indexes workspaces by spec.template, so template changes reach their workspaces.
const templateIndex = "spec.template"

// WorkspaceReconciler reconciles a Workspace into its home volume, Deployment, Service and
// HTTPRoute (FP2-F-03 to FP2-F-12, FP3-F-02).
type WorkspaceReconciler struct {
	client.Client
	Recorder events.EventRecorder
	// Gateway the workspace routes attach to, and the base domain of their hosts.
	Gateway wsbuilder.GatewayOptions
	// StorageClassName of new home volumes; empty uses the cluster default.
	StorageClassName string
	// PullSecretNamespace holds the pull Secrets of image repositories (FP11-F-07); empty
	// disables them.
	PullSecretNamespace string
	// DockerImage is the image of the Docker sidecar (FP12-F-04); empty refuses workspaces with
	// Docker.
	DockerImage string
	// TunResource is the extended resource of a device plugin for /dev/net/tun, which the Docker
	// sidecar requests (FP12-F-03, ADR-0020); empty refuses workspaces with Docker.
	TunResource corev1.ResourceName
	// Now returns the current time; tests may replace it.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaces,verbs=get;list;watch;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaces/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspaces/finalizers,verbs=update
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspacetemplates,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=storage.k8s.io,resources=storageclasses,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile brings a workspace's child resources and status to the desired state.
func (r *WorkspaceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ws := &idev1alpha1.Workspace{}
	if err := r.Get(ctx, req.NamespacedName, ws); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !ws.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.reconcileDelete(ctx, ws)
	}
	if err := setFinalizer(ctx, r.Client, ws, true); err != nil {
		return ctrl.Result{}, err
	}

	orig := ws.DeepCopy()
	ws.Status.ObservedGeneration = ws.Generation
	err := r.reconcileWorkspace(ctx, ws)
	if statusErr := r.patchStatus(ctx, orig, ws); err == nil {
		err = statusErr
	}
	if _, ok := errors.AsType[limitError](err); ok {
		// Nothing tells the operator when another volume makes room (FP9-F-07).
		return ctrl.Result{RequeueAfter: limitRetry}, nil
	}
	return ctrl.Result{}, err
}

// limitRetry is the time between two attempts to create a home volume a quota refused.
const limitRetry = 30 * time.Second

// limitError is a home volume a quota refused; the status already explains it.
type limitError struct{ msg string }

func (e limitError) Error() string { return e.msg }

// quotaRefusal returns the limit behind an error of the Kubernetes API in plain words (FP9-F-07).
func quotaRefusal(err error) (string, bool) {
	if !apierrors.IsForbidden(err) {
		return "", false
	}
	return limits.FromQuota(err.Error())
}

func (r *WorkspaceReconciler) reconcileWorkspace(ctx context.Context, ws *idev1alpha1.Workspace) error {
	// FP2-F-05: the owner must match the namespace; nothing is created otherwise.
	if username, _ := naming.UsernameFromNamespace(ws.Namespace); username != ws.Spec.Owner {
		r.fail(ws, idev1alpha1.ConditionOwnerActive, idev1alpha1.ReasonOwnerMismatch,
			fmt.Sprintf("spec.owner %q does not match namespace %s (expected %s)",
				ws.Spec.Owner, ws.Namespace, naming.Namespace(ws.Spec.Owner)))
		return nil
	}

	// FP6-F-05: workspaces run only in namespaces the operator manages, never in a foreign
	// namespace that happens to carry a user namespace's name. The user reconciler creates the
	// namespace; until then, retry with backoff.
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: ws.Namespace}, ns); client.IgnoreNotFound(err) != nil {
		return err
	} else if err != nil || !managedByOperator(ns) {
		r.fail(ws, idev1alpha1.ConditionOwnerActive, idev1alpha1.ReasonNamespaceConflict,
			fmt.Sprintf("namespace %s is not managed by ide-workspaces", ws.Namespace))
		return fmt.Errorf("namespace %s is not managed by ide-workspaces", ws.Namespace)
	}

	ws.Status.Host = naming.WorkspaceHost(ws.Spec.Owner, ws.Name, r.Gateway.BaseDomain)
	ws.Status.URL = naming.WorkspaceURL(ws.Spec.Owner, ws.Name, r.Gateway.BaseDomain)

	ownerActive, err := r.checkOwner(ctx, ws)
	if err != nil {
		return err
	}
	tmpl, err := r.resolveTemplate(ctx, ws)
	if err != nil {
		return err
	}
	_, ok, err := r.reconcileVolume(ctx, ws)
	if err != nil || !ok {
		return err
	}
	if !r.dockerReady(ws, ns) || !restored(ws) {
		return nil
	}
	if free, err := r.volumeFree(ctx, ws, ownerActive); err != nil || !free {
		return err
	}

	if err := apply(ctx, r.Client, wsbuilder.Deployment(ws, wsbuilder.DeploymentInput{
		BaseDomain: r.Gateway.BaseDomain, OwnerActive: ownerActive, Env: tmpl.env, PullSecrets: tmpl.pullSecrets,
		DockerImage: r.DockerImage, TunResource: r.TunResource,
	})); err != nil {
		return fmt.Errorf("applying Deployment: %w", err)
	}
	if err := apply(ctx, r.Client, wsbuilder.Service(ws)); err != nil {
		return fmt.Errorf("applying Service: %w", err)
	}
	if err := r.reconcileRoute(ctx, ws); err != nil {
		return err
	}

	deploy := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: naming.DeploymentName(ws.Name)}, deploy); err != nil {
		return client.IgnoreNotFound(err)
	}
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(ws.Namespace),
		client.MatchingLabels{naming.LabelWorkspace: ws.Name}); err != nil {
		return fmt.Errorf("listing pods: %w", err)
	}
	r.deriveStatus(ws, wsbuilder.Replicas(ws, ownerActive), deploy, pods.Items)
	return nil
}

// reconcileRoute applies the HTTPRoutes of the workspace host (FP3-F-02) and of the port hosts
// (FP10-F-02) and sets RouteReady from their status: true when both are ready, otherwise the state
// of the first one that is not.
func (r *WorkspaceReconciler) reconcileRoute(ctx context.Context, ws *idev1alpha1.Workspace) error {
	if err := apply(ctx, r.Client, wsbuilder.HTTPRoute(ws, r.Gateway)); err != nil {
		return fmt.Errorf("applying HTTPRoute: %w", err)
	}
	if err := apply(ctx, r.Client, wsbuilder.PortsHTTPRoute(ws, r.Gateway)); err != nil {
		return fmt.Errorf("applying HTTPRoute of the port hosts: %w", err)
	}
	var ready bool
	var reason, message string
	for _, name := range []string{naming.HTTPRouteName(ws.Name), naming.PortsRouteName(ws.Name)} {
		route := &gatewayv1.HTTPRoute{}
		if err := r.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: name}, route); err != nil {
			return client.IgnoreNotFound(err)
		}
		if ready, reason, message = routeReady(route, r.Gateway); !ready {
			break
		}
	}
	setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionRouteReady, boolStatus(ready), reason, message)
	return nil
}

// routeReady evaluates the status the Gateway wrote for a route: ready when the current generation
// is accepted and its backend resolved.
func routeReady(route *gatewayv1.HTTPRoute, gw wsbuilder.GatewayOptions) (ready bool, reason, message string) {
	for _, parent := range route.Status.Parents {
		ref := parent.ParentRef
		if string(ref.Name) != gw.Name || ref.Namespace == nil || string(*ref.Namespace) != gw.Namespace {
			continue
		}
		accepted := meta.FindStatusCondition(parent.Conditions, string(gatewayv1.RouteConditionAccepted))
		resolved := meta.FindStatusCondition(parent.Conditions, string(gatewayv1.RouteConditionResolvedRefs))
		switch {
		case accepted == nil || accepted.ObservedGeneration < route.Generation:
			// The Gateway has not processed the current generation yet.
		case accepted.Status != metav1.ConditionTrue:
			return false, idev1alpha1.ReasonRouteNotAccepted,
				fmt.Sprintf("the Gateway does not accept the route (%s): %s", accepted.Reason, accepted.Message)
		case resolved != nil && resolved.Status != metav1.ConditionTrue:
			return false, idev1alpha1.ReasonRouteNotAccepted,
				fmt.Sprintf("the route's backend is not resolved (%s): %s", resolved.Reason, resolved.Message)
		default:
			return true, idev1alpha1.ReasonRouteAccepted, ""
		}
	}
	return false, idev1alpha1.ReasonRoutePending, "the Gateway has not processed the route yet"
}

// checkOwner sets OwnerActive and reports whether the workspace may run (ADR-0007, FP2-F-03).
func (r *WorkspaceReconciler) checkOwner(ctx context.Context, ws *idev1alpha1.Workspace) (bool, error) {
	owner := &idev1alpha1.WorkspaceUser{}
	err := r.Get(ctx, types.NamespacedName{Name: ws.Spec.Owner}, owner)
	switch {
	case apierrors.IsNotFound(err):
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionOwnerActive, metav1.ConditionFalse,
			idev1alpha1.ReasonOwnerNotFound, fmt.Sprintf("WorkspaceUser %q does not exist; the workspace stays stopped", ws.Spec.Owner))
		return false, nil
	case err != nil:
		return false, err
	case owner.Spec.Disabled:
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionOwnerActive, metav1.ConditionFalse,
			idev1alpha1.ReasonOwnerDisabled, fmt.Sprintf("user %q is disabled; the workspace stays stopped", ws.Spec.Owner))
		return false, nil
	}
	setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionOwnerActive, metav1.ConditionTrue,
		idev1alpha1.ReasonOwnerActive, "")
	return true, nil
}

// templateInput is what a workspace's Deployment takes from its template.
type templateInput struct {
	env         []corev1.EnvVar
	pullSecrets []string
}

// resolveTemplate sets TemplateFound and updateAvailable and returns the container environment
// and the image pull Secrets: the template's, or, while the template is missing, those of the
// existing Deployment, so a deleted template restarts nothing (FP2-F-06, FP2-F-07, FP11-F-07).
func (r *WorkspaceReconciler) resolveTemplate(ctx context.Context, ws *idev1alpha1.Workspace) (templateInput, error) {
	tmpl := &idev1alpha1.WorkspaceTemplate{}
	err := r.Get(ctx, types.NamespacedName{Name: ws.Spec.Template}, tmpl)
	if err == nil {
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionTemplateFound, metav1.ConditionTrue,
			idev1alpha1.ReasonTemplateFound, "")
		ws.Status.UpdateAvailable = tmpl.Spec.Image != ws.Spec.Image || !sameDocker(tmpl.Spec.Docker, ws.Spec.Docker)
		in := templateInput{env: make([]corev1.EnvVar, 0, len(tmpl.Spec.Env))}
		for _, e := range tmpl.Spec.Env {
			in.env = append(in.env, corev1.EnvVar{Name: e.Name, Value: e.Value})
		}
		in.pullSecrets, err = r.pullSecrets(ctx, ws, tmpl.Spec.ImageRepository)
		return in, err
	}
	if !apierrors.IsNotFound(err) {
		return templateInput{}, err
	}

	setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionTemplateFound, metav1.ConditionFalse,
		idev1alpha1.ReasonTemplateNotFound,
		fmt.Sprintf("WorkspaceTemplate %q does not exist; the workspace keeps running its image", ws.Spec.Template))
	ws.Status.UpdateAvailable = false

	deploy := &appsv1.Deployment{}
	err = r.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: naming.DeploymentName(ws.Name)}, deploy)
	if err != nil {
		return templateInput{}, client.IgnoreNotFound(err)
	}
	in := templateInput{}
	for _, ref := range deploy.Spec.Template.Spec.ImagePullSecrets {
		in.pullSecrets = append(in.pullSecrets, ref.Name)
	}
	for _, c := range deploy.Spec.Template.Spec.Containers {
		if c.Name == wsbuilder.ContainerName {
			in.env = c.Env
		}
	}
	return in, nil
}

// sameDocker reports whether a template's and a workspace's Docker settings match (FP12-F-02).
func sameDocker(a, b *idev1alpha1.DockerSpec) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.CPU.Cmp(b.CPU) == 0 && a.Memory.Cmp(b.Memory) == 0
}

// dockerReady reports whether the Deployment of a workspace may be applied as far as Docker is
// concerned (FP12-F-03, ADR-0020). A workspace with Docker needs the sidecar image and a namespace
// that enforces the Pod Security level privileged, which the user reconciler sets once it sees the
// workspace; until then the Deployment is not touched, and the namespace's change reconciles the
// workspace again. Otherwise the ReplicaSet would be refused and back off.
func (r *WorkspaceReconciler) dockerReady(ws *idev1alpha1.Workspace, ns *corev1.Namespace) bool {
	if ws.Spec.Docker == nil {
		return true
	}
	if r.DockerImage == "" {
		r.fail(ws, idev1alpha1.ConditionPodReady, idev1alpha1.ReasonDockerUnavailable,
			"the workspace has Docker, but the operator has no Docker sidecar image (flag --docker-image, chart value operator.dockerImage)")
		return false
	}
	if r.TunResource == "" {
		r.fail(ws, idev1alpha1.ConditionPodReady, idev1alpha1.ReasonDockerUnavailable,
			"the workspace has Docker, but the operator has no device resource for /dev/net/tun (flag --docker-tun-resource, chart value operator.dockerTunResource)")
		return false
	}
	if level := wsbuilder.PodSecurityEnforced(ns.Labels); level != wsbuilder.PodSecurityPrivileged {
		ws.Status.Phase = idev1alpha1.PhasePending
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionPodReady, metav1.ConditionFalse,
			idev1alpha1.ReasonWaitingForPodSecurity,
			fmt.Sprintf("waiting for namespace %s to allow the Docker sidecar (Pod Security level %q, needs %q)",
				ws.Namespace, level, wsbuilder.PodSecurityPrivileged))
		return false
	}
	return true
}

// restored reports whether the home volume of a workspace created from a backup is filled. Until
// then there is no Deployment, so no workspace ever starts with a partial home (FP14-F-10); the
// backup reconciler runs the restore and writes status.restore.
func restored(ws *idev1alpha1.Workspace) bool {
	if ws.Spec.RestoreFrom == nil {
		return true
	}
	reason, message := idev1alpha1.ReasonRestoring, "the home volume is being restored from the backup "+ws.Spec.RestoreFrom.Backup
	ws.Status.Phase = idev1alpha1.PhaseRestoring
	if st := ws.Status.Restore; st != nil {
		switch st.Phase {
		case idev1alpha1.RestoreCompleted:
			return true
		case idev1alpha1.RestoreFailed:
			ws.Status.Phase = idev1alpha1.PhaseFailed
			reason, message = idev1alpha1.ReasonRestoreFailed, "the restore failed: "+st.Message+
				"; delete the workspace with its data and create it again"
		}
	}
	setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, reason, message)
	return false
}

// volumeFree holds back the start of a stopped workspace while a backup Job that began before
// reads its home volume, as a ReadWriteOnce volume may be on another node (FP14-F-06). A running
// workspace is never held: its backup Job runs on its node. The Job's end wakes the workspace up.
func (r *WorkspaceReconciler) volumeFree(ctx context.Context, ws *idev1alpha1.Workspace, ownerActive bool) (bool, error) {
	if wsbuilder.Replicas(ws, ownerActive) == 0 {
		return true, nil
	}
	jobs := &batchv1.JobList{}
	if err := r.List(ctx, jobs, client.InNamespace(ws.Namespace),
		client.MatchingLabels{naming.LabelBackupWorkspace: ws.Name}); err != nil {
		return false, fmt.Errorf("listing backup Jobs: %w", err)
	}
	if !slices.ContainsFunc(jobs.Items, func(j batchv1.Job) bool {
		return j.Spec.Template.Spec.Affinity == nil && jobCondition(&j, batchv1.JobComplete) == nil && jobCondition(&j, batchv1.JobFailed) == nil
	}) {
		return true, nil
	}
	deploy := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: naming.DeploymentName(ws.Name)}, deploy)
	if client.IgnoreNotFound(err) != nil {
		return false, err
	}
	if err == nil && (deploy.Spec.Replicas == nil || *deploy.Spec.Replicas > 0) {
		return true, nil
	}
	ws.Status.Phase = idev1alpha1.PhasePending
	setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionPodReady, metav1.ConditionFalse,
		idev1alpha1.ReasonWaitingForBackup, "the workspace starts as soon as its running backup is finished")
	return false, nil
}

// pullSecrets returns the image pull Secrets of a workspace whose template names an image
// repository with pull credentials, and applies the copy before the Deployment refers to it
// (FP11-F-07). The user reconciler keeps the copies in step afterwards and removes unused ones.
func (r *WorkspaceReconciler) pullSecrets(ctx context.Context, ws *idev1alpha1.Workspace, repo string) ([]string, error) {
	src, err := lookupPullSource(ctx, r.Client, r.PullSecretNamespace, repo)
	if err != nil || !src.referenced {
		return nil, err
	}
	if src.secret != nil {
		if err := syncPullSecretCopy(ctx, r.Client, ws.Spec.Owner, repo, src); err != nil {
			return nil, err
		}
	}
	return []string{naming.PullSecretCopyName(repo)}, nil
}

// reconcileVolume applies the home volume and sets VolumeReady (FP2-F-10, FP2-F-11, ADR-0005). It
// returns false when the workspace must not go on, e.g. on a volume conflict.
func (r *WorkspaceReconciler) reconcileVolume(ctx context.Context, ws *idev1alpha1.Workspace) (*corev1.PersistentVolumeClaim, bool, error) {
	key := types.NamespacedName{Namespace: ws.Namespace, Name: naming.HomePVCName(ws.Name)}
	existing := &corev1.PersistentVolumeClaim{}
	err := r.Get(ctx, key, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return nil, false, err
	}
	found := err == nil

	if found && existing.Labels[naming.LabelRetained] == valueTrue {
		if ws.Annotations[idev1alpha1.AnnotationAdoptVolume] != valueTrue {
			r.fail(ws, idev1alpha1.ConditionVolumeReady, idev1alpha1.ReasonVolumeConflict,
				fmt.Sprintf("a retained home volume %s exists; reuse it with the annotation %s: \"true\" or delete it",
					key.Name, idev1alpha1.AnnotationAdoptVolume))
			return nil, false, nil
		}
		if err := r.adoptVolume(ctx, existing); err != nil {
			return nil, false, err
		}
		r.Recorder.Eventf(ws, existing, corev1.EventTypeNormal, "VolumeAdopted", "Adopt",
			"Reusing the retained home volume %s", key.Name)
	}

	size := ws.Spec.Storage
	reason, message := idev1alpha1.ReasonVolumeBound, ""
	if found {
		current := existing.Spec.Resources.Requests[corev1.ResourceStorage]
		switch cmp := size.Cmp(current); {
		case cmp < 0:
			size = current // never shrink, e.g. an adopted larger volume
		case cmp > 0:
			expandable, err := r.expandable(ctx, existing)
			if err != nil {
				return nil, false, err
			}
			if !expandable {
				reason = idev1alpha1.ReasonExpansionNotSupported
				message = fmt.Sprintf("the StorageClass of %s does not allow volume expansion; it stays at %s",
					key.Name, current.String())
				size = current
			}
		}
	}

	if err := apply(ctx, r.Client, wsbuilder.HomePVC(ws, r.StorageClassName, size)); err != nil {
		why, refused := quotaRefusal(err)
		switch {
		case !refused:
			return nil, false, fmt.Errorf("applying home volume: %w", err)
		case !found:
			r.fail(ws, idev1alpha1.ConditionVolumeReady, idev1alpha1.ReasonLimitExceeded, "the home volume cannot be created: "+why)
			return nil, false, limitError{why}
		}
		// The volume keeps its size, and the workspace goes on with it.
		reason, message = idev1alpha1.ReasonLimitExceeded, "the home volume cannot grow: "+why
	}
	pvc := &corev1.PersistentVolumeClaim{}
	if err := r.Get(ctx, key, pvc); err != nil {
		return nil, false, client.IgnoreNotFound(err)
	}

	switch {
	case reason == idev1alpha1.ReasonExpansionNotSupported, reason == idev1alpha1.ReasonLimitExceeded:
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse, reason, message)
	case pvc.Status.Phase != corev1.ClaimBound:
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionVolumeReady, metav1.ConditionFalse,
			idev1alpha1.ReasonVolumePending, "the home volume is not bound yet (it may wait for the first start)")
	case resizing(pvc):
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionVolumeReady, metav1.ConditionTrue,
			idev1alpha1.ReasonResizing, "the home volume is being expanded")
	default:
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionVolumeReady, metav1.ConditionTrue,
			idev1alpha1.ReasonVolumeBound, "")
	}
	return pvc, true, nil
}

// resizing reports whether a bound volume has not reached its requested size yet.
func resizing(pvc *corev1.PersistentVolumeClaim) bool {
	requested := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	capacity, ok := pvc.Status.Capacity[corev1.ResourceStorage]
	return ok && capacity.Cmp(requested) < 0
}

// expandable reports whether the StorageClass of a volume allows expansion.
func (r *WorkspaceReconciler) expandable(ctx context.Context, pvc *corev1.PersistentVolumeClaim) (bool, error) {
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName == "" {
		return false, nil
	}
	sc := &storagev1.StorageClass{}
	if err := r.Get(ctx, types.NamespacedName{Name: *pvc.Spec.StorageClassName}, sc); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion, nil
}

// adoptVolume removes the retained marks from a volume a new workspace takes over (ADR-0005).
func (r *WorkspaceReconciler) adoptVolume(ctx context.Context, pvc *corev1.PersistentVolumeClaim) error {
	patch := client.MergeFrom(pvc.DeepCopy())
	delete(pvc.Labels, naming.LabelRetained)
	delete(pvc.Annotations, naming.AnnotationRetainedAt)
	return r.Patch(ctx, pvc, patch)
}

// reconcileDelete handles the cleanup finalizer (FP2-F-11, ADR-0005): the home volume is deleted
// only with delete-data, otherwise kept and labelled as retained. A volume that is already
// retained (a conflict this workspace never adopted) is never touched. Deployment, Service and
// route go with their owner reference.
func (r *WorkspaceReconciler) reconcileDelete(ctx context.Context, ws *idev1alpha1.Workspace) error {
	if !controllerutil.ContainsFinalizer(ws, idev1alpha1.FinalizerCleanup) {
		return nil
	}
	pvc := &corev1.PersistentVolumeClaim{}
	err := r.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: naming.HomePVCName(ws.Name)}, pvc)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && pvc.Labels[naming.LabelRetained] != valueTrue && pvc.DeletionTimestamp.IsZero() {
		logger := log.FromContext(ctx)
		if ws.Annotations[idev1alpha1.AnnotationDeleteData] == valueTrue {
			logger.Info("Deleting home volume (delete-data)", "pvc", pvc.Name)
			if err := r.Delete(ctx, pvc); client.IgnoreNotFound(err) != nil {
				return err
			}
		} else {
			logger.Info("Retaining home volume", "pvc", pvc.Name)
			patch := client.MergeFrom(pvc.DeepCopy())
			if pvc.Labels == nil {
				pvc.Labels = map[string]string{}
			}
			if pvc.Annotations == nil {
				pvc.Annotations = map[string]string{}
			}
			pvc.Labels[naming.LabelRetained] = valueTrue
			pvc.Annotations[naming.AnnotationRetainedAt] = r.now().UTC().Format(time.RFC3339)
			if err := r.Patch(ctx, pvc, patch); err != nil {
				return err
			}
		}
	}
	return setFinalizer(ctx, r.Client, ws, false)
}

// deriveStatus sets phase and PodReady from the Deployment and its pods (FP2-F-09, ADR-0018).
func (r *WorkspaceReconciler) deriveStatus(ws *idev1alpha1.Workspace, desired int32, deploy *appsv1.Deployment, pods []corev1.Pod) {
	ready := deploy.Status.ReadyReplicas > 0 && deploy.Status.ObservedGeneration >= deploy.Generation &&
		deploy.Status.UpdatedReplicas >= desired
	setPodReady := func(status bool, reason, message string) {
		setCondition(&ws.Status.Conditions, ws.Generation, idev1alpha1.ConditionPodReady, boolStatus(status), reason, message)
	}

	switch {
	case desired == 0 && deploy.Status.Replicas > 0:
		ws.Status.Phase = idev1alpha1.PhaseStopping
		setPodReady(false, idev1alpha1.ReasonPodStopped, "the workspace is stopping")
	case desired == 0:
		ws.Status.Phase = idev1alpha1.PhaseStopped
		setPodReady(false, idev1alpha1.ReasonPodStopped, "the workspace is stopped")
	case ready:
		ws.Status.Phase = idev1alpha1.PhaseRunning
		setPodReady(true, idev1alpha1.ReasonPodReady, "")
	case podFailure(pods) != nil:
		f := podFailure(pods)
		ws.Status.Phase = idev1alpha1.PhaseFailed
		setPodReady(false, f.reason, f.message)
	case replicaFailure(deploy) != "":
		ws.Status.Phase = idev1alpha1.PhaseFailed
		if why, ok := limits.FromQuota(replicaFailure(deploy)); ok {
			// FP9-F-07: with kubectl, two starts at once, or a pod replaced after a limit was lowered.
			setPodReady(false, idev1alpha1.ReasonLimitExceeded, "the workspace cannot start: "+why+
				". Once there is room it starts by itself after a while; a restart tries at once")
			return
		}
		setPodReady(false, idev1alpha1.ReasonPodCreationFailed,
			"the pod cannot be created: "+detail(replicaFailure(deploy), "FailedCreate"))
	case progressDeadlineExceeded(deploy):
		ws.Status.Phase = idev1alpha1.PhaseFailed
		setPodReady(false, idev1alpha1.ReasonProgressDeadline,
			"the pod did not become ready in time; check the pod's events (e.g. image pull errors)")
	case deploy.Status.ObservedGeneration == 0:
		ws.Status.Phase = idev1alpha1.PhasePending
		setPodReady(false, idev1alpha1.ReasonPodStarting, "the workspace is being created")
	case unschedulable(pods) != "":
		ws.Status.Phase = idev1alpha1.PhaseStarting
		setPodReady(false, idev1alpha1.ReasonPodStarting,
			"the workspace is waiting for a node: "+detail(unschedulable(pods), "Unschedulable")+r.tunHint(ws, pods))
	default:
		ws.Status.Phase = idev1alpha1.PhaseStarting
		setPodReady(false, idev1alpha1.ReasonPodStarting, "the workspace is starting")
	}
}

// unschedulable returns the scheduler's message for a pod no node can take yet, such as one that
// requests more CPU or memory than is free, or a device resource no node offers. The workspace
// keeps starting, as the cluster may still free or add nodes; its progress deadline ends the wait.
func unschedulable(pods []corev1.Pod) string {
	for i := range pods {
		if pods[i].DeletionTimestamp != nil {
			continue
		}
		for _, c := range pods[i].Status.Conditions {
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse &&
				c.Reason == corev1.PodReasonUnschedulable {
				return c.Message
			}
		}
	}
	return ""
}

// tunHint points to the device plugin when the scheduler names the /dev/net/tun resource of a
// workspace with Docker (FP12-F-03, ADR-0020).
func (r *WorkspaceReconciler) tunHint(ws *idev1alpha1.Workspace, pods []corev1.Pod) string {
	if ws.Spec.Docker == nil || r.TunResource == "" ||
		!strings.Contains(unschedulable(pods), string(r.TunResource)) {
		return ""
	}
	return fmt.Sprintf("; Docker needs a device plugin that offers %s for /dev/net/tun on the nodes "+
		"(chart value tunDevicePlugin.enabled, install guide)", r.TunResource)
}

// failure is why a workspace's pod cannot start.
type failure struct{ reason, message string }

// maxDetail caps the kubelet's message in the condition.
const maxDetail = 300

// podFailure reports a container that will not start without a change: it crash-loops, its image
// cannot be pulled, or its configuration is invalid. Such a workspace fails at once instead of
// after the Deployment's progress deadline of 10 minutes (ADR-0018). Pods being deleted are
// skipped, so a rollout that replaces a failing pod is not reported.
func podFailure(pods []corev1.Pod) *failure {
	for i := range pods {
		if pods[i].DeletionTimestamp != nil {
			continue
		}
		statuses := slices.Concat(pods[i].Status.InitContainerStatuses, pods[i].Status.ContainerStatuses)
		for _, s := range statuses {
			if f := containerFailure(s); f != nil {
				return f
			}
		}
	}
	return nil
}

func containerFailure(s corev1.ContainerStatus) *failure {
	w := s.State.Waiting
	if w == nil {
		return nil
	}
	switch w.Reason {
	case "ImagePullBackOff", "ErrImageNeverPull", "InvalidImageName":
		return &failure{idev1alpha1.ReasonImagePullFailed,
			fmt.Sprintf("the image %s cannot be pulled: %s", s.Image, detail(w.Message, w.Reason))}
	case "CreateContainerConfigError":
		return &failure{idev1alpha1.ReasonContainerFailing,
			fmt.Sprintf("the container %s cannot be created: %s", s.Name, detail(w.Message, w.Reason))}
	case "CrashLoopBackOff":
		why := "it keeps exiting"
		if t := s.LastTerminationState.Terminated; t != nil {
			why = fmt.Sprintf("it exited with code %d (%s)", t.ExitCode, t.Reason)
			if t.Message != "" {
				why = detail(t.Message, t.Reason)
			}
		}
		message := fmt.Sprintf("the container %s keeps failing: %s", s.Name, why)
		switch s.Name {
		case wsbuilder.ContainerName:
			message += "; the image must build on ide-workspaces-devbox-base, which runs code-server"
		case wsbuilder.DockerContainerName:
			message += "; Docker needs nodes with Kubernetes v1.36 or later and user namespaces (install guide)"
		}
		return &failure{idev1alpha1.ReasonContainerFailing, message}
	}
	return nil
}

// detail returns the kubelet's message, shortened, or the reason when there is none.
func detail(message, reason string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return reason
	}
	if len(message) > maxDetail {
		return message[:maxDetail] + "…"
	}
	return message
}

// replicaFailure returns the message of the Deployment's ReplicaFailure condition: its ReplicaSet
// cannot create the pod, e.g. because an admission check refuses it; empty otherwise.
func replicaFailure(deploy *appsv1.Deployment) string {
	for _, c := range deploy.Status.Conditions {
		if c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue {
			if c.Message == "" {
				return c.Reason
			}
			return c.Message
		}
	}
	return ""
}

func progressDeadlineExceeded(deploy *appsv1.Deployment) bool {
	for _, c := range deploy.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse &&
			c.Reason == "ProgressDeadlineExceeded" {
			return true
		}
	}
	return false
}

// fail sets phase Failed and a False condition with reason and message.
func (r *WorkspaceReconciler) fail(ws *idev1alpha1.Workspace, conditionType, reason, message string) {
	ws.Status.Phase = idev1alpha1.PhaseFailed
	setCondition(&ws.Status.Conditions, ws.Generation, conditionType, metav1.ConditionFalse, reason, message)
	r.Recorder.Eventf(ws, nil, corev1.EventTypeWarning, reason, "Reconcile", message)
}

func (r *WorkspaceReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// patchStatus writes the status when it changed.
func (r *WorkspaceReconciler) patchStatus(ctx context.Context, orig, ws *idev1alpha1.Workspace) error {
	if equality.Semantic.DeepEqual(orig.Status, ws.Status) {
		return nil
	}
	return r.Status().Patch(ctx, ws, client.MergeFrom(orig))
}

// SetupWithManager registers the reconciler with its watches: owned Deployments, Services and routes, home
// volumes (no owner reference, ADR-0005), templates (by index), owners (by namespace) and image
// repositories (by their templates).
func (r *WorkspaceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &idev1alpha1.Workspace{}, templateIndex,
		func(obj client.Object) []string { return []string{obj.(*idev1alpha1.Workspace).Spec.Template} }); err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&idev1alpha1.Workspace{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&gatewayv1.HTTPRoute{}).
		Watches(&corev1.PersistentVolumeClaim{}, handler.EnqueueRequestsFromMapFunc(workspaceFromLabel),
			builder.WithPredicates(managed)).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(workspaceFromLabel),
			builder.WithPredicates(managed)).
		Watches(&batchv1.Job{}, handler.EnqueueRequestsFromMapFunc(workspaceFromBackupJob),
			builder.WithPredicates(managed)).
		Watches(&idev1alpha1.WorkspaceTemplate{}, handler.EnqueueRequestsFromMapFunc(r.workspacesOfTemplate)).
		Watches(&idev1alpha1.WorkspaceUser{}, handler.EnqueueRequestsFromMapFunc(r.workspacesOfUser)).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(r.workspacesOfNamespace),
			builder.WithPredicates(managed)).
		Watches(&idev1alpha1.ImageRepository{}, handler.EnqueueRequestsFromMapFunc(r.workspacesOfRepository)).
		Named("workspace").
		Complete(r)
}

// workspaceFromLabel maps a home volume or a pod to its workspace.
func workspaceFromLabel(_ context.Context, obj client.Object) []reconcile.Request {
	name := obj.GetLabels()[naming.LabelWorkspace]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{Namespace: obj.GetNamespace(), Name: name}}
}

// workspaceFromBackupJob maps a backup Job to the workspace whose home volume it uses (FP14-F-06).
func workspaceFromBackupJob(_ context.Context, obj client.Object) []reconcile.Request {
	name := obj.GetLabels()[naming.LabelBackupWorkspace]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{Namespace: obj.GetNamespace(), Name: name}}
}

func (r *WorkspaceReconciler) workspacesOfTemplate(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.MatchingFields{templateIndex: obj.GetName()}); err != nil {
		log.FromContext(ctx).Error(err, "Listing workspaces of template", "template", obj.GetName())
		return nil
	}
	return requests(list)
}

// workspacesOfRepository maps an image repository to the workspaces of the templates that name it,
// whose image pull Secrets follow its pull credentials (FP11-F-07).
func (r *WorkspaceReconciler) workspacesOfRepository(ctx context.Context, obj client.Object) []reconcile.Request {
	templates := &idev1alpha1.WorkspaceTemplateList{}
	if err := r.List(ctx, templates); err != nil {
		log.FromContext(ctx).Error(err, "Listing templates", "imageRepository", obj.GetName())
		return nil
	}
	var out []reconcile.Request
	for i := range templates.Items {
		if templates.Items[i].Spec.ImageRepository == obj.GetName() {
			out = append(out, r.workspacesOfTemplate(ctx, &templates.Items[i])...)
		}
	}
	return out
}

func (r *WorkspaceReconciler) workspacesOfUser(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.InNamespace(naming.Namespace(obj.GetName()))); err != nil {
		log.FromContext(ctx).Error(err, "Listing workspaces of user", "user", obj.GetName())
		return nil
	}
	return requests(list)
}

// workspacesOfNamespace maps a user namespace to its workspaces, e.g. when its Pod Security level
// changes for Docker (FP12-F-03).
func (r *WorkspaceReconciler) workspacesOfNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetName())); err != nil {
		return nil
	}
	return requests(list)
}

func requests(list *idev1alpha1.WorkspaceList) []reconcile.Request {
	out := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return out
}
