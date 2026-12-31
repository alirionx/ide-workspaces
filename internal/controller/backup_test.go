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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/backup"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

var testBackupOptions = wsbuilder.BackupOptions{
	Image: "restic:test", Timeout: 2 * time.Hour, Retention: wsbuilder.BackupRetention{Daily: 7, Weekly: 4, Monthly: 6},
	AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("10.9.0.0/16")},
}

// testClock is the real time plus an offset that tests move forward.
type testClock struct{ offset atomic.Int64 }

var backupClock testClock

func (c *testClock) now() time.Time          { return time.Now().Add(time.Duration(c.offset.Load())) }
func (c *testClock) advance(d time.Duration) { c.offset.Add(int64(d)) }

const (
	snapA = "aaaaaaaaaaaaaaaa"
	snapB = "bbbbbbbbbbbbbbbb"
	snapC = "cccccccccccccccc"
)

// testMaxListed replaces backup.MaxListed, so a test reaches it with two pages.
const testMaxListed = 40

func testTarget() *backup.Target {
	return &backup.Target{
		ID: backup.NewID(), Revision: backup.NewID(), Endpoint: "https://s3.example.com", Bucket: "backups", Prefix: "p",
		AccessKey: "access-example", SecretKey: "secret-example", Password: "password-example", Create: true,
	}
}

func targetSecret(t *testing.T, username string, target *backup.Target) *corev1.Secret {
	t.Helper()
	data, err := backup.Encode(target)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{
		Name: naming.BackupCredentialSecretName(username), Namespace: testBackupNamespace,
		Data: map[string][]byte{backup.DataKey: data},
	}
}

// waitJob waits for the only backup Job of a namespace.
func waitJob(t *testing.T, namespace, name string) *batchv1.Job {
	t.Helper()
	job := &batchv1.Job{}
	eventually(t, "Job "+name, func() error { return get(job, namespace, name) })
	if n := len(backupJobs(t, namespace)); n != 1 {
		t.Fatalf("%d backup Jobs at once, want one", n)
	}
	return job
}

func backupJobs(t *testing.T, namespace string) []batchv1.Job {
	t.Helper()
	jobs := &batchv1.JobList{}
	if err := k8s.List(context.Background(), jobs, client.InNamespace(namespace), client.HasLabels{naming.LabelBackupJob}); err != nil {
		t.Fatal(err)
	}
	return jobs.Items
}

// finishJob does what the kubelet and the Job controller do: a pod with a termination message and
// the Job's conditions. Reports that start with "failed" fail the Job.
func finishJob(t *testing.T, job *batchv1.Job, report string) {
	t.Helper()
	ctx := context.Background()
	pod := &corev1.Pod{
		Name: string(job.UID), Namespace: job.Namespace,
		Labels: map[string]string{batchv1.ControllerUidLabel: string(job.UID)},
		Spec:   *job.Spec.Template.Spec.DeepCopy(), // refused unless the Job meets Pod Security restricted
	}
	create(t, pod)
	pod.Status = corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{{
		Name: "restic", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: report}},
	}}}
	if err := k8s.Status().Update(ctx, pod); err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	condition := func(kind batchv1.JobConditionType) batchv1.JobCondition {
		return batchv1.JobCondition{Type: kind, Status: corev1.ConditionTrue, LastTransitionTime: now}
	}
	job.Status = batchv1.JobStatus{StartTime: &now, UncountedTerminatedPods: &batchv1.UncountedTerminatedPods{}}
	if strings.HasPrefix(report, "failed") || report == "" {
		job.Status.Failed = 1
		job.Status.Conditions = []batchv1.JobCondition{condition(batchv1.JobFailureTarget), condition(batchv1.JobFailed)}
	} else {
		job.Status.Succeeded, job.Status.CompletionTime = 1, &now
		job.Status.Conditions = []batchv1.JobCondition{condition(batchv1.JobSuccessCriteriaMet), condition(batchv1.JobComplete)}
	}
	if err := k8s.Status().Update(ctx, job); err != nil {
		t.Fatalf("finishing Job %s: %v", job.Name, err)
	}
	eventually(t, "Job "+job.Name+" evaluated", func() error {
		current := &batchv1.Job{}
		if err := get(current, job.Namespace, job.Name); apierrors.IsNotFound(err) || (err == nil && current.UID != job.UID) {
			return nil
		}
		return fmt.Errorf("the Job still exists")
	})
}

