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
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	ctrlbuilder "sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/backup"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// Intervals of the backup reconciler.
const (
	// jobPoll is how often a running Job's pod is checked for a reason it cannot start.
	jobPoll = 15 * time.Second
	// volumePoll is how often a restore checks for the home volume the workspace reconciler creates.
	volumePoll = 3 * time.Second
	// recheckFailed is when a target that failed its check is tried again.
	recheckFailed = time.Hour
	// retryForget is when deleting a snapshot is tried again after a failure.
	retryForget = 10 * time.Minute
	// pruneInterval is how often unused data is removed from the bucket (FP14-F-08); a failed run is
	// repeated after pruneRetry.
	pruneInterval = 7 * 24 * time.Hour
	pruneRetry    = 24 * time.Hour
	// keepFailed is how many failed scheduled backups of a workspace stay listed.
	keepFailed = 3
)

// BackupReconciler runs the backups of a user (FP-14, ADR-0022): it checks the backup target,
// plans scheduled backups, and starts one Job at a time to back up, restore, delete or clean up.
// Each request is one user, so nothing of a user runs concurrently, as pruning locks the
// repository. Every decision is based on live reads: with a stale cache, a finished Job that was
// already evaluated and deleted would look like a lost one.
type BackupReconciler struct {
	client.Client
	// APIReader reads past the cache.
	APIReader client.Reader
	// Options of the Jobs; without an image backups are off.
	Options wsbuilder.BackupOptions
	// CredentialNamespace holds the users' backup target Secrets; empty turns backups off.
	CredentialNamespace string
	// CAFile has extra CA certificates (PEM) for S3 servers (FP14-F-13); optional.
	CAFile string
	// MaxListed is how many backups of a user are listed at most, 0 for backup.MaxListed.
	MaxListed int
	// Now returns the current time; tests may replace it.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspacebackups,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspacebackups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=workspacebackups/finalizers,verbs=update
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete

// backupState is what one reconcile works on, all read live.
type backupState struct {
	user       *idev1alpha1.WorkspaceUser
	namespace  string
	target     *backup.Target
	backups    []idev1alpha1.WorkspaceBackup
	workspaces []idev1alpha1.Workspace
	jobs       []batchv1.Job
	now        time.Time
	// requeue is the earliest time something is due; zero for never.
	requeue time.Duration
}

func (s *backupState) after(d time.Duration) {
	d = max(d, time.Second)
	if s.requeue == 0 || d < s.requeue {
		s.requeue = d
	}
}

func (s *backupState) backup(name string) *idev1alpha1.WorkspaceBackup {
	for i := range s.backups {
		if s.backups[i].Name == name {
			return &s.backups[i]
		}
	}
	return nil
}

func (s *backupState) workspace(name string) *idev1alpha1.Workspace {
	for i := range s.workspaces {
		if s.workspaces[i].Name == name {
			return &s.workspaces[i]
		}
	}
	return nil
}

func (s *backupState) job(name string) *batchv1.Job {
	for i := range s.jobs {
		if s.jobs[i].Name == name {
			return &s.jobs[i]
		}
	}
	return nil
}

// Reconcile moves the backups of one user forward by at most one new Job.
func (r *BackupReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if r.CredentialNamespace == "" || r.Options.Image == "" {
		return ctrl.Result{}, nil
	}
	s := &backupState{
		user: &idev1alpha1.WorkspaceUser{}, namespace: naming.Namespace(req.Name),
		now: r.now().UTC().Truncate(time.Second),
	}
	err := r.APIReader.Get(ctx, req.NamespacedName, s.user)
	if client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	gone := err != nil || !s.user.DeletionTimestamp.IsZero()
	if !gone && !meta.IsStatusConditionTrue(s.user.Status.Conditions, idev1alpha1.ConditionNamespaceReady) {
		return ctrl.Result{}, nil // the user's next change wakes this up
	}
	if err := r.load(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	if gone {
		// The user goes with the namespace; the data in the bucket stays (ADR-0022).
		return ctrl.Result{}, r.releaseDeleted(ctx, s)
	}

	usable, err := r.loadTarget(ctx, s)
	if err != nil || !usable {
		return ctrl.Result{}, err
	}
	if s.target == nil {
		return ctrl.Result{}, r.withoutTarget(ctx, s)
	}
	if err := r.syncTarget(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	busy, err := r.collectJobs(ctx, s)
	if err != nil {
		return ctrl.Result{}, err
	}
	if err := r.settle(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.schedule(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	if busy {
		s.after(jobPoll)
	} else if err := r.startNext(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.summarize(ctx, s); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: s.requeue}, nil
}

// load reads the user's backups, workspaces and backup Jobs.
func (r *BackupReconciler) load(ctx context.Context, s *backupState) error {
	backups := &idev1alpha1.WorkspaceBackupList{}
	if err := r.APIReader.List(ctx, backups, client.InNamespace(s.namespace)); err != nil {
		return fmt.Errorf("listing backups: %w", err)
	}
	workspaces := &idev1alpha1.WorkspaceList{}
	if err := r.APIReader.List(ctx, workspaces, client.InNamespace(s.namespace)); err != nil {
		return fmt.Errorf("listing workspaces: %w", err)
	}
	jobs := &batchv1.JobList{}
	if err := r.APIReader.List(ctx, jobs, client.InNamespace(s.namespace), client.HasLabels{naming.LabelBackupJob},
		client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator}); err != nil {
		return fmt.Errorf("listing backup Jobs: %w", err)
	}
	s.backups, s.workspaces, s.jobs = backups.Items, workspaces.Items, jobs.Items
	slices.SortFunc(s.backups, func(a, b idev1alpha1.WorkspaceBackup) int {
		if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return nil
}

// loadTarget reads the user's backup target; s.target stays nil without one. It returns false for
// a Secret that cannot be read: unlike a removed target it must not drop the list of backups.
func (r *BackupReconciler) loadTarget(ctx context.Context, s *backupState) (bool, error) {
	secret := &corev1.Secret{}
	name := naming.BackupCredentialSecretName(s.user.Name)
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: r.CredentialNamespace, Name: name}, secret)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	target, err := backup.Decode(secret.Data[backup.DataKey])
	if err != nil {
		log.FromContext(ctx).Info("The backup target of a user cannot be read; its backups are paused",
			"secret", name, "namespace", r.CredentialNamespace)
		return false, nil
	}
	s.target = target
	return true, nil
}

// withoutTarget cleans up after a removed target: Jobs, the copy of the keys and the list of
// backups go, the bucket is not touched (FP14-F-01). What still waits for a target fails.
func (r *BackupReconciler) withoutTarget(ctx context.Context, s *backupState) error {
	const message = "there is no backup target; set one on the Account page"
	if s.user.Status.Backup != nil {
		if err := r.dropTarget(ctx, s); err != nil {
			return err
		}
	}
	for _, obj := range []client.Object{
		&corev1.Secret{Name: naming.BackupCredentialCopyName, Namespace: s.namespace},
		backupPolicy(s.namespace),
	} {
		if err := r.deleteManaged(ctx, obj); err != nil {
			return err
		}
	}
	if err := r.setTargetStatus(ctx, s, nil); err != nil {
		return err
	}
	if err := r.releaseDeleted(ctx, s); err != nil {
		return err
	}
	if err := r.failWaiting(ctx, s, message); err != nil {
		return err
	}
	return r.summarize(ctx, s)
}

func backupPolicy(namespace string) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{Name: naming.BackupNetworkPolicyName, Namespace: namespace}
}

// deleteManaged deletes an object by its name if it exists and is the operator's.
func (r *BackupReconciler) deleteManaged(ctx context.Context, obj client.Object) error {
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	if err == nil && managedByOperator(obj) {
		err = r.Delete(ctx, obj)
	}
	return client.IgnoreNotFound(err)
}

// dropTarget removes everything that refers to a target that is gone: its Jobs and its backups,
// whose snapshots stay in the bucket.
func (r *BackupReconciler) dropTarget(ctx context.Context, s *backupState) error {
	for i := range s.jobs {
		if err := r.deleteJob(ctx, &s.jobs[i]); err != nil {
			return err
		}
	}
	for i := range s.backups {
		if err := r.dropBackup(ctx, &s.backups[i]); err != nil {
			return err
		}
	}
	s.jobs, s.backups = nil, nil
	return nil
}

// syncTarget brings the copy of the keys and the target's status in step with the target.
func (r *BackupReconciler) syncTarget(ctx context.Context, s *backupState) error {
	st := s.user.Status.Backup
	if st != nil && st.TargetID != s.target.ID {
		if err := r.dropTarget(ctx, s); err != nil {
			return err
		}
		st = nil
	}
	var ca []byte
	if r.CAFile != "" {
		var err error
		if ca, err = os.ReadFile(r.CAFile); err != nil {
			return fmt.Errorf("reading the CA certificates for backups: %w", err)
		}
	}
	if err := apply(ctx, r.Client, wsbuilder.BackupCredentialsCopy(s.user.Name, s.target, ca)); err != nil {
		return fmt.Errorf("applying %s: %w", naming.BackupCredentialCopyName, err)
	}
	if len(r.Options.AllowedCIDRs) > 0 {
		if err := apply(ctx, r.Client, wsbuilder.BackupNetworkPolicy(s.user.Name, r.Options.AllowedCIDRs)); err != nil {
			return fmt.Errorf("applying NetworkPolicy %s: %w", naming.BackupNetworkPolicyName, err)
		}
	} else if err := r.deleteManaged(ctx, backupPolicy(s.namespace)); err != nil {
		return err
	}
	switch {
	case st == nil:
		return r.setTargetStatus(ctx, s, &idev1alpha1.BackupTargetStatus{
			TargetID: s.target.ID, Revision: s.target.Revision, Phase: idev1alpha1.BackupTargetChecking,
		})
	case st.Revision != s.target.Revision,
		st.Phase == idev1alpha1.BackupTargetFailed && st.CheckedAt != nil && !s.now.Before(st.CheckedAt.Add(recheckFailed)):
		next := st.DeepCopy()
		next.Revision, next.Phase, next.Message, next.Listed = s.target.Revision, idev1alpha1.BackupTargetChecking, "", 0
		return r.setTargetStatus(ctx, s, next)
	case st.Phase == idev1alpha1.BackupTargetFailed && st.CheckedAt != nil:
		s.after(st.CheckedAt.Add(recheckFailed).Sub(s.now))
	}
	return nil
}

// collectJobs evaluates finished Jobs and reports whether one is still active.
func (r *BackupReconciler) collectJobs(ctx context.Context, s *backupState) (busy bool, err error) {
	st := s.user.Status.Backup
	remaining := s.jobs[:0]
	for i := range s.jobs {
		job := s.jobs[i]
		action := wsbuilder.BackupAction(job.Labels[naming.LabelBackupJob])
		outdated := job.Annotations[wsbuilder.AnnotationBackupRevision] != st.Revision
		if !job.DeletionTimestamp.IsZero() {
			busy = true
			remaining = append(remaining, job)
			continue
		}
		if (action == wsbuilder.BackupCheck && outdated) || (action == wsbuilder.BackupRestore && r.restoreObsolete(s, &job)) {
			if err := r.deleteJob(ctx, &job); err != nil {
				return false, err
			}
			continue
		}
		report, message, finished, err := r.evaluate(ctx, s, &job)
		if err != nil {
			return false, err
		}
		if !finished {
			busy = true
			remaining = append(remaining, job)
			if err := r.markRunning(ctx, s, &job, message); err != nil {
				return false, err
			}
			continue
		}
		keep, err := r.record(ctx, s, &job, report, message)
		if err != nil {
			return false, err
		}
		if keep && !outdated {
			remaining = append(remaining, job)
			continue
		}
		// The result is stored; only now the Job may go, so a crash never loses a result.
		if err := r.deleteJob(ctx, &job); err != nil {
			return false, err
		}
	}
	s.jobs = remaining
	return busy, nil
}

// restoreObsolete reports whether a restore Job fills the volume of a workspace that is gone.
func (r *BackupReconciler) restoreObsolete(s *backupState, job *batchv1.Job) bool {
	ws := s.workspace(job.Labels[naming.LabelBackupWorkspace])
	return ws == nil || !ws.DeletionTimestamp.IsZero()
}

// evaluate reads the result of a Job; message is empty for a success. For an unfinished Job, message
// says what it waits for. A Job whose pod can never
// start counts as failed at once instead of at its deadline.
func (r *BackupReconciler) evaluate(ctx context.Context, s *backupState, job *batchv1.Job) (
	report backup.Report, message string, finished bool, err error) {
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(job.Namespace),
		client.MatchingLabels{batchv1.ControllerUidLabel: string(job.UID)}); err != nil {
		return report, "", false, fmt.Errorf("listing the pods of %s: %w", job.Name, err)
	}
	report, message, finished = r.result(s.target, job, pods.Items)
	return report, message, finished, nil
}

// result derives the outcome of a Job from its conditions and its pods' termination messages.
func (r *BackupReconciler) result(target *backup.Target, job *batchv1.Job, pods []corev1.Pod) (report backup.Report, message string, finished bool) {
	failed := jobCondition(job, batchv1.JobFailed)
	if failed == nil && jobCondition(job, batchv1.JobComplete) == nil {
		if f := podFailure(pods); f != nil {
			return report, f.message, true
		}
		if why := unschedulable(pods); why != "" {
			message = "waiting for a node: " + detail(why, "Unschedulable")
		}
		return report, message, false
	}
	for i := range pods {
		for _, c := range pods[i].Status.ContainerStatuses {
			if c.State.Terminated == nil {
				continue
			}
			if parsed := backup.ParseReport(c.State.Terminated.Message); parsed.Complete {
				report = parsed
			} else if c.State.Terminated.Reason == "OOMKilled" {
				message = "the Job ran out of memory; an admin can raise the memory of the backup Jobs"
			}
		}
	}
	switch {
	case report.Failed:
		message = target.Redact(report.Explain())
	case failed != nil && failed.Reason == batchv1.JobReasonDeadlineExceeded:
		message = fmt.Sprintf("the Job did not finish within %s", r.Options.Timeout)
	case failed != nil && message == "", failed == nil && !report.Complete:
		message = "the Job ended without a result; try again"
	}
	return report, message, true
}

func jobCondition(job *batchv1.Job, kind batchv1.JobConditionType) *batchv1.JobCondition {
	for i := range job.Status.Conditions {
		if c := &job.Status.Conditions[i]; c.Type == kind && c.Status == corev1.ConditionTrue {
			return c
		}
	}
	return nil
}

// markRunning notes what a started Job waits for, if anything, and repeats its status in case the
// operator stopped right after creating it.
func (r *BackupReconciler) markRunning(ctx context.Context, s *backupState, job *batchv1.Job, message string) error {
	if job.Labels[naming.LabelBackupJob] != string(wsbuilder.BackupWrite) {
		return nil
	}
	b := s.backup(job.Annotations[wsbuilder.AnnotationBackup])
	if b == nil || b.Status.Phase == idev1alpha1.BackupCompleted || b.Status.Phase == idev1alpha1.BackupFailed {
		return nil
	}
	return r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
		st.Phase, st.Message = idev1alpha1.BackupRunning, message
		if st.StartTime == nil {
			st.StartTime = job.CreationTimestamp.DeepCopy()
		}
	})
}

