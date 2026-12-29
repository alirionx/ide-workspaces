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
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcontroller "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/idle"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

const (
	// DefaultIdleInterval is the time between two checks of a running workspace (FP7-F-04).
	DefaultIdleInterval = time.Minute
	// idleWriteInterval bounds how often the last use of a workspace in use is written (FP7-F-08).
	idleWriteInterval = 5 * time.Minute
	// idleFailures is the number of failed checks in a row that the status reports (FP7-F-07).
	idleFailures = 5
	// idleWorkers check workspaces at the same time, so slow ones do not hold up the others.
	idleWorkers = 10
)

// ActivitySource tells when the workspace at a pod's address was last used, the zero time for not
// yet; idle.Prober asks code-server.
type ActivitySource interface {
	LastUse(ctx context.Context, podIP string) (time.Time, error)
}

// IdleReconciler stops running workspaces nobody uses (FP-7, ADR-0025). It writes status.idle and,
// as its only change to a spec, spec.running: false; everything else follows as after a stop by
// hand. It is a controller of its own, so slow workspaces do not hold up the WorkspaceReconciler.
type IdleReconciler struct {
	client.Client
	Recorder events.EventRecorder
	Activity ActivitySource
	// Interval between two checks; tests shorten it.
	Interval time.Duration
	// Now returns the current time; tests may replace it.
	Now func() time.Time

	// failures counts the failed checks in a row per workspace; a restart of the operator only
	// delays the message.
	failures   map[types.NamespacedName]int
	failuresMu sync.Mutex
}

// Reconcile checks one workspace and stops it when its timeout has passed without use.
func (r *IdleReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ws := &idev1alpha1.Workspace{}
	if err := r.Get(ctx, req.NamespacedName, ws); err != nil {
		r.countFailure(req.NamespacedName, false)
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !ws.DeletionTimestamp.IsZero() {
		r.countFailure(req.NamespacedName, false)
		return ctrl.Result{}, nil
	}
	result, err := r.check(ctx, ws)
	if apierrors.IsConflict(err) {
		// The workspace changed meanwhile, e.g. its user started it: look at it again (FP7-F-06).
		return ctrl.Result{RequeueAfter: time.Second}, nil
	}
	return result, err
}

func (r *IdleReconciler) check(ctx context.Context, ws *idev1alpha1.Workspace) (ctrl.Result, error) {
	key := client.ObjectKeyFromObject(ws)
	now := r.Now()
	tmpl := &idev1alpha1.WorkspaceTemplate{}
	if err := r.Get(ctx, types.NamespacedName{Name: ws.Spec.Template}, tmpl); apierrors.IsNotFound(err) {
		tmpl = nil
	} else if err != nil {
		return ctrl.Result{}, err
	}

	timeout := idle.Timeout(ws, tmpl)
	if !ws.Spec.Running || timeout == 0 {
		r.countFailure(key, false)
		if ws.Spec.Running || ws.Status.Idle == nil || ws.Status.Idle.StoppedAt == nil {
			return ctrl.Result{}, r.writeStatus(ctx, ws, nil)
		}
		return ctrl.Result{}, nil // stopped by the operator: the status tells when and why
	}

	// The count starts with the first check since a timeout applies, and anew after a stop
	// (FP7-F-05).
	next := &idev1alpha1.IdleStatus{TimeoutMinutes: timeout, LastActivity: &metav1.Time{Time: now}}
	if old := ws.Status.Idle; old != nil && old.StoppedAt == nil && old.LastActivity != nil {
		next.LastActivity, next.Message = old.LastActivity.DeepCopy(), old.Message
	}
	pod := runningPod(ctx, r.Client, ws)
	if ws.Status.Phase != idev1alpha1.PhaseRunning || pod == nil {
		// A start or restart follows; the change of the phase brings the workspace back.
		return ctrl.Result{RequeueAfter: r.Interval}, r.writeStatus(ctx, ws, next)
	}

	used, err := r.Activity.LastUse(ctx, pod.Status.PodIP)
	if err != nil {
		if r.countFailure(key, true) >= idleFailures {
			next.Message = "it is unknown when the workspace was last used, so it is not stopped: " + detail(err.Error(), "")
		}
		log.FromContext(ctx).V(1).Info("Reading the last use failed", "error", err.Error())
		return ctrl.Result{RequeueAfter: r.Interval}, r.writeStatus(ctx, ws, next)
	}
	r.countFailure(key, false)
	next.Message = ""

	last := latest(next.LastActivity.Time, startedAt(pod), used)
	if last.After(now) {
		last = now
	}
	// The tab may have been open until just before the next heartbeat; never stop too early.
	deadline := last.Add(time.Duration(timeout)*time.Minute + idle.HeartbeatInterval)
	if !now.Before(deadline) {
		return ctrl.Result{}, r.stop(ctx, ws, timeout, last, now)
	}
	if last.Sub(next.LastActivity.Time) >= idleWriteInterval {
		next.LastActivity = &metav1.Time{Time: last}
	}
	wait := min(r.Interval, deadline.Sub(now))
	return ctrl.Result{RequeueAfter: wait}, r.writeStatus(ctx, ws, next)
}

// stop stops an idle workspace, based on the version it was checked at: a start or a change made
// meanwhile wins (FP7-F-06). The status follows without that condition, as the workspace
// controller reacts to the stop at the same time.
func (r *IdleReconciler) stop(ctx context.Context, ws *idev1alpha1.Workspace, timeout int32, last, now time.Time) error {
	orig := ws.DeepCopy()
	ws.Spec.Running = false
	if err := r.Patch(ctx, ws, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}),
		client.FieldOwner(wsbuilder.FieldManager)); err != nil {
		return err
	}
	log.FromContext(ctx).Info("Stopped an idle workspace", "audit", true, "user", ws.Spec.Owner, "workspace", ws.Name,
		"timeoutMinutes", timeout, "lastActivity", last.UTC().Format(time.RFC3339))
	r.Recorder.Eventf(ws, nil, corev1.EventTypeNormal, "IdleStopped", "Stop",
		"Stopped after %d minutes without use", timeout)

	orig = ws.DeepCopy()
	ws.Status.Idle = &idev1alpha1.IdleStatus{
		TimeoutMinutes: timeout, LastActivity: &metav1.Time{Time: last}, StoppedAt: &metav1.Time{Time: now},
	}
	return client.IgnoreNotFound(r.Status().Patch(ctx, ws, client.MergeFrom(orig)))
}