func waitTarget(t *testing.T, username string, phase idev1alpha1.BackupTargetPhase) *idev1alpha1.BackupTargetStatus {
	t.Helper()
	user := &idev1alpha1.WorkspaceUser{}
	eventually(t, "backup target "+string(phase), func() error {
		if err := get(user, "", username); err != nil {
			return err
		}
		if user.Status.Backup == nil || user.Status.Backup.Phase != phase {
			return fmt.Errorf("target status %+v", user.Status.Backup)
		}
		return nil
	})
	return user.Status.Backup
}

func waitBackup(t *testing.T, namespace, name string, phase idev1alpha1.BackupPhase) *idev1alpha1.WorkspaceBackup {
	t.Helper()
	b := &idev1alpha1.WorkspaceBackup{}
	eventually(t, "backup "+name+" "+string(phase), func() error {
		if err := get(b, namespace, name); err != nil {
			return err
		}
		if b.Status.Phase != phase {
			return fmt.Errorf("status %+v", b.Status)
		}
		return nil
	})
	return b
}

func waitNoBackup(t *testing.T, namespace, name string) {
	t.Helper()
	eventually(t, "backup "+name+" gone", func() error {
		if err := get(&idev1alpha1.WorkspaceBackup{}, namespace, name); !apierrors.IsNotFound(err) {
			return fmt.Errorf("get: %v", err)
		}
		return nil
	})
}

// readyUser creates a user with a checked backup target.
func readyUser(t *testing.T, name string) string {
	t.Helper()
	namespace := createUser(t, name).Status.Namespace
	create(t, targetSecret(t, name, testTarget()))
	finishJob(t, waitJob(t, namespace, naming.BackupCheckJobName), "total 0\nok")
	waitTarget(t, name, idev1alpha1.BackupTargetReady)
	return namespace
}

// backupWorkspace creates a workspace and waits for its volume; it stays stopped unless running.
func backupWorkspace(t *testing.T, owner, name string, running bool) *idev1alpha1.Workspace {
	t.Helper()
	ws := newWorkspace(owner, name, "none")
	ws.Spec.Running = running
	create(t, ws)
	eventually(t, "home volume", func() error {
		return get(&corev1.PersistentVolumeClaim{}, ws.Namespace, naming.HomePVCName(name))
	})
	return ws
}

func manualBackup(t *testing.T, owner, workspace string) *idev1alpha1.WorkspaceBackup {
	t.Helper()
	b := newBackup(owner, workspace, backup.NewID()[:12], idev1alpha1.BackupManual)
	create(t, b)
	return b
}