// record stores the result of a finished Job. It may run twice for the same Job and then changes
// nothing. It returns true when the Job must stay for now: a failed forget Job marks the time
// until the next try.
func (r *BackupReconciler) record(ctx context.Context, s *backupState, job *batchv1.Job, report backup.Report, message string) (keep bool, err error) {
	action := wsbuilder.BackupAction(job.Labels[naming.LabelBackupJob])
	if message != "" {
		log.FromContext(ctx).Info("A backup Job failed", "job", job.Name, "namespace", job.Namespace, "reason", message)
	}
	switch action {
	case wsbuilder.BackupCheck:
		return false, r.recordCheck(ctx, s, job, report, message)
	case wsbuilder.BackupWrite:
		return false, r.recordBackup(ctx, s, job, report, message)
	case wsbuilder.BackupRestore:
		ws := s.workspace(job.Labels[naming.LabelBackupWorkspace])
		if message != "" {
			return false, r.setRestoreStatus(ctx, ws, idev1alpha1.RestoreFailed, message)
		}
		return false, r.setRestoreStatus(ctx, ws, idev1alpha1.RestoreCompleted, "")
	case wsbuilder.BackupForget:
		b := s.backup(job.Annotations[wsbuilder.AnnotationBackup])
		if b == nil {
			return false, nil
		}
		if message == "" {
			return false, r.dropBackup(ctx, b)
		}
		if err := r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
			st.Message = "deleting the backup failed, it is tried again: " + message
		}); err != nil {
			return false, err
		}
		retry := job.CreationTimestamp.Add(retryForget).Sub(s.now)
		if retry <= 0 {
			return false, nil
		}
		s.after(retry)
		return true, nil
	case wsbuilder.BackupPrune:
		next := s.user.Status.Backup.DeepCopy()
		at := metav1.NewTime(s.now)
		if message != "" {
			at = metav1.NewTime(s.now.Add(pruneRetry - pruneInterval))
		}
		next.LastPruneTime = &at
		return false, r.setTargetStatus(ctx, s, next)
	}
	return false, nil
}