// writeStatus writes status.idle when it changed. A stale copy must not remove what a stop just
// wrote, so the write names the version it is based on.
func (r *IdleReconciler) writeStatus(ctx context.Context, ws *idev1alpha1.Workspace, next *idev1alpha1.IdleStatus) error {
	if equality.Semantic.DeepEqual(ws.Status.Idle, next) {
		return nil
	}
	orig := ws.DeepCopy()
	ws.Status.Idle = next
	return client.IgnoreNotFound(r.Status().Patch(ctx, ws,
		client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{})))
}

// countFailure counts a failed check and returns the number in a row; a good one resets it.
func (r *IdleReconciler) countFailure(key types.NamespacedName, failed bool) int {
	r.failuresMu.Lock()
	defer r.failuresMu.Unlock()
	if !failed {
		delete(r.failures, key)
		return 0
	}
	if r.failures == nil {
		r.failures = map[types.NamespacedName]int{}
	}
	r.failures[key]++
	return r.failures[key]
}

// runningPod returns the pod of a workspace whose code-server runs, nil without one.
func runningPod(ctx context.Context, c client.Client, ws *idev1alpha1.Workspace) *corev1.Pod {
	pods := &corev1.PodList{}
	if err := c.List(ctx, pods, client.InNamespace(ws.Namespace),
		client.MatchingLabels{naming.LabelWorkspace: ws.Name}); err != nil {
		log.FromContext(ctx).Error(err, "Listing pods")
		return nil
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp == nil && p.Status.PodIP != "" && !startedAt(p).IsZero() {
			return p
		}
	}
	return nil
}

// startedAt returns when the container with code-server started, the zero time while it does not
// run.
func startedAt(pod *corev1.Pod) time.Time {
	for _, s := range pod.Status.ContainerStatuses {
		if s.Name == wsbuilder.ContainerName && s.State.Running != nil {
			return s.State.Running.StartedAt.Time
		}
	}
	return time.Time{}
}

func latest(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// SetupWithManager registers the reconciler: a workspace is looked at when its spec or phase
// changes and when its template changes, and then at every interval while a timeout applies. It
// uses the index of the WorkspaceReconciler, which has to be set up first.
func (r *IdleReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.Now == nil {
		r.Now = time.Now
	}
	if r.Interval == 0 {
		r.Interval = DefaultIdleInterval
	}
	phaseChanged := predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		before, ok := e.ObjectOld.(*idev1alpha1.Workspace)
		after, ok2 := e.ObjectNew.(*idev1alpha1.Workspace)
		return ok && ok2 && before.Status.Phase != after.Status.Phase
	}}
	return ctrl.NewControllerManagedBy(mgr).
		For(&idev1alpha1.Workspace{}, builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, phaseChanged))).
		Watches(&idev1alpha1.WorkspaceTemplate{}, handler.EnqueueRequestsFromMapFunc(r.workspacesOfTemplate)).
		WithOptions(ctrlcontroller.Options{MaxConcurrentReconciles: idleWorkers}).
		Named("idle").
		Complete(r)
}

func (r *IdleReconciler) workspacesOfTemplate(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, list, client.MatchingFields{templateIndex: obj.GetName()}); err != nil {
		log.FromContext(ctx).Error(err, "Listing workspaces of template", "template", obj.GetName())
		return nil
	}
	return requests(list)
}
