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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

func backupOptions() BackupOptions {
	return BackupOptions{
		Image: "restic/restic:test", Timeout: 2 * time.Hour, Retention: BackupRetention{Daily: 7, Weekly: 4, Monthly: 6},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		},
	}
}

func TestBackupJob_FP14_F_06(t *testing.T) {
	const id = "506c7576aabbccdd"
	golden(t, "backup-check", BackupJob(BackupJobInput{
		Name: naming.BackupCheckJobName, Username: "alice", Action: BackupCheck, Revision: "rev1", Offset: 30,
	}, backupOptions()))
	golden(t, "backup-running", BackupJob(BackupJobInput{
		Name: naming.BackupJobName("backend-261227030000"), Username: "alice", Action: BackupWrite, Revision: "rev1",
		Workspace: "backend", WithWorkspacePod: true, Backup: "backend-261227030000", Trigger: "scheduled",
	}, backupOptions()))
	golden(t, "backup-stopped", BackupJob(BackupJobInput{
		Name: naming.BackupJobName("backend-261227030000"), Username: "alice", Action: BackupWrite, Revision: "rev1",
		Workspace: "backend", Backup: "backend-261227030000", Trigger: "manual",
	}, backupOptions()))
	golden(t, "backup-restore", BackupJob(BackupJobInput{
		Name: naming.RestoreJobName("backend"), Username: "alice", Action: BackupRestore, Revision: "rev1",
		Workspace: "backend", SnapshotID: id,
	}, backupOptions()))
	golden(t, "backup-forget", BackupJob(BackupJobInput{
		Name: naming.ForgetJobName("backend-261227030000"), Username: "alice", Action: BackupForget, Revision: "rev1",
		Backup: "backend-261227030000", SnapshotID: id,
	}, backupOptions()))
	golden(t, "backup-prune", BackupJob(BackupJobInput{
		Name: naming.BackupPruneJobName, Username: "alice", Action: BackupPrune, Revision: "rev1",
	}, backupOptions()))
}

// TestBackupJobIsNoWorkspacePod_FP14_F_06: the workspace label selects the pods of a workspace's
// Service and Deployment; a backup pod must never carry it.
func TestBackupJobIsNoWorkspacePod_FP14_F_06(t *testing.T) {
	job := BackupJob(BackupJobInput{Name: "x", Username: "alice", Action: BackupWrite, Workspace: "backend"}, backupOptions())
	if _, ok := job.Spec.Template.Labels[naming.LabelWorkspace]; ok {
		t.Fatalf("labels %v", job.Spec.Template.Labels)
	}
}

func TestBackupCredentialsCopy_FP14_F_01(t *testing.T) {
	golden(t, "backup-credentials", BackupCredentialsCopy("alice", &backup.Target{
		ID: "id1", Revision: "rev1", Endpoint: "https://s3.example.com", Region: "eu-1", Bucket: "backups", Prefix: "alice",
		AccessKey: "k", SecretKey: "s", Password: "p", Create: true,
	}, []byte("PEM")))
}

func TestBackupNetworkPolicy_FP14_F_13(t *testing.T) {
	golden(t, "backup-networkpolicy", BackupNetworkPolicy("alice",
		[]netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("fd00::/64")}))
}

// fakeRestic logs its arguments and answers from files: out.<command>, err.<command> and
// code.<command> in $FAKE.
const fakeRestic = `#!/bin/sh
echo "$*" >>"$FAKE/log"
cat "$FAKE/out.$1" 2>/dev/null
cat "$FAKE/err.$1" >&2 2>/dev/null
exit "$(cat "$FAKE/code.$1" 2>/dev/null || echo 0)"
`

type scriptRun struct {
	report backup.Report
	calls  []string
	exit   int
	stderr string
}