// recordCheck stores the state of the target and imports one page of snapshots (FP14-F-03,
// FP14-F-04).
func (r *BackupReconciler) recordCheck(ctx context.Context, s *backupState, job *batchv1.Job, report backup.Report, message string) error {
	next := s.user.Status.Backup.DeepCopy()
	at := metav1.NewTime(s.now)
	if message != "" {
		next.Phase, next.Message, next.CheckedAt, next.Listed = idev1alpha1.BackupTargetFailed, message, &at, 0
		return r.setTargetStatus(ctx, s, next)
	}
	for _, snap := range report.Snapshots {
		if err := r.importSnapshot(ctx, s, snap); err != nil {
			return err
		}
	}
	offset, _ := strconv.Atoi(job.Annotations[wsbuilder.AnnotationBackupOffset])
	if listed := offset + backup.PageSize; report.Total > listed && len(s.backups) < r.maxListed() {
		next.Listed = int32(min(listed, 1<<30)) //nolint:gosec // G115: bounded
		return r.setTargetStatus(ctx, s, next)
	}
	next.Phase, next.Message, next.CheckedAt, next.Listed = idev1alpha1.BackupTargetReady, "", &at, 0
	if report.Total > len(s.backups) && len(s.backups) >= r.maxListed() {
		next.Message = fmt.Sprintf("the bucket holds %d backups; only %d are listed", report.Total, len(s.backups))
	}
	if next.LastPruneTime == nil {
		next.LastPruneTime = &at
	}
	return r.setTargetStatus(ctx, s, next)
}