// TestBackupTarget_FP14_F_03 checks a new target, imports the snapshots of its repository page by
// page (FP14-F-04), checks changed keys again, and forgets everything with the target without a
// Job that touches the bucket.
func TestBackupTarget_FP14_F_03(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	ns := createUser(t, "btarget").Status.Namespace
	target := testTarget()
	secret := targetSecret(t, "btarget", target)
	create(t, secret)

	job := waitJob(t, ns, naming.BackupCheckJobName)
	copied := &corev1.Secret{}
	if err := get(copied, ns, naming.BackupCredentialCopyName); err != nil || string(copied.Data[backup.EnvSecretKey]) != target.SecretKey {
		t.Fatalf("copy: %v", err)
	}
	if err := get(&networkingv1.NetworkPolicy{}, ns, naming.BackupNetworkPolicyName); err != nil {
		t.Fatal(err)
	}
	finishJob(t, job, "total 31\nfound "+snapA+" 2026-12-20T03:00:00Z manual 5 web\nfound "+snapB+
		" 2026-12-21T03:00:00Z scheduled 7 web\nfound "+snapC+" 2026-12-21T03:00:00Z manual 7 Not_A_Workspace\nok")
	job = waitJob(t, ns, naming.BackupCheckJobName)
	if job.Annotations[wsbuilder.AnnotationBackupOffset] != "30" {
		t.Fatalf("second page: %v", job.Annotations)
	}
	finishJob(t, job, "total 31\nfound "+snapA+" 2026-12-20T03:00:00Z manual 5 web\nok")
	waitTarget(t, "btarget", idev1alpha1.BackupTargetReady)
	b := waitBackup(t, ns, naming.BackupName("web", naming.BackupSnapshotSuffix(snapB)), idev1alpha1.BackupCompleted)
	if b.Status.SnapshotID != snapB || b.Status.Size != 7 || b.Spec.Trigger != idev1alpha1.BackupScheduled ||
		!b.Status.StartTime.Equal(&metav1.Time{Time: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)}) {
		t.Fatalf("imported backup: %+v", b)
	}
	list := &idev1alpha1.WorkspaceBackupList{}
	if err := k8s.List(ctx, list, client.InNamespace(ns)); err != nil || len(list.Items) != 2 {
		t.Fatalf("%d backups, %v", len(list.Items), err)
	}

	// Changed keys are checked again; the message never holds a secret (hard rule 10).
	target.SecretKey, target.Revision = "another-secret", backup.NewID()
	data, err := backup.Encode(target)
	if err != nil {
		t.Fatal(err)
	}
	update(t, secret, func() { secret.Data[backup.DataKey] = data })
	waitTarget(t, "btarget", idev1alpha1.BackupTargetChecking)
	finishJob(t, waitJob(t, ns, naming.BackupCheckJobName), "failed 1\nsomething with another-secret and password-example")
	st := waitTarget(t, "btarget", idev1alpha1.BackupTargetFailed)
	if strings.Contains(st.Message, "another-secret") || strings.Contains(st.Message, "password-example") || !strings.Contains(st.Message, "[hidden]") {
		t.Fatalf("message %q", st.Message)
	}

	// A damaged Secret pauses the backups and keeps their list.
	update(t, secret, func() { secret.Data[backup.DataKey] = []byte("{") })
	consistently(t, "backups of a damaged target stay", func() error {
		return get(&idev1alpha1.WorkspaceBackup{}, ns, b.Name)
	})

	if err := k8s.Delete(ctx, secret); err != nil {
		t.Fatal(err)
	}
	waitNoBackup(t, ns, b.Name)
	eventually(t, "nothing of the target left", func() error {
		user := &idev1alpha1.WorkspaceUser{}
		if err := get(user, "", "btarget"); err != nil || user.Status.Backup != nil {
			return fmt.Errorf("status %+v, %v", user.Status.Backup, err)
		}
		if err := get(copied, ns, naming.BackupCredentialCopyName); !apierrors.IsNotFound(err) {
			return fmt.Errorf("copy: %v", err)
		}
		if err := get(&networkingv1.NetworkPolicy{}, ns, naming.BackupNetworkPolicyName); !apierrors.IsNotFound(err) {
			return fmt.Errorf("policy: %v", err)
		}
		return nil
	})
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("a Job runs without a target: %s", jobs[0].Name)
	}
}

// TestBackupImportLimit_FP14_F_04 stops at the largest number of listed backups, says so, and asks for
// no further page.
func TestBackupImportLimit_FP14_F_04(t *testing.T) {
	requireEnvtest(t)
	ns := createUser(t, "bmany").Status.Namespace
	create(t, targetSecret(t, "bmany", testTarget()))
	page := func(first int) string {
		var b strings.Builder
		b.WriteString("total 100000\n")
		for i := range backup.PageSize {
			fmt.Fprintf(&b, "found %08x00000000 2026-12-20T03:00:00Z manual 5 web\n", first+i)
		}
		return b.String() + "ok"
	}
	finishJob(t, waitJob(t, ns, naming.BackupCheckJobName), page(0))
	finishJob(t, waitJob(t, ns, naming.BackupCheckJobName), page(backup.PageSize))
	st := waitTarget(t, "bmany", idev1alpha1.BackupTargetReady)
	if st.Message != "the bucket holds 100000 backups; only 40 are listed" {
		t.Errorf("message %q", st.Message)
	}
	list := &idev1alpha1.WorkspaceBackupList{}
	if err := k8s.List(context.Background(), list, client.InNamespace(ns)); err != nil || len(list.Items) != testMaxListed {
		t.Errorf("%d backups, %v", len(list.Items), err)
	}
}

