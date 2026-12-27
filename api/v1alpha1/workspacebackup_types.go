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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BackupTrigger says who asked for a backup (FP14-F-05).
// +kubebuilder:validation:Enum=manual;scheduled
type BackupTrigger string

const (
	// BackupManual backups stay until the user deletes them.
	BackupManual BackupTrigger = "manual"
	// BackupScheduled backups are cleaned up by the retention (FP14-F-08).
	BackupScheduled BackupTrigger = "scheduled"
)

// WorkspaceBackupSpec describes one backup of a home volume.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a backup cannot be changed"
type WorkspaceBackupSpec struct {
	// workspace is the name of the workspace in the same namespace; the backup outlives it.
	// +required
	// +kubebuilder:validation:MaxLength=36
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z]([a-z0-9-]{0,34}[a-z0-9])?$')",message="workspace must be a workspace name"
	Workspace string `json:"workspace"`

	// trigger is manual or scheduled.
	// +required
	Trigger BackupTrigger `json:"trigger"`

	// imported is set by the operator for a snapshot it found in a connected repository
	// (FP14-F-04); no Job runs for such a backup.
	// +optional
	Imported *ImportedSnapshot `json:"imported,omitempty"`
}

// ImportedSnapshot is a snapshot that existed before its WorkspaceBackup.
type ImportedSnapshot struct {
	// snapshotID is the start of the restic snapshot ID.
	// +required
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{16,64}$`
	SnapshotID string `json:"snapshotID"`

	// time of the snapshot.
	// +required
	Time metav1.Time `json:"time"`

	// size of the backed up files in bytes.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Size int64 `json:"size,omitempty"`
}

// BackupPhase is the state of a backup.
// +kubebuilder:validation:Enum=Pending;Running;Completed;Failed
type BackupPhase string

// Phases of a backup.
const (
	BackupPending   BackupPhase = "Pending"
	BackupRunning   BackupPhase = "Running"
	BackupCompleted BackupPhase = "Completed"
	BackupFailed    BackupPhase = "Failed"
)

// WorkspaceBackupStatus is the observed state of a WorkspaceBackup.
type WorkspaceBackupStatus struct {
	// phase of the backup.
	// +optional
	Phase BackupPhase `json:"phase,omitempty"`

	// snapshotID is the start of the restic snapshot ID, once the backup is written.
	// +optional
	SnapshotID string `json:"snapshotID,omitempty"`

	// size of the backed up files in bytes.
	// +optional
	Size int64 `json:"size,omitempty"`

	// startTime is when the backup started.
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// endTime is when the backup completed or failed.
	// +optional
	EndTime *metav1.Time `json:"endTime,omitempty"`

	// message explains a failure, or a warning of a completed backup.
	// +optional
	Message string `json:"message,omitempty"`
}

// WorkspaceBackup is one backup of a workspace's home volume in the user's S3 bucket (FP-14,
// ADR-0022).
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=wsb
// +kubebuilder:printcolumn:name="Workspace",type=string,JSONPath=`.spec.workspace`
// +kubebuilder:printcolumn:name="Trigger",type=string,JSONPath=`.spec.trigger`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Snapshot",type=string,JSONPath=`.status.snapshotID`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type WorkspaceBackup struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec describes the backup.
	// +required
	Spec WorkspaceBackupSpec `json:"spec"`

	// status defines the observed state of the backup.
	// +optional
	Status WorkspaceBackupStatus `json:"status,omitzero"`
}

// WorkspaceBackupList contains a list of WorkspaceBackup.
// +kubebuilder:object:root=true
type WorkspaceBackupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []WorkspaceBackup `json:"items"`
}