func (r *BackupReconciler) maxListed() int {
	if r.MaxListed > 0 {
		return r.MaxListed
	}
	return backup.MaxListed
}

// importSnapshot creates the WorkspaceBackup of a snapshot that has none.
func (r *BackupReconciler) importSnapshot(ctx context.Context, s *backupState, snap backup.Snapshot) error {
	if len(s.backups) >= r.maxListed() || naming.ValidateWorkspaceName(snap.Workspace) != nil ||
		slices.ContainsFunc(s.backups, func(b idev1alpha1.WorkspaceBackup) bool { return snapshotOf(&b) == snap.ID }) {
		return nil
	}
	trigger := idev1alpha1.BackupManual
	if snap.Scheduled {
		trigger = idev1alpha1.BackupScheduled
	}
	b := newBackup(s.user.Name, snap.Workspace, naming.BackupSnapshotSuffix(snap.ID), trigger)
	b.Spec.Imported = &idev1alpha1.ImportedSnapshot{SnapshotID: snap.ID, Time: metav1.NewTime(snap.Time), Size: snap.Size}
	err := r.Create(ctx, b, client.FieldOwner(wsbuilder.FieldManager))
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("importing the snapshot %s: %w", snap.ID, err)
	}
	s.backups = append(s.backups, *b)
	return nil
}

func snapshotOf(b *idev1alpha1.WorkspaceBackup) string {
	if b.Status.SnapshotID == "" && b.Spec.Imported != nil {
		return b.Spec.Imported.SnapshotID
	}
	return b.Status.SnapshotID
}

func newBackup(username, workspace, suffix string, trigger idev1alpha1.BackupTrigger) *idev1alpha1.WorkspaceBackup {
	return &idev1alpha1.WorkspaceBackup{
		Name: naming.BackupName(workspace, suffix), Namespace: naming.Namespace(username),
		Labels:     map[string]string{naming.LabelUser: username},
		Finalizers: []string{idev1alpha1.FinalizerCleanup},
		Spec:       idev1alpha1.WorkspaceBackupSpec{Workspace: workspace, Trigger: trigger},
	}
}