// TestBackupNetworksClosed_FP14_F_13: without allowed networks the policy of earlier ones goes.
func TestBackupNetworksClosed_FP14_F_13(t *testing.T) {
	requireEnvtest(t)
	const username = "bclosed"
	ns := naming.Namespace(username)
	create(t, &corev1.Namespace{Name: ns})
	target := testTarget()
	s := &backupState{namespace: ns, target: target, now: time.Now(), user: &idev1alpha1.WorkspaceUser{Name: username}}
	s.user.Status.Backup = &idev1alpha1.BackupTargetStatus{TargetID: target.ID, Revision: target.Revision, Phase: idev1alpha1.BackupTargetReady}
	policy := func() error { return get(&networkingv1.NetworkPolicy{}, ns, naming.BackupNetworkPolicyName) }

	r := &BackupReconciler{Client: k8s, Options: testBackupOptions}
	if err := r.syncTarget(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if err := policy(); err != nil {
		t.Fatal(err)
	}
	r.Options.AllowedCIDRs = nil
	for range 2 {
		if err := r.syncTarget(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		if err := policy(); !apierrors.IsNotFound(err) {
			t.Fatalf("policy: %v", err)
		}
	}
}

// TestBackup_FP14_F_06 backs up a running and a stopped workspace one after the other, and holds
// back the start of the stopped one until its backup is done.
func TestBackup_FP14_F_06(t *testing.T) {
	requireEnvtest(t)
	ns := readyUser(t, "bwrite")
	running := backupWorkspace(t, "bwrite", "web", true)
	stopped := backupWorkspace(t, "bwrite", "api", false)
	deploy := waitReplicas(t, running, 1)
	create(t, &corev1.Pod{
		Name: "web-pod", Namespace: ns, Labels: deploy.Spec.Template.Labels, Spec: deploy.Spec.Template.Spec,
	})

	first := manualBackup(t, "bwrite", "web")
	job := waitJob(t, ns, naming.BackupJobName(first.Name))
	if job.Spec.Template.Spec.Affinity == nil {
		t.Error("the backup of a running workspace is not bound to its node")
	}
	waitBackup(t, ns, first.Name, idev1alpha1.BackupRunning)
	second := manualBackup(t, "bwrite", "api")
	eventually(t, "active backup in the summary", func() error {
		getWorkspace(t, stopped)
		if stopped.Status.Backup == nil || !stopped.Status.Backup.Active {
			return fmt.Errorf("summary %+v", stopped.Status.Backup)
		}
		return nil
	})
	waitJob(t, ns, naming.BackupJobName(first.Name)) // still the only one
	if d := waitReplicas(t, running, 1); d == nil {
		t.Fatal("the running workspace has no Deployment")
	}

	finishJob(t, job, "snapshot "+snapA+"\nsize 42\nunreadable 2\nok")
	done := waitBackup(t, ns, first.Name, idev1alpha1.BackupCompleted)
	if done.Status.SnapshotID != snapA || done.Status.Size != 42 || !strings.Contains(done.Status.Message, "2 file(s)") || done.Status.EndTime == nil {
		t.Fatalf("status %+v", done.Status)
	}

	job = waitJob(t, ns, naming.BackupJobName(second.Name))
	if job.Spec.Template.Spec.Affinity != nil {
		t.Error("the backup of a stopped workspace waits for a pod")
	}
	update(t, stopped, func() { stopped.Spec.Running = true })
	waitCondition(t, stopped, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonWaitingForBackup)
	waitReplicas(t, stopped, 0)
	finishJob(t, job, "failed 1\nFatal: Access Denied")
	waitReplicas(t, stopped, 1)
	if b := waitBackup(t, ns, second.Name, idev1alpha1.BackupFailed); !strings.Contains(b.Status.Message, "access denied") {
		t.Fatalf("message %q", b.Status.Message)
	}
	eventually(t, "summaries", func() error {
		getWorkspace(t, stopped)
		getWorkspace(t, running)
		s, r := stopped.Status.Backup, running.Status.Backup
		if s == nil || s.Active || s.LastFailureTime == nil || s.LastFailureMessage == "" || r == nil || r.LastSuccessTime == nil || r.LastFailureTime != nil {
			return fmt.Errorf("stopped %+v, running %+v", s, r)
		}
		return nil
	})
}

// TestBackupFailures_FP14_F_05: a backup without workspace fails, and one whose Job vanished does
// not run forever.
func TestBackupFailures_FP14_F_05(t *testing.T) {
	requireEnvtest(t)
	ns := readyUser(t, "bfail")
	backupWorkspace(t, "bfail", "web", false)
	missing := manualBackup(t, "bfail", "nothing")
	if b := waitBackup(t, ns, missing.Name, idev1alpha1.BackupFailed); !strings.Contains(b.Status.Message, "does not exist") {
		t.Fatalf("message %q", b.Status.Message)
	}
	lost := manualBackup(t, "bfail", "web")
	job := waitJob(t, ns, naming.BackupJobName(lost.Name))
	waitBackup(t, ns, lost.Name, idev1alpha1.BackupRunning)
	if err := k8s.Delete(context.Background(), job, client.PropagationPolicy(metav1.DeletePropagationBackground)); err != nil {
		t.Fatal(err)
	}
	if b := waitBackup(t, ns, lost.Name, idev1alpha1.BackupFailed); !strings.Contains(b.Status.Message, "interrupted") {
		t.Fatalf("message %q", b.Status.Message)
	}
}

// TestBackupDeletion_FP14_F_09 deletes a snapshot only with the confirmation annotation, and keeps
// the backup listed until the snapshot is gone.
func TestBackupDeletion_FP14_F_09(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	ns := readyUser(t, "bdel")
	backupWorkspace(t, "bdel", "web", false)
	write := func(id string) *idev1alpha1.WorkspaceBackup {
		b := manualBackup(t, "bdel", "web")
		finishJob(t, waitJob(t, ns, naming.BackupJobName(b.Name)), "snapshot "+id+"\nsize 1\nok")
		return waitBackup(t, ns, b.Name, idev1alpha1.BackupCompleted)
	}
	kept, removed := write(snapA), write(snapB)

	if err := k8s.Delete(ctx, kept); err != nil {
		t.Fatal(err)
	}
	waitNoBackup(t, ns, kept.Name)
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("a delete without confirmation started %s", jobs[0].Name)
	}

	update(t, removed, func() {
		removed.Annotations = map[string]string{idev1alpha1.AnnotationDeleteData: "true"}
	})
	if err := k8s.Delete(ctx, removed); err != nil {
		t.Fatal(err)
	}
	job := waitJob(t, ns, naming.ForgetJobName(removed.Name))
	if env := job.Spec.Template.Spec.Containers[0].Env; env[len(env)-1].Value != snapB {
		t.Fatalf("env %v", env)
	}
	if err := get(removed, ns, removed.Name); err != nil {
		t.Fatalf("the backup is gone before its snapshot: %v", err)
	}
	finishJob(t, job, "ok")
	waitNoBackup(t, ns, removed.Name)
}

// TestBackupSchedule_FP14_F_07 makes up a missed run once, skips a workspace that did not run
// since, and applies the retention to scheduled backups only (FP14-F-08).
func TestBackupSchedule_FP14_F_07(t *testing.T) {
	requireEnvtest(t)
	ns := readyUser(t, "bplan")
	ws := backupWorkspace(t, "bplan", "web", false)
	manual := manualBackup(t, "bplan", "web")
	finishJob(t, waitJob(t, ns, naming.BackupJobName(manual.Name)), "snapshot "+snapA+"\nsize 1\nok")
	waitBackup(t, ns, manual.Name, idev1alpha1.BackupCompleted)

	advance := func(d time.Duration) {
		t.Helper()
		backupClock.advance(d)
		user := &idev1alpha1.WorkspaceUser{}
		if err := get(user, "", "bplan"); err != nil {
			t.Fatal(err)
		}
		// Any change makes the operator look at the user again.
		update(t, user, func() { user.Annotations = map[string]string{"test/wake": backup.NewID()} })
	}
	planned := func(after time.Time) time.Time {
		t.Helper()
		var next time.Time
		eventually(t, "next backup", func() error {
			getWorkspace(t, ws)
			if ws.Status.Backup == nil || ws.Status.Backup.NextTime == nil || !ws.Status.Backup.NextTime.After(after) {
				return fmt.Errorf("summary %+v", ws.Status.Backup)
			}
			next = ws.Status.Backup.NextTime.UTC()
			return nil
		})
		return next
	}
	update(t, ws, func() {
		ws.Spec.Running = true
		ws.Spec.BackupSchedule = &idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupDaily, Hour: 3}
	})
	next := planned(time.Time{})
	if next.Hour() != 3 {
		t.Fatalf("next backup at %v", next)
	}

	// The operator was down for three days: one backup, not three.
	advance(72 * time.Hour)
	name := naming.BackupName("web", naming.BackupTimeSuffix(next))
	finishJob(t, waitJob(t, ns, naming.BackupJobName(name)), "snapshot "+snapB+"\nsize 1\nkept "+snapB+"\nok")
	b := waitBackup(t, ns, name, idev1alpha1.BackupCompleted)
	if b.Spec.Trigger != idev1alpha1.BackupScheduled {
		t.Fatalf("trigger %s", b.Spec.Trigger)
	}
	next = planned(next.Add(48 * time.Hour))
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("a second backup for the missed runs: %s", jobs[0].Name)
	}

	// The next run drops the scheduled backup the retention removed, never the manual one.
	advance(24 * time.Hour)
	second := naming.BackupName("web", naming.BackupTimeSuffix(next))
	finishJob(t, waitJob(t, ns, naming.BackupJobName(second)), "snapshot "+snapC+"\nsize 1\nkept "+snapC+"\nok")
	waitBackup(t, ns, second, idev1alpha1.BackupCompleted)
	waitNoBackup(t, ns, name)
	if err := get(&idev1alpha1.WorkspaceBackup{}, ns, manual.Name); err != nil {
		t.Fatalf("the manual backup is gone: %v", err)
	}

	// Stopped, and it did not run since the last backup: nothing to back up.
	update(t, ws, func() { ws.Spec.Running = false })
	waitCondition(t, ws, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonPodStopped)
	last := planned(next)
	advance(24 * time.Hour)
	planned(last)
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("an unchanged workspace is backed up: %s", jobs[0].Name)
	}

	// Unused data goes weekly.
	update(t, ws, func() { ws.Spec.BackupSchedule = nil })
	advance(4 * 24 * time.Hour)
	finishJob(t, waitJob(t, ns, naming.BackupPruneJobName), "ok")
	consistently(t, "one prune per week", func() error {
		if jobs := backupJobs(t, ns); len(jobs) != 0 {
			return fmt.Errorf("Job %s", jobs[0].Name)
		}
		return nil
	})
}

