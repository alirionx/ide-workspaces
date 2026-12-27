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

package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// scheduleOff removes the schedule of a workspace.
const scheduleOff = "off"

// BackupSchedule is when a workspace is backed up, in UTC (FP14-F-07).
type BackupSchedule struct {
	// Frequency is daily or weekly, in requests also off.
	Frequency string `json:"frequency"`
	Hour      int32  `json:"hour"`
	// Weekday is 0 (Sunday) to 6 (Saturday), for weekly backups only.
	Weekday int32 `json:"weekday"`
}

// BackupSummary is what a workspace card shows about backups (FP14-F-11).
type BackupSummary struct {
	Active      bool       `json:"active"`
	NextAt      *time.Time `json:"nextAt,omitempty"`
	LastSuccess *time.Time `json:"lastSuccessAt,omitempty"`
	// LastFailure is unset after a later success.
	LastFailure *time.Time `json:"lastFailureAt,omitempty"`
	Message     string     `json:"lastFailureMessage,omitempty"`
}

// RestoreResponse is the progress of a restore: Running, Completed or Failed with a message.
type RestoreResponse struct {
	Phase   string `json:"phase"`
	Message string `json:"message,omitempty"`
}

func addBackupInfo(r *WorkspaceResponse, ws *idev1alpha1.Workspace) {
	if s := ws.Spec.BackupSchedule; s != nil {
		r.BackupSchedule = &BackupSchedule{Frequency: string(s.Frequency), Hour: s.Hour, Weekday: s.Weekday}
	}
	if b := ws.Status.Backup; b != nil {
		r.Backup = &BackupSummary{Active: b.Active, NextAt: utc(b.NextTime), LastSuccess: utc(b.LastSuccessTime),
			LastFailure: utc(b.LastFailureTime), Message: b.LastFailureMessage}
	}
	if from := ws.Spec.RestoreFrom; from != nil {
		r.RestoreFrom = from.Backup
		if st := ws.Status.Restore; st != nil {
			r.Restore = &RestoreResponse{Phase: string(st.Phase), Message: st.Message}
		}
	}
}

// ownBackupsOnly refuses an admin acting on another user's workspace: backups hold the user's
// files and use the user's bucket (FP14-F-12).
func ownBackupsOnly(r *http.Request) error {
	if owner(r) != username(r) {
		return forbiddenError{msg: "only " + owner(r) + " can schedule or restore the own backups"}
	}
	return nil
}

// forbiddenError refuses a write with 403.
type forbiddenError struct{ msg string }

func (e forbiddenError) Error() string { return e.msg }

// setSchedule sets or removes the schedule. A new one needs a target: without it nothing would be
// backed up, and the user would rely on it.
func (a *Workspaces) setSchedule(r *http.Request, spec *idev1alpha1.WorkspaceSpec, s *BackupSchedule) error {
	if err := ownBackupsOnly(r); err != nil {
		return err
	}
	if s.Frequency == scheduleOff {
		spec.BackupSchedule = nil
		return nil
	}
	next := idev1alpha1.BackupSchedule{Frequency: idev1alpha1.BackupFrequency(s.Frequency), Hour: s.Hour}
	switch next.Frequency {
	case idev1alpha1.BackupDaily:
	case idev1alpha1.BackupWeekly:
		next.Weekday = s.Weekday
	default:
		return invalidf("the backup schedule must be off, daily or weekly")
	}
	if s.Hour < 0 || s.Hour > 23 {
		return invalidf("the hour of the backup schedule must be 0 to 23 (UTC)")
	}
	if s.Weekday < 0 || s.Weekday > 6 {
		return invalidf("the weekday of the backup schedule must be 0 (Sunday) to 6 (Saturday)")
	}
	if spec.BackupSchedule != nil && *spec.BackupSchedule == next {
		return nil
	}
	target, _, err := a.store.BackupTarget(r.Context(), username(r))
	if err != nil {
		return err
	}
	if target == nil {
		return conflictError{msg: "set a backup target on the Account page first"}
	}
	spec.BackupSchedule = &next
	return nil
}

// checkRestore checks the backup a new workspace is restored from (FP14-F-10).
func (a *Workspaces) checkRestore(r *http.Request, user string, req *CreateWorkspaceRequest, storage resource.Quantity) error {
	req.RestoreFrom = strings.TrimSpace(req.RestoreFrom)
	if req.RestoreFrom == "" {
		return nil
	}
	if err := ownBackupsOnly(r); err != nil {
		return err
	}
	if req.AdoptVolume {
		return invalidf("a backup is restored into a new home volume; it cannot be combined with reusing a kept volume")
	}
	b, err := a.store.GetBackup(r.Context(), user, req.RestoreFrom)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		return invalidf("you have no backup named %s", req.RestoreFrom)
	case err != nil:
		return err
	case b.DeletionTimestamp != nil || b.Status.Phase != idev1alpha1.BackupCompleted:
		return conflictError{msg: "the backup " + b.Name + " cannot be restored: it is not completed or is being deleted"}
	case storage.CmpInt64(b.Status.Size) < 0:
		return invalidf("storage %s is too small for the backup, which holds %d MiB", storage.String(), b.Status.Size>>20+1)
	}
	return nil
}