// recordBackup stores the result of a backup and drops the scheduled backups the retention removed
// from the bucket (FP14-F-05, FP14-F-08).
func (r *BackupReconciler) recordBackup(ctx context.Context, s *backupState, job *batchv1.Job, report backup.Report, message string) error {
	b := s.backup(job.Annotations[wsbuilder.AnnotationBackup])
	if b != nil && b.Status.Phase != idev1alpha1.BackupCompleted && b.Status.Phase != idev1alpha1.BackupFailed {
		if err := r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
			at := metav1.NewTime(s.now)
			st.EndTime = &at
			if st.StartTime == nil {
				st.StartTime = job.CreationTimestamp.DeepCopy()
			}
			if message != "" {
				st.Phase, st.Message = idev1alpha1.BackupFailed, message
				return
			}
			st.Phase, st.SnapshotID, st.Size, st.Message = idev1alpha1.BackupCompleted, report.SnapshotID, report.Size, ""
			if report.Unreadable > 0 {
				st.Message = fmt.Sprintf("%d file(s) could not be read and are missing in the backup", report.Unreadable)
			}
			if report.KeptError != "" {
				if st.Message != "" {
					st.Message += "; "
				}
				st.Message += "cleaning up older backups failed: " + s.target.Redact(report.KeptError)
			}
		}); err != nil {
			return err
		}
	}
	if report.Kept == nil || message != "" {
		return nil
	}
	workspace := job.Labels[naming.LabelBackupWorkspace]
	return r.dropBackups(ctx, s, func(o *idev1alpha1.WorkspaceBackup) bool {
		id := snapshotOf(o)
		return o.Spec.Workspace == workspace && o.Spec.Trigger == idev1alpha1.BackupScheduled && id != "" &&
			id != report.SnapshotID && !slices.Contains(report.Kept, id)
	})
}

// settle handles what needs no Job: imported backups complete at once, deleted ones without a
// snapshot go, a backup whose Job vanished has failed, and old failures are dropped.
func (r *BackupReconciler) settle(ctx context.Context, s *backupState) error {
	for i := range s.backups {
		b := &s.backups[i]
		switch {
		case b.Spec.Imported != nil && b.Status.Phase == "":
			at := b.Spec.Imported.Time
			if err := r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
				st.Phase, st.SnapshotID, st.Size = idev1alpha1.BackupCompleted, b.Spec.Imported.SnapshotID, b.Spec.Imported.Size
				st.StartTime, st.EndTime = &at, &at
			}); err != nil {
				return err
			}
		case b.Status.Phase == idev1alpha1.BackupRunning && s.job(naming.BackupJobName(b.Name)) == nil:
			if err := r.failBackup(ctx, s, b, "the backup was interrupted; try again"); err != nil {
				return err
			}
		}
	}
	if err := r.dropBackups(ctx, s, func(b *idev1alpha1.WorkspaceBackup) bool {
		return !b.DeletionTimestamp.IsZero() && b.Status.Phase != idev1alpha1.BackupRunning && !deletesSnapshot(b)
	}); err != nil {
		return err
	}
	failed := map[string]int{}
	for i := len(s.backups) - 1; i >= 0; i-- { // newest first
		b := &s.backups[i]
		if b.Spec.Trigger != idev1alpha1.BackupScheduled || b.Status.Phase != idev1alpha1.BackupFailed {
			continue
		}
		if failed[b.Spec.Workspace]++; failed[b.Spec.Workspace] > keepFailed {
			if err := r.dropBackup(ctx, b); err != nil {
				return err
			}
			s.backups = slices.Delete(s.backups, i, i+1)
		}
	}
	return nil
}

// deletesSnapshot reports whether deleting a backup also deletes its snapshot: only with the
// annotation the web UI sets after the user confirmed (FP14-F-09, hard rule 8).
func deletesSnapshot(b *idev1alpha1.WorkspaceBackup) bool {
	return b.Annotations[idev1alpha1.AnnotationDeleteData] == valueTrue && snapshotOf(b) != ""
}

// schedule creates the scheduled backups that are due (FP14-F-07). The planned time is kept in the
// workspace's status, so a run missed while the operator was down is made up once; the backup is
// named after it, so it is never created twice.
func (r *BackupReconciler) schedule(ctx context.Context, s *backupState) error {
	for i := range s.workspaces {
		ws := &s.workspaces[i]
		plan := ws.Spec.BackupSchedule
		if plan == nil || !ws.DeletionTimestamp.IsZero() || s.user.Spec.Disabled {
			setNext(ws, nil)
			continue
		}
		key := s.namespace + "/" + ws.Name
		var planned *metav1.Time
		if ws.Status.Backup != nil {
			planned = ws.Status.Backup.NextTime
		}
		if planned != nil && !s.now.Before(planned.Time) && backup.Matches(*plan, key, planned.Time) && r.needsBackup(s, ws) {
			b := newBackup(s.user.Name, ws.Name, naming.BackupTimeSuffix(planned.Time), idev1alpha1.BackupScheduled)
			err := r.Create(ctx, b, client.FieldOwner(wsbuilder.FieldManager))
			if err == nil {
				s.backups = append(s.backups, *b)
			} else if !apierrors.IsAlreadyExists(err) {
				return fmt.Errorf("creating the scheduled backup of %s: %w", ws.Name, err)
			}
		}
		if planned == nil || !s.now.Before(planned.Time) || !backup.Matches(*plan, key, planned.Time) {
			next := metav1.NewTime(backup.Next(*plan, key, s.now))
			planned = &next
		}
		setNext(ws, planned)
		s.after(planned.Sub(s.now))
	}
	return nil
}