// TestRestore_FP14_F_10 starts a workspace created from a backup only after the restore, and never
// after a failed one.
func TestRestore_FP14_F_10(t *testing.T) {
	requireEnvtest(t)
	ns := readyUser(t, "brest")
	backupWorkspace(t, "brest", "old", false)
	b := manualBackup(t, "brest", "old")
	finishJob(t, waitJob(t, ns, naming.BackupJobName(b.Name)), "snapshot "+snapA+"\nsize 1\nok")
	waitBackup(t, ns, b.Name, idev1alpha1.BackupCompleted)

	restore := func(name, from string) *idev1alpha1.Workspace {
		ws := newWorkspace("brest", name, "none")
		ws.Spec.RestoreFrom = &idev1alpha1.RestoreSource{Backup: from}
		create(t, ws)
		return ws
	}
	noDeployment := func(ws *idev1alpha1.Workspace) {
		t.Helper()
		consistently(t, "no Deployment", func() error {
			if _, err := deploymentOf(ws); !apierrors.IsNotFound(err) {
				return fmt.Errorf("Deployment: %v", err)
			}
			return nil
		})
	}

	good := restore("new", b.Name)
	job := waitJob(t, ns, naming.RestoreJobName("new"))
	waitPhase(t, good, idev1alpha1.PhaseRestoring)
	noDeployment(good)
	finishJob(t, job, "ok")
	waitReplicas(t, good, 1)

	bad := restore("bad", b.Name)
	finishJob(t, waitJob(t, ns, naming.RestoreJobName("bad")), "failed 1\nFatal: write /x: no space left on device")
	waitCondition(t, bad, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonRestoreFailed)
	waitPhase(t, bad, idev1alpha1.PhaseFailed)
	noDeployment(bad)

	unknown := restore("unknown", "old-000000000000")
	waitCondition(t, unknown, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonRestoreFailed)
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("Job %s for an unknown backup", jobs[0].Name)
	}
}