// runBackupScript runs the script of a Job with a fake restic; files configure it.
func runBackupScript(t *testing.T, in BackupJobInput, home string, files, env map[string]string) scriptRun {
	t.Helper()
	fake, tmp := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "restic"), []byte(fakeRestic), 0o700); err != nil { //nolint:gosec // an executable
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(fake, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := BackupJob(in, backupOptions()).Spec.Template.Spec.Containers[0]
	cmd := exec.Command(c.Command[0], c.Command[1:]...) //nolint:gosec // the script under test
	cmd.Env = []string{"PATH=" + fake + ":" + os.Getenv("PATH"), "FAKE=" + fake, "REPORT_FILE=" + filepath.Join(tmp, "termination-log")}
	for _, e := range c.Env {
		value := *e.Value
		switch *e.Name {
		case "HOME":
			value = home
		case "TMPDIR":
			value = tmp
		}
		cmd.Env = append(cmd.Env, *e.Name+"="+value)
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	_ = cmd.Run()
	message, err := os.ReadFile(filepath.Join(tmp, "termination-log")) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatalf("no report: %v\n%s", err, stderr.String())
	}
	if len(message) > 4096 {
		t.Errorf("the report has %d bytes, a termination message holds 4096", len(message))
	}
	log, _ := os.ReadFile(filepath.Join(fake, "log")) //nolint:gosec // a file of this test
	return scriptRun{
		report: backup.ParseReport(string(message)), calls: strings.Split(strings.TrimSpace(string(log)), "\n"),
		exit: cmd.ProcessState.ExitCode(), stderr: stderr.String(),
	}
}

const (
	hexA = "506c7576aabbccdd0000000000000000000000000000000000000000000000aa"
	hexB = "1474852bbae2000000000000000000000000000000000000000000000000000b"
	// Output of restic 0.20.0 (2026-12-27), shortened.
	summaryJSON = `{"message_type":"summary","files_new":2,"total_files_processed":2,"total_bytes_processed":1234,"total_duration":0.6,"snapshot_id":"` + hexA + `"}` + "\n"
	listJSON    = `[{"time":"2026-12-27T00:26:03.931890223Z","tree":"` + hexB + `","paths":["/home/coder"],"hostname":"web","tags":["ide-workspaces","manual"],"summary":{"backup_start":"2026-12-27T00:26:03Z","total_bytes_processed":5},"id":"` + hexA + `","short_id":"506c7576"},` +
		`{"time":"2026-12-27T00:26:04.6Z","parent":"` + hexA + `","paths":["/home/coder"],"hostname":"api-2","tags":["ide-workspaces","scheduled"],"summary":{"total_bytes_processed":7},"id":"` + hexB + `","short_id":"1474852b"}]` + "\n"
)

func TestBackupCheckScript_FP14_F_03(t *testing.T) {
	in := BackupJobInput{Name: "x", Username: "alice", Action: BackupCheck}
	create := map[string]string{"BACKUP_CREATE": "true"}

	run := runBackupScript(t, in, t.TempDir(), map[string]string{"out.snapshots": listJSON}, nil)
	if !run.report.Complete || run.report.Total != 2 || len(run.report.Snapshots) != 2 {
		t.Fatalf("list: %+v\n%s", run.report, run.stderr)
	}
	// The newest comes first (FP14-F-04).
	if s := run.report.Snapshots[0]; s.ID != hexB[:16] || s.Workspace != "api-2" || !s.Scheduled || s.Size != 7 ||
		!s.Time.Equal(time.Date(2026, 12, 27, 0, 26, 4, 0, time.UTC)) {
		t.Fatalf("snapshot = %+v", s)
	}
	if s := run.report.Snapshots[1]; s.ID != hexA[:16] || s.Workspace != "web" || s.Scheduled || s.Size != 5 {
		t.Fatalf("snapshot = %+v", s)
	}

	in.Offset = 1
	run = runBackupScript(t, in, t.TempDir(), map[string]string{"out.snapshots": listJSON}, nil)
	if run.report.Total != 2 || len(run.report.Snapshots) != 1 || run.report.Snapshots[0].ID != hexA[:16] {
		t.Fatalf("second page: %+v", run.report)
	}
	in.Offset = 0

	// A missing repository is created only when allowed.
	run = runBackupScript(t, in, t.TempDir(), map[string]string{"code.cat": "10", "out.snapshots": "[]\n"}, create)
	if !run.report.Complete || run.report.Failed || run.report.Total != 0 || !slices.Contains(run.calls, "init") {
		t.Fatalf("create: %+v, calls %q", run.report, run.calls)
	}
	run = runBackupScript(t, in, t.TempDir(), map[string]string{"code.cat": "10"}, nil)
	if !run.report.Failed || run.report.Code != 10 || slices.Contains(run.calls, "init") || run.exit != 1 {
		t.Fatalf("connect: %+v, calls %q", run.report, run.calls)
	}
	// An existing repository with another password is never touched.
	run = runBackupScript(t, in, t.TempDir(), map[string]string{"code.cat": "12", "err.cat": "Fatal: wrong password or no key found\n"}, create)
	if run.report.Code != 12 || len(run.calls) != 1 || !strings.Contains(run.stderr, "wrong password") {
		t.Fatalf("wrong password: %+v, calls %q", run.report, run.calls)
	}
}

// TestBackupCheckPage_FP14_F_04: a full page with the longest names fits into the report.
func TestBackupCheckPage_FP14_F_04(t *testing.T) {
	one := `{"time":"2026-12-27T00:26:03.931890223+01:00","hostname":"` + strings.Repeat("h", naming.MaxWorkspaceNameLength) +
		`","tags":["ide-workspaces","scheduled"],"summary":{"total_bytes_processed":123456789012345},"id":"` + hexA + `"}`
	list := "[" + strings.Repeat(one+",", 99) + one + "]\n"
	run := runBackupScript(t, BackupJobInput{Name: "x", Username: "alice", Action: BackupCheck}, t.TempDir(),
		map[string]string{"out.snapshots": list}, nil)
	if run.report.Total != 100 || len(run.report.Snapshots) != backup.PageSize {
		t.Fatalf("total %d, page %d", run.report.Total, len(run.report.Snapshots))
	}
}

func TestBackupWriteScript_FP14_F_06(t *testing.T) {
	in := BackupJobInput{Name: "x", Username: "alice", Action: BackupWrite, Workspace: "web", Trigger: "manual"}
	run := runBackupScript(t, in, "/h", map[string]string{"out.backup": summaryJSON}, nil)
	if !run.report.Complete || run.report.SnapshotID != hexA[:16] || run.report.Size != 1234 || run.report.Kept != nil || len(run.calls) != 2 {
		t.Fatalf("manual: %+v, calls %q", run.report, run.calls)
	}
	want := "backup /h --json --host web --tag ide-workspaces --tag manual --exclude /h/.local/share/docker --exclude /h/.cache --exclude /h/lost+found"
	if run.calls[1] != want {
		t.Fatalf("call %q, want %q", run.calls[1], want)
	}

	// Unreadable files do not fail the backup.
	run = runBackupScript(t, in, "/h", map[string]string{
		"out.backup": summaryJSON, "code.backup": "3",
		"err.backup": `{"message_type":"error","item":"/h/a"}` + "\n" + `{"message_type":"exit_error","code":3}` + "\n",
	}, nil)
	if run.report.Failed || run.report.Unreadable != 1 || run.report.SnapshotID == "" {
		t.Fatalf("unreadable: %+v", run.report)
	}
	run = runBackupScript(t, in, "/h", map[string]string{"code.backup": "1", "err.backup": "Fatal: Access Denied\n"}, nil)
	if !run.report.Failed || run.report.Code != 1 || !strings.Contains(run.report.Explain(), "access denied") {
		t.Fatalf("failed: %+v", run.report)
	}
	// Without a snapshot there is no backup, whatever the exit code says.
	if run = runBackupScript(t, in, "/h", nil, nil); !run.report.Failed {
		t.Fatalf("no summary: %+v", run.report)
	}
}

func TestBackupRetention_FP14_F_08(t *testing.T) {
	in := BackupJobInput{Name: "x", Username: "alice", Action: BackupWrite, Workspace: "web", Trigger: "scheduled"}
	files := map[string]string{"out.backup": summaryJSON, "out.snapshots": listJSON}
	run := runBackupScript(t, in, "/h", files, nil)
	if !slices.Equal(run.report.Kept, []string{hexA[:16], hexB[:16]}) {
		t.Fatalf("kept %v", run.report.Kept)
	}
	want := "forget --host web --tag ide-workspaces,scheduled --group-by host --keep-daily 7 --keep-weekly 4 --keep-monthly 6"
	if !slices.Contains(run.calls, want) {
		t.Fatalf("calls %q", run.calls)
	}
	files["code.forget"], files["err.forget"] = "11", "repository is already locked\n"
	run = runBackupScript(t, in, "/h", files, nil)
	if run.report.Failed || run.report.Kept != nil || !strings.Contains(run.report.KeptError, "locked") || run.report.SnapshotID == "" {
		t.Fatalf("failed retention: %+v", run.report)
	}

	// More than the report can hold: it names none, so the operator drops no backup from its list.
	for n, want := range map[int]int{200: 200, 201: -1} {
		one := `{"hostname":"web","id":"` + hexA + `"}`
		run = runBackupScript(t, in, "/h", map[string]string{
			"out.backup": summaryJSON, "out.snapshots": "[" + strings.Repeat(one+",", n-1) + one + "]\n",
		}, nil)
		if !run.report.Complete || run.report.KeptError != "" || (want < 0) != (run.report.Kept == nil) || (want > 0 && len(run.report.Kept) != want) {
			t.Errorf("%d kept: %d, %+v", n, len(run.report.Kept), run.report.KeptError)
		}
	}
}

func TestBackupRestoreScript_FP14_F_10(t *testing.T) {
	in := BackupJobInput{Name: "x", Username: "alice", Action: BackupRestore, Workspace: "web", SnapshotID: hexA[:16]}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	run := runBackupScript(t, in, home, nil, nil)
	if want := "restore " + hexA[:16] + ":/home/coder --target " + home; !run.report.Complete || run.report.Failed || !slices.Contains(run.calls, want) {
		t.Fatalf("restore: %+v, calls %q", run.report, run.calls)
	}
	run = runBackupScript(t, in, home, map[string]string{"code.restore": "1", "err.restore": "Fatal: write: no space left on device\n"}, nil)
	if !run.report.Failed || run.report.Explain() != "the volume is full" {
		t.Fatalf("full volume: %+v", run.report)
	}
	// Existing files are never touched (hard rule 8).
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run = runBackupScript(t, in, home, nil, nil)
	if run.report.Code != 90 || run.calls[0] != "" {
		t.Fatalf("not empty: %+v, calls %q", run.report, run.calls)
	}
}

func TestBackupForgetAndPrune_FP14_F_09(t *testing.T) {
	forget := BackupJobInput{Name: "x", Username: "alice", Action: BackupForget, SnapshotID: hexA[:16]}
	run := runBackupScript(t, forget, "/h", nil, nil)
	if run.report.Failed || !slices.Contains(run.calls, "forget "+hexA[:16]) {
		t.Fatalf("forget: %+v, calls %q", run.report, run.calls)
	}
	run = runBackupScript(t, forget, "/h", map[string]string{"code.forget": "1", "err.forget": "no matching ID found for prefix\n"}, nil)
	if run.report.Failed {
		t.Fatalf("a snapshot that is gone: %+v", run.report)
	}
	run = runBackupScript(t, forget, "/h", map[string]string{"code.forget": "1", "err.forget": "Access Denied\n"}, nil)
	if !run.report.Failed {
		t.Fatalf("denied: %+v", run.report)
	}
	run = runBackupScript(t, BackupJobInput{Name: "x", Username: "alice", Action: BackupPrune}, "/h", nil, nil)
	if run.report.Failed || !slices.Contains(run.calls, "prune") {
		t.Fatalf("prune: %+v, calls %q", run.report, run.calls)
	}
}