// setNext notes the next planned backup; summarize writes it.
func setNext(ws *idev1alpha1.Workspace, at *metav1.Time) {
	if ws.Status.Backup == nil {
		ws.Status.Backup = &idev1alpha1.WorkspaceBackupSummary{}
	}
	ws.Status.Backup.NextTime = at
}

// needsBackup reports whether a scheduled backup of a workspace would hold anything new: it runs,
// or it stopped after its last backup started. A backup that still waits is enough.
func (r *BackupReconciler) needsBackup(s *backupState, ws *idev1alpha1.Workspace) bool {
	if ws.Spec.RestoreFrom != nil && (ws.Status.Restore == nil || ws.Status.Restore.Phase != idev1alpha1.RestoreCompleted) {
		return false
	}
	sum := backupSummary(s.backups, ws.Name)
	if sum.Active {
		return false
	}
	ready := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionPodReady)
	if ws.Spec.Running || ready == nil || ready.Status == metav1.ConditionTrue || sum.LastSuccessTime == nil {
		return true
	}
	return ready.LastTransitionTime.After(sum.LastSuccessTime.Time)
}

// startNext starts the next Job, if anything waits: the check of the target, then restores,
// deletions, backups and the weekly prune.
func (r *BackupReconciler) startNext(ctx context.Context, s *backupState) error {
	st := s.user.Status.Backup
	switch st.Phase {
	case idev1alpha1.BackupTargetChecking:
		return r.startJob(ctx, s, wsbuilder.BackupJobInput{
			Name: naming.BackupCheckJobName, Action: wsbuilder.BackupCheck, Offset: st.Listed,
		})
	case idev1alpha1.BackupTargetFailed:
		return r.failWaiting(ctx, s, "the backup target cannot be used: "+st.Message)
	}

	for i := range s.workspaces {
		if started, err := r.startRestore(ctx, s, &s.workspaces[i]); started || err != nil {
			return err
		}
	}
	for i := range s.backups {
		b := &s.backups[i]
		if b.DeletionTimestamp.IsZero() || !deletesSnapshot(b) || s.job(naming.ForgetJobName(b.Name)) != nil {
			continue
		}
		return r.startJob(ctx, s, wsbuilder.BackupJobInput{
			Name: naming.ForgetJobName(b.Name), Action: wsbuilder.BackupForget, Backup: b.Name, SnapshotID: snapshotOf(b),
		})
	}
	for i := range s.backups {
		if started, err := r.startBackup(ctx, s, &s.backups[i]); started || err != nil {
			return err
		}
	}
	due := s.now
	if st.LastPruneTime != nil {
		due = st.LastPruneTime.Add(pruneInterval)
	}
	if s.now.Before(due) {
		s.after(due.Sub(s.now))
		return nil
	}
	return r.startJob(ctx, s, wsbuilder.BackupJobInput{Name: naming.BackupPruneJobName, Action: wsbuilder.BackupPrune})
}

// startJob creates a Job and looks at it again soon.
func (r *BackupReconciler) startJob(ctx context.Context, s *backupState, in wsbuilder.BackupJobInput) error {
	in.Username, in.Revision = s.user.Name, s.target.Revision
	if err := apply(ctx, r.Client, wsbuilder.BackupJob(in, r.Options)); err != nil {
		return fmt.Errorf("creating Job %s: %w", in.Name, err)
	}
	log.FromContext(ctx).Info("Started a backup Job", "job", in.Name, "namespace", s.namespace)
	s.after(jobPoll)
	return nil
}

// startRestore fills the new home volume of a workspace from a backup (FP14-F-10). The script
// refuses a volume that holds files, so repeating a lost Job never mixes data.
func (r *BackupReconciler) startRestore(ctx context.Context, s *backupState, ws *idev1alpha1.Workspace) (bool, error) {
	if !waitsForRestore(ws) {
		return false, nil
	}
	b := s.backup(ws.Spec.RestoreFrom.Backup)
	if b == nil || b.Status.Phase != idev1alpha1.BackupCompleted || !b.DeletionTimestamp.IsZero() {
		return false, r.setRestoreStatus(ctx, ws, idev1alpha1.RestoreFailed,
			fmt.Sprintf("the backup %s does not exist or is not complete", ws.Spec.RestoreFrom.Backup))
	}
	if ok, err := r.hasVolume(ctx, ws); err != nil || !ok {
		s.after(volumePoll)
		return false, err
	}
	if err := r.setRestoreStatus(ctx, ws, idev1alpha1.RestoreRunning, ""); err != nil {
		return false, err
	}
	return true, r.startJob(ctx, s, wsbuilder.BackupJobInput{
		Name: naming.RestoreJobName(ws.Name), Action: wsbuilder.BackupRestore, Workspace: ws.Name, SnapshotID: snapshotOf(b),
	})
}

// waitsForRestore reports whether a workspace still needs its restore.
func waitsForRestore(ws *idev1alpha1.Workspace) bool {
	return ws.Spec.RestoreFrom != nil && ws.DeletionTimestamp.IsZero() &&
		(ws.Status.Restore == nil || ws.Status.Restore.Phase == idev1alpha1.RestoreRunning)
}