// TestBackupsOfDeletedUser_FP14: the finalizers of backups never block the namespace of a deleted
// user, and no Job touches the bucket.
func TestBackupsOfDeletedUser_FP14(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	ns := readyUser(t, "bgone")
	b := newBackup("bgone", "web", snapA[:12], idev1alpha1.BackupManual)
	b.Spec.Imported = &idev1alpha1.ImportedSnapshot{SnapshotID: snapA, Time: metav1.Now()}
	b.Annotations = map[string]string{idev1alpha1.AnnotationDeleteData: "true"}
	create(t, b)
	waitBackup(t, ns, b.Name, idev1alpha1.BackupCompleted)
	user := &idev1alpha1.WorkspaceUser{}
	if err := get(user, "", "bgone"); err != nil {
		t.Fatal(err)
	}
	if err := k8s.Delete(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := k8s.Delete(ctx, b); err != nil { // as the namespace controller does
		t.Fatal(err)
	}
	waitNoBackup(t, ns, b.Name)
	if jobs := backupJobs(t, ns); len(jobs) != 0 {
		t.Fatalf("Job %s for a deleted user", jobs[0].Name)
	}
}

// TestBackupEvaluate_FP14_F_06 covers the ends of a Job without a report.
func TestBackupEvaluate_FP14_F_06(t *testing.T) {
	failed := func(reason string) *batchv1.Job {
		return &batchv1.Job{Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{
			Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: reason,
		}}}}
	}
	terminated := func(reason, message string) []corev1.Pod {
		return []corev1.Pod{{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: reason, Message: message}},
		}}}}}
	}
	tests := []struct {
		name     string
		job      *batchv1.Job
		pods     []corev1.Pod
		finished bool
		want     string
	}{
		{"deadline", failed(batchv1.JobReasonDeadlineExceeded), nil, true, "did not finish within 2h"},
		{"out of memory", failed("PodFailurePolicy"), terminated("OOMKilled", ""), true, "out of memory"},
		{"killed", failed("BackoffLimitExceeded"), terminated("Error", ""), true, "without a result"},
		{"image", &batchv1.Job{}, []corev1.Pod{{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
			waiting("restic", "ImagePullBackOff", "not found")}}}}, true, "cannot be pulled"},
		{"no node", &batchv1.Job{}, []corev1.Pod{{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "0/1 nodes",
		}}}}}, false, "waiting for a node: 0/1 nodes"},
		{"running", &batchv1.Job{}, []corev1.Pod{{}}, false, ""},
	}
	r := &BackupReconciler{Options: testBackupOptions}
	for _, tt := range tests {
		_, message, finished := r.result(testTarget(), tt.job, tt.pods)
		if finished != tt.finished || !strings.Contains(message, tt.want) || (tt.want == "") != (message == "") {
			t.Errorf("%s: %q, finished %v", tt.name, message, finished)
		}
	}
	if !controllerutil.ContainsFinalizer(newBackup("a", "web", "x", idev1alpha1.BackupManual), idev1alpha1.FinalizerCleanup) {
		t.Error("a backup without finalizer would vanish before its snapshot")
	}
}
