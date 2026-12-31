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

package builder

import (
	"net/netip"
	"strconv"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	networkingv1ac "k8s.io/client-go/applyconfigurations/networking/v1"

	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// BackupAction is what a backup Job does; it is the value of the label naming.LabelBackupJob.
type BackupAction string

// Actions of the backup Jobs (FP-14, ADR-0022).
const (
	// BackupCheck opens the repository, creates it if allowed, and lists its snapshots.
	BackupCheck BackupAction = "check"
	// BackupWrite backs up a home volume; after a scheduled backup it applies the retention.
	BackupWrite BackupAction = "backup"
	// BackupRestore fills a new home volume.
	BackupRestore BackupAction = "restore"
	// BackupForget deletes one snapshot.
	BackupForget BackupAction = "forget"
	// BackupPrune removes unused data from the bucket.
	BackupPrune BackupAction = "prune"
)

// Annotations of a backup Job that tell the operator what its report refers to.
const (
	// AnnotationBackup is the WorkspaceBackup of a backup or forget Job.
	AnnotationBackup = "ide.appscape.xyz/backup"
	// AnnotationBackupRevision is the revision of the target the Job uses.
	AnnotationBackupRevision = "ide.appscape.xyz/backup-target-revision"
	// AnnotationBackupOffset is how many snapshots a check skipped.
	AnnotationBackupOffset = "ide.appscape.xyz/backup-list-offset"
)

const (
	// BackupContainerName is the container of the backup Jobs.
	BackupContainerName = "restic"
	tmpVolume           = "tmp"
	tmpDir              = "/tmp"
	hostnameTopology    = "kubernetes.io/hostname"
)

// backupPrelude starts every backup script. The report goes into the termination message, restic's
// messages into the container log. restic repeats failed requests for up to 15 minutes, so probe
// opens the repository with a short time limit first; the cause is in the message it repeated.
const backupPrelude = `set -u
report="$TMPDIR/report"
err="$TMPDIR/stderr"
: >"$report"
: >"$err"
if [ -n "${BACKUP_CA_PEM:-}" ]; then
  { cat /etc/ssl/certs/ca-certificates.crt; printf '\n%s\n' "$BACKUP_CA_PEM"; } >"$TMPDIR/ca.crt" 2>/dev/null
  export RESTIC_CACERT="$TMPDIR/ca.crt"
fi
finish() {
  cat "$err" >&2
  cat "$report" >"${REPORT_FILE:-/dev/termination-log}"
  exit "$1"
}
fail() {
  { echo "failed $1"; tail -n 8 "$err" | cut -c 1-400; } >"$report"
  finish 1
}
probe() { timeout -k 10 40 restic cat config >/dev/null 2>"$err"; }
`

// backupCheckScript opens the repository and reports one page of its snapshots, the newest first,
// starting after $LIST_OFFSET. Listing takes a lock, so it also proves that the keys may write.
var backupCheckScript = backupPrelude + `probe
code=$?
if [ "$code" = 10 ] && [ "${BACKUP_CREATE:-}" = true ]; then
  timeout -k 10 120 restic init >/dev/null 2>"$err"
  code=$?
fi
[ "$code" = 0 ] || fail "$code"
timeout -k 10 600 restic snapshots --json --tag ide-workspaces >"$TMPDIR/list" 2>"$err" || fail $?
sed 's/},{"time":/},\
{"time":/g' "$TMPDIR/list" | tac | awk -v offset="$LIST_OFFSET" -v page=` + strconv.Itoa(backup.PageSize) + ` '
  function text(key,  s) {
    if (!match($0, "\"" key "\":\"[^\"\\\\]*\"")) return ""
    s = substr($0, RSTART + length(key) + 4, RLENGTH - length(key) - 5)
    return s
  }
  function number(key) {
    if (!match($0, "\"" key "\":[0-9]+")) return 0
    return substr($0, RSTART + length(key) + 3, RLENGTH - length(key) - 3)
  }
  text("id") != "" {
    total++
    host = text("hostname")
    if (total <= offset || total > offset + page || host == "" || length(host) > 36) next
    trigger = index($0, "\"scheduled\"") ? "scheduled" : "manual"
    print "found", substr(text("id"), 1, 16), text("time"), trigger, number("total_bytes_processed"), host
  }
  END { print "total", total + 0; print "ok" }' >"$report"
finish 0
`

// backupWriteScript backs up $HOME, which is mounted read-only, without Docker's data, caches and
// the volume's lost+found (ADR-0022). Unreadable files (exit code 3) do not fail the backup. After
// a scheduled backup the retention drops older scheduled snapshots of the workspace and the
// remaining ones are reported (FP14-F-08); a failed retention does not fail the backup.
const backupWriteScript = backupPrelude + `probe || fail $?
restic backup "$HOME" --json --host "$BACKUP_WORKSPACE" --tag ide-workspaces --tag "$BACKUP_TRIGGER" \
  --exclude "$HOME/.local/share/docker" --exclude "$HOME/.cache" --exclude "$HOME/lost+found" \
  >"$TMPDIR/out" 2>"$err"
code=$?
id="$(sed -n 's/.*"message_type":"summary".*"snapshot_id":"\([0-9a-f]\{16\}\).*/\1/p' "$TMPDIR/out" | tail -n 1)"
if [ "$code" != 0 ] && [ "$code" != 3 ] || [ -z "$id" ]; then
  fail "$code"
fi
{
  echo "snapshot $id"
  echo "size $(sed -n 's/.*"message_type":"summary".*"total_bytes_processed":\([0-9]*\).*/\1/p' "$TMPDIR/out" | tail -n 1)"
  [ "$code" = 0 ] || echo "unreadable $(grep -c '"message_type":"error"' "$err")"
} >>"$report"
if [ "$BACKUP_TRIGGER" = scheduled ]; then
  if restic unlock >/dev/null 2>>"$err" &&
    restic forget --host "$BACKUP_WORKSPACE" --tag ide-workspaces,scheduled --group-by host \
      --keep-daily "$KEEP_DAILY" --keep-weekly "$KEEP_WEEKLY" --keep-monthly "$KEEP_MONTHLY" >/dev/null 2>>"$err" &&
    restic snapshots --json --host "$BACKUP_WORKSPACE" --tag ide-workspaces,scheduled >"$TMPDIR/list" 2>>"$err"; then
    grep -o '"id":"[0-9a-f]\{16\}' "$TMPDIR/list" | cut -d '"' -f 4 >"$TMPDIR/kept"
    # The report has room for 200; without the line the operator drops no backup from its list.
    [ "$(wc -l <"$TMPDIR/kept")" -gt 200 ] || echo "kept $(tr '\n' ' ' <"$TMPDIR/kept")" >>"$report"
  else
    echo "retention-failed $(tail -n 1 "$err" | cut -c 1-300)" >>"$report"
  fi
fi
echo ok >>"$report"
finish 0
`

// backupRestoreScript restores a snapshot's home into $HOME, only while that is empty
// (FP14-F-10).
const backupRestoreScript = backupPrelude + `if [ -n "$(ls -A "$HOME" | grep -vx 'lost+found')" ]; then
  fail 90
fi
probe || fail $?
restic restore "$BACKUP_SNAPSHOT:/home/coder" --target "$HOME" >"$TMPDIR/out" 2>"$err" || fail $?
echo ok >>"$report"
finish 0
`

// backupForgetScript deletes a snapshot; one that is already gone counts as deleted (FP14-F-09).
const backupForgetScript = backupPrelude + `probe || fail $?
restic unlock >/dev/null 2>"$err"
restic forget "$BACKUP_SNAPSHOT" >"$TMPDIR/out" 2>"$err"
code=$?
if [ "$code" != 0 ] && ! grep -q 'no matching ID found' "$err" "$TMPDIR/out"; then
  fail "$code"
fi
echo ok >>"$report"
finish 0
`

// backupPruneScript removes data no snapshot uses anymore (FP14-F-08).
const backupPruneScript = backupPrelude + `probe || fail $?
restic unlock >/dev/null 2>"$err"
restic prune >"$TMPDIR/out" 2>"$err" || fail $?
echo ok >>"$report"
finish 0
`

// BackupRetention is how many scheduled backups of a workspace stay (FP14-F-08).
type BackupRetention struct{ Daily, Weekly, Monthly int }

// BackupOptions are the operator settings of the backup Jobs (FP14-F-13).
type BackupOptions struct {
	// Image is the restic image; empty turns backups off.
	Image string
	// Resources of the Jobs' container.
	Resources corev1.ResourceRequirements
	// Timeout ends a Job that takes longer.
	Timeout   time.Duration
	Retention BackupRetention
	// AllowedCIDRs are private ranges with S3 servers, opened for the backup Jobs only.
	AllowedCIDRs []netip.Prefix
}

// BackupJobInput is everything a backup Job depends on besides the options.
type BackupJobInput struct {
	Name     string
	Username string
	Action   BackupAction
	// Revision of the target the Job uses.
	Revision string
	// Workspace whose home volume the Job mounts (backup, restore).
	Workspace string
	// WithWorkspacePod puts the Job on the node of the running workspace, where its
	// ReadWriteOnce volume is.
	WithWorkspacePod bool
	// Backup is the WorkspaceBackup the Job works for (backup, forget).
	Backup string
	// SnapshotID to restore or forget.
	SnapshotID string
	// Trigger of the backup, manual or scheduled.
	Trigger string
	// Offset skips snapshots already listed (check).
	Offset int32
}

// BackupJob builds a backup Job of a user namespace (FP14-F-06, ADR-0022): the restic image as
// UID 1000 under the Pod Security Standard restricted, without ServiceAccount token. The keys and
// the password come from the Secret ws-backup-credentials; the home is mounted read-only except
// for a restore. A Job never runs twice by itself, except when its pod was evicted.
func BackupJob(in BackupJobInput, opts BackupOptions) *batchv1ac.JobApplyConfiguration {
	labels := naming.UserLabels(in.Username)
	labels[naming.LabelBackupJob] = string(in.Action)
	if in.Workspace != "" {
		labels[naming.LabelBackupWorkspace] = in.Workspace
	}
	annotations := map[string]string{AnnotationBackupRevision: in.Revision}
	if in.Backup != "" {
		annotations[AnnotationBackup] = in.Backup
	}

	env := []*corev1ac.EnvVarApplyConfiguration{
		corev1ac.EnvVar().WithName("HOME").WithValue(homeDir),
		corev1ac.EnvVar().WithName("TMPDIR").WithValue(tmpDir),
		corev1ac.EnvVar().WithName("RESTIC_CACHE_DIR").WithValue(tmpDir + "/cache"),
	}
	add := func(name, value string) {
		env = append(env, corev1ac.EnvVar().WithName(name).WithValue(value))
	}
	var script string
	switch in.Action {
	case BackupCheck:
		script = backupCheckScript
		add("LIST_OFFSET", strconv.Itoa(int(in.Offset)))
		annotations[AnnotationBackupOffset] = strconv.Itoa(int(in.Offset))
	case BackupWrite:
		script = backupWriteScript
		add("BACKUP_WORKSPACE", in.Workspace)
		add("BACKUP_TRIGGER", in.Trigger)
		add("KEEP_DAILY", strconv.Itoa(opts.Retention.Daily))
		add("KEEP_WEEKLY", strconv.Itoa(opts.Retention.Weekly))
		add("KEEP_MONTHLY", strconv.Itoa(opts.Retention.Monthly))
	case BackupRestore:
		script = backupRestoreScript
		add("BACKUP_SNAPSHOT", in.SnapshotID)
	case BackupForget:
		script = backupForgetScript
		add("BACKUP_SNAPSHOT", in.SnapshotID)
	case BackupPrune:
		script = backupPruneScript
	}

	container := corev1ac.Container().
		WithName(BackupContainerName).
		WithImage(opts.Image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithCommand("/bin/sh", "-c", script).
		WithEnv(env...).
		WithEnvFrom(corev1ac.EnvFromSource().
			WithSecretRef(corev1ac.SecretEnvSource().WithName(naming.BackupCredentialCopyName))).
		WithResources(corev1ac.ResourceRequirements().
			WithRequests(opts.Resources.Requests).WithLimits(opts.Resources.Limits)).
		WithSecurityContext(containerSecurityContext().WithReadOnlyRootFilesystem(true)).
		WithVolumeMounts(corev1ac.VolumeMount().WithName(tmpVolume).WithMountPath(tmpDir))
	pod := corev1ac.PodSpec().
		WithRestartPolicy(corev1.RestartPolicyNever).
		// A deadline of its own takes the pod out of the quota of running workspaces, so users at
		// their limit can still back up (FP9-F-05). The Job's deadline ends it first.
		WithActiveDeadlineSeconds(int64((opts.Timeout + time.Minute).Seconds())).
		WithAutomountServiceAccountToken(false).
		WithEnableServiceLinks(false).
		WithSecurityContext(podSecurityContext()).
		WithVolumes(corev1ac.Volume().WithName(tmpVolume).WithEmptyDir(corev1ac.EmptyDirVolumeSource()))
	if in.Workspace != "" {
		container.WithVolumeMounts(homeMount().WithReadOnly(in.Action != BackupRestore))
		pod.WithVolumes(homeVolumeOf(in.Workspace))
	}
	if in.WithWorkspacePod {
		pod.WithAffinity(corev1ac.Affinity().WithPodAffinity(corev1ac.PodAffinity().
			WithRequiredDuringSchedulingIgnoredDuringExecution(corev1ac.PodAffinityTerm().
				WithTopologyKey(hostnameTopology).
				WithLabelSelector(metav1ac.LabelSelector().
					WithMatchLabels(map[string]string{naming.LabelWorkspace: in.Workspace})))))
	}

	return batchv1ac.Job(in.Name, naming.Namespace(in.Username)).
		WithLabels(labels).
		WithAnnotations(annotations).
		WithSpec(batchv1ac.JobSpec().
			WithBackoffLimit(0).
			WithActiveDeadlineSeconds(int64(opts.Timeout.Seconds())).
			WithPodFailurePolicy(batchv1ac.PodFailurePolicy().
				WithRules(batchv1ac.PodFailurePolicyRule().
					WithAction(batchv1.PodFailurePolicyActionIgnore).
					WithOnPodConditions(batchv1ac.PodFailurePolicyOnPodConditionsPattern().
						WithType(corev1.DisruptionTarget).
						WithStatus(corev1.ConditionTrue)))).
			WithTemplate(corev1ac.PodTemplateSpec().
				WithLabels(labels).
				WithSpec(pod.WithContainers(container))))
}

// BackupCredentialsCopy builds the copy of a user's backup target in the user namespace,
// ws-backup-credentials: the environment of the backup Jobs (FP14-F-01). No workspace pod uses it.
func BackupCredentialsCopy(username string, target *backup.Target, ca []byte) *corev1ac.SecretApplyConfiguration {
	return corev1ac.Secret(naming.BackupCredentialCopyName, naming.Namespace(username)).
		WithLabels(naming.UserLabels(username)).
		WithAnnotations(map[string]string{AnnotationBackupRevision: target.Revision}).
		WithType(corev1.SecretTypeOpaque).
		WithData(target.Environment(ca))
}

// BackupNetworkPolicy opens the configured private ranges for the backup Jobs of a user namespace
// (FP14-F-13), in addition to what the namespace's NetworkPolicy allows every pod.
func BackupNetworkPolicy(username string, cidrs []netip.Prefix) *networkingv1ac.NetworkPolicyApplyConfiguration {
	rule := networkingv1ac.NetworkPolicyEgressRule()
	for _, p := range cidrs {
		rule.WithTo(networkingv1ac.NetworkPolicyPeer().WithIPBlock(ipBlock(p.Masked().String(), nil)))
	}
	return networkingv1ac.NetworkPolicy(naming.BackupNetworkPolicyName, naming.Namespace(username)).
		WithLabels(naming.UserLabels(username)).
		WithSpec(networkingv1ac.NetworkPolicySpec().
			WithPodSelector(metav1ac.LabelSelector().WithMatchExpressions(metav1ac.LabelSelectorRequirement().
				WithKey(naming.LabelBackupJob).WithOperator("Exists"))).
			WithPolicyTypes(networkingv1.PolicyTypeEgress).
			WithEgress(rule))
}