func (r *BackupReconciler) hasVolume(ctx context.Context, ws *idev1alpha1.Workspace) (bool, error) {
	pvc := &corev1.PersistentVolumeClaim{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: ws.Namespace, Name: naming.HomePVCName(ws.Name)}, pvc)
	if err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return pvc.DeletionTimestamp.IsZero() && pvc.Labels[naming.LabelRetained] != valueTrue, nil
}

// startBackup starts the Job of a waiting backup (FP14-F-06). For a running workspace it goes to
// the pod's node, where the ReadWriteOnce volume is.
func (r *BackupReconciler) startBackup(ctx context.Context, s *backupState, b *idev1alpha1.WorkspaceBackup) (bool, error) {
	if b.Status.Phase != "" && b.Status.Phase != idev1alpha1.BackupPending || !b.DeletionTimestamp.IsZero() {
		return false, nil
	}
	ws := s.workspace(b.Spec.Workspace)
	if ws == nil || !ws.DeletionTimestamp.IsZero() {
		return false, r.failBackup(ctx, s, b, "the workspace does not exist anymore")
	}
	if ok, err := r.hasVolume(ctx, ws); err != nil {
		return false, err
	} else if !ok {
		return false, r.failBackup(ctx, s, b, "the workspace has no home volume yet; start it first")
	}
	pods := &corev1.PodList{}
	if err := r.APIReader.List(ctx, pods, client.InNamespace(ws.Namespace),
		client.MatchingLabels{naming.LabelWorkspace: ws.Name}); err != nil {
		return false, fmt.Errorf("listing pods: %w", err)
	}
	running := slices.ContainsFunc(pods.Items, func(p corev1.Pod) bool {
		return p.DeletionTimestamp.IsZero() && p.Status.Phase != corev1.PodFailed && p.Status.Phase != corev1.PodSucceeded
	})
	if err := r.startJob(ctx, s, wsbuilder.BackupJobInput{
		Name: naming.BackupJobName(b.Name), Action: wsbuilder.BackupWrite, Workspace: ws.Name, WithWorkspacePod: running,
		Backup: b.Name, Trigger: string(b.Spec.Trigger),
	}); err != nil {
		return false, err
	}
	return true, r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
		at := metav1.NewTime(s.now)
		st.Phase, st.StartTime = idev1alpha1.BackupRunning, &at
	})
}

// failWaiting fails the backups and restores that wait for a usable target, and says why deleted
// backups stay.
func (r *BackupReconciler) failWaiting(ctx context.Context, s *backupState, message string) error {
	for i := range s.workspaces {
		if ws := &s.workspaces[i]; waitsForRestore(ws) {
			if err := r.setRestoreStatus(ctx, ws, idev1alpha1.RestoreFailed, message); err != nil {
				return err
			}
		}
	}
	for i := range s.backups {
		b := &s.backups[i]
		var err error
		switch {
		case !b.DeletionTimestamp.IsZero():
			err = r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) { st.Message = message })
		case b.Status.Phase == "" || b.Status.Phase == idev1alpha1.BackupPending:
			err = r.failBackup(ctx, s, b, message)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *BackupReconciler) failBackup(ctx context.Context, s *backupState, b *idev1alpha1.WorkspaceBackup, message string) error {
	return r.setBackupStatus(ctx, b, func(st *idev1alpha1.WorkspaceBackupStatus) {
		at := metav1.NewTime(s.now)
		if st.StartTime == nil {
			st.StartTime = &at
		}
		st.Phase, st.EndTime, st.Message = idev1alpha1.BackupFailed, &at, message
	})
}

// summarize writes the backup summary of every workspace, which the workspace card shows
// (FP14-F-11).
func (r *BackupReconciler) summarize(ctx context.Context, s *backupState) error {
	live := &idev1alpha1.Workspace{}
	for i := range s.workspaces {
		ws := &s.workspaces[i]
		sum := backupSummary(s.backups, ws.Name)
		if ws.Status.Backup != nil && s.target != nil {
			sum.NextTime = ws.Status.Backup.NextTime
		}
		if err := r.APIReader.Get(ctx, client.ObjectKeyFromObject(ws), live); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		orig := live.DeepCopy()
		live.Status.Backup = &sum
		if sum == (idev1alpha1.WorkspaceBackupSummary{}) {
			live.Status.Backup = nil
		}
		if equality.Semantic.DeepEqual(orig.Status.Backup, live.Status.Backup) {
			continue
		}
		// A merge patch of this one field: the workspace reconciler writes the rest of the status.
		if err := r.Status().Patch(ctx, live, client.MergeFrom(orig)); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("writing the backup summary of %s: %w", ws.Name, err)
		}
	}
	return nil
}

func backupSummary(backups []idev1alpha1.WorkspaceBackup, workspace string) idev1alpha1.WorkspaceBackupSummary {
	var sum idev1alpha1.WorkspaceBackupSummary
	for i := range backups {
		b := &backups[i]
		if b.Spec.Workspace != workspace {
			continue
		}
		switch b.Status.Phase {
		case idev1alpha1.BackupCompleted:
			if b.Status.StartTime != nil && (sum.LastSuccessTime == nil || b.Status.StartTime.After(sum.LastSuccessTime.Time)) {
				sum.LastSuccessTime = b.Status.StartTime.DeepCopy()
			}
		case idev1alpha1.BackupFailed:
			if b.Status.EndTime != nil && (sum.LastFailureTime == nil || b.Status.EndTime.After(sum.LastFailureTime.Time)) {
				sum.LastFailureTime, sum.LastFailureMessage = b.Status.EndTime.DeepCopy(), b.Status.Message
			}
		default:
			sum.Active = sum.Active || b.DeletionTimestamp.IsZero()
		}
	}
	if sum.LastSuccessTime != nil && sum.LastFailureTime != nil && !sum.LastFailureTime.After(sum.LastSuccessTime.Time) {
		sum.LastFailureTime, sum.LastFailureMessage = nil, ""
	}
	return sum
}

func (r *BackupReconciler) setTargetStatus(ctx context.Context, s *backupState, st *idev1alpha1.BackupTargetStatus) error {
	if equality.Semantic.DeepEqual(s.user.Status.Backup, st) {
		return nil
	}
	orig := s.user.DeepCopy()
	s.user.Status.Backup = st
	if err := r.Status().Patch(ctx, s.user, client.MergeFrom(orig)); err != nil {
		return fmt.Errorf("writing the state of the backup target: %w", err)
	}
	return nil
}

func (r *BackupReconciler) setBackupStatus(ctx context.Context, b *idev1alpha1.WorkspaceBackup,
	change func(*idev1alpha1.WorkspaceBackupStatus)) error {
	orig := b.DeepCopy()
	change(&b.Status)
	if equality.Semantic.DeepEqual(orig.Status, b.Status) {
		return nil
	}
	if err := r.Status().Patch(ctx, b, client.MergeFrom(orig)); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("writing the status of the backup %s: %w", b.Name, err)
	}
	return nil
}

func (r *BackupReconciler) setRestoreStatus(ctx context.Context, ws *idev1alpha1.Workspace, phase idev1alpha1.RestorePhase, message string) error {
	next := &idev1alpha1.RestoreStatus{Phase: phase, Message: message}
	if equality.Semantic.DeepEqual(ws.Status.Restore, next) {
		return nil
	}
	orig := ws.DeepCopy()
	patched := ws.DeepCopy()
	patched.Status.Restore = next
	if err := r.Status().Patch(ctx, patched, client.MergeFrom(orig)); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("writing the restore status of %s: %w", ws.Name, err)
	}
	ws.Status.Restore = next
	return nil
}

func (r *BackupReconciler) deleteJob(ctx context.Context, job *batchv1.Job) error {
	err := r.Delete(ctx, job, client.PropagationPolicy(metav1.DeletePropagationBackground), client.Preconditions{UID: &job.UID})
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("deleting Job %s: %w", job.Name, err)
	}
	return nil
}

// dropBackup deletes a WorkspaceBackup and its finalizer; it never touches the bucket.
func (r *BackupReconciler) dropBackup(ctx context.Context, b *idev1alpha1.WorkspaceBackup) error {
	if b.DeletionTimestamp.IsZero() {
		if err := r.Delete(ctx, b, client.Preconditions{UID: &b.UID}); err != nil {
			return client.IgnoreNotFound(err)
		}
	}
	if !controllerutil.ContainsFinalizer(b, idev1alpha1.FinalizerCleanup) {
		return nil
	}
	orig := b.DeepCopy()
	controllerutil.RemoveFinalizer(b, idev1alpha1.FinalizerCleanup)
	return client.IgnoreNotFound(r.Patch(ctx, b, client.MergeFrom(orig)))
}

// dropBackups drops the backups that match and forgets them.
func (r *BackupReconciler) dropBackups(ctx context.Context, s *backupState, match func(*idev1alpha1.WorkspaceBackup) bool) error {
	for i := len(s.backups) - 1; i >= 0; i-- {
		if !match(&s.backups[i]) {
			continue
		}
		if err := r.dropBackup(ctx, &s.backups[i]); err != nil {
			return err
		}
		s.backups = slices.Delete(s.backups, i, i+1)
	}
	return nil
}

// releaseDeleted lets deleted backups go without touching the bucket.
func (r *BackupReconciler) releaseDeleted(ctx context.Context, s *backupState) error {
	return r.dropBackups(ctx, s, func(b *idev1alpha1.WorkspaceBackup) bool { return !b.DeletionTimestamp.IsZero() })
}

func (r *BackupReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// userOfBackupSecret maps a backup target Secret, or its copy, to its user.
func (r *BackupReconciler) userOfBackupSecret(ctx context.Context, obj client.Object) []reconcile.Request {
	if r.CredentialNamespace != "" && obj.GetNamespace() == r.CredentialNamespace {
		if username, ok := naming.UsernameFromBackupCredentialSecret(obj.GetName()); ok {
			return []reconcile.Request{{Name: username}}
		}
		return nil
	}
	if managedByOperator(obj) && obj.GetName() == naming.BackupCredentialCopyName {
		return userFromNamespacedObject(ctx, obj)
	}
	return nil
}

// SetupWithManager registers the reconciler: one request per user, woken up by the user, its
// backup target, backups, workspaces and backup Jobs.
func (r *BackupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&idev1alpha1.WorkspaceUser{}).
		Watches(&idev1alpha1.WorkspaceBackup{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&idev1alpha1.Workspace{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject)).
		Watches(&batchv1.Job{}, handler.EnqueueRequestsFromMapFunc(userFromNamespacedObject), ctrlbuilder.WithPredicates(managed)).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.userOfBackupSecret)).
		Named("backup").
		Complete(r)
}
