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
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// WorkspaceSpec is the desired state of a Workspace.
// +kubebuilder:validation:XValidation:rule="has(self.restoreFrom) == has(oldSelf.restoreFrom) && (!has(self.restoreFrom) || self.restoreFrom == oldSelf.restoreFrom)",message="restoreFrom can only be set when the workspace is created"
type WorkspaceSpec struct {
	// owner is the username of the WorkspaceUser owning the workspace; it must match the namespace
	// ws-<owner> (checked by the operator, FP2-F-05) and cannot be changed.
	// +required
	// +kubebuilder:validation:MaxLength=20
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z][a-z0-9]{1,19}$')",message="owner must be a username: 2-20 lowercase letters or digits, starting with a letter"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="owner is immutable"
	Owner string `json:"owner"`

	// template is the name of the WorkspaceTemplate the workspace was created from.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Template string `json:"template"`

	// image is the workspace image, copied from the template at creation.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image"`

	// running starts (true) or stops (false) the workspace; the home volume is kept either way.
	// +optional
	// +kubebuilder:default=true
	Running bool `json:"running"`

	// resources of the workspace container; requests equal limits.
	// +required
	Resources WorkspaceResources `json:"resources"`

	// storage is the size of the home volume; it can grow but never shrink.
	// +required
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).isGreaterThan(quantity('0'))",message="storage must be greater than 0"
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).compareTo(quantity(string(oldSelf))) >= 0",message="storage can only grow, never shrink"
	Storage resource.Quantity `json:"storage"`

	// gitRepo is cloned into /home/coder/project on the first start; public HTTPS repositories only.
	// +optional
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.startsWith('https://') && isURL(self)",message="gitRepo must be an https URL"
	GitRepo string `json:"gitRepo,omitempty"`

	// dotfilesRepo is cloned into /home/coder/.dotfiles and installed once, on the first start;
	// public HTTPS repositories only (FP12-F-07).
	// +optional
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.startsWith('https://') && isURL(self)",message="dotfilesRepo must be an https URL"
	DotfilesRepo string `json:"dotfilesRepo,omitempty"`

	// docker runs Docker inside the workspace with these sidecar resources; copied from the
	// template at creation and on a template switch (FP12-F-02, ADR-0020).
	// +optional
	Docker *DockerSpec `json:"docker,omitempty"`

	// backupSchedule backs up the home volume regularly; off when unset (FP14-F-07).
	// +optional
	BackupSchedule *BackupSchedule `json:"backupSchedule,omitempty"`

	// restoreFrom fills the new, empty home volume from a backup before the first start
	// (FP14-F-10); it can only be set at creation.
	// +optional
	RestoreFrom *RestoreSource `json:"restoreFrom,omitempty"`

	// idleTimeoutMinutes stops the workspace after this time without use; copied from the
	// template's default at creation (FP7-F-02, ADR-0025). Unset: it stops only after the
	// template's maximum, if there is one.
	// +optional
	// +kubebuilder:validation:Minimum=5
	// +kubebuilder:validation:Maximum=10080
	IdleTimeoutMinutes *int32 `json:"idleTimeoutMinutes,omitempty"`
}

// BackupFrequency is how often a schedule runs.
// +kubebuilder:validation:Enum=daily;weekly
type BackupFrequency string

// Frequencies of a backup schedule.
const (
	BackupDaily  BackupFrequency = "daily"
	BackupWeekly BackupFrequency = "weekly"
)

// BackupSchedule is when a workspace is backed up, in UTC. The operator picks a minute of the
// hour per workspace, so not all backups start at once (FP14-F-07).
type BackupSchedule struct {
	// frequency is daily or weekly.
	// +required
	Frequency BackupFrequency `json:"frequency"`

	// hour of the day in UTC, 0 to 23.
	// +optional
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=23
	Hour int32 `json:"hour"`

	// weekday of weekly backups, 0 (Sunday) to 6 (Saturday); ignored for daily ones.
	// +optional
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=6
	Weekday int32 `json:"weekday"`
}

// RestoreSource names the backup a new workspace is restored from.
type RestoreSource struct {
	// backup is the name of a completed WorkspaceBackup in the same namespace.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Backup string `json:"backup"`
}

// WorkspaceResources are the CPU and memory of a workspace.
// +kubebuilder:validation:XValidation:rule="quantity(string(self.cpu)).isGreaterThan(quantity('0'))",message="cpu must be greater than 0"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.memory)).isGreaterThan(quantity('0'))",message="memory must be greater than 0"
type WorkspaceResources struct {
	// cpu in cores, e.g. "2" or "500m".
	// +required
	CPU resource.Quantity `json:"cpu"`

	// memory, e.g. 4Gi.
	// +required
	Memory resource.Quantity `json:"memory"`
}

// WorkspacePhase summarizes the state of a workspace.
// +kubebuilder:validation:Enum=Pending;Restoring;Starting;Running;Stopping;Stopped;Failed
type WorkspacePhase string

// Phases of a workspace.
const (
	PhasePending WorkspacePhase = "Pending"
	// PhaseRestoring: the home volume is being filled from a backup (FP14-F-10).
	PhaseRestoring WorkspacePhase = "Restoring"
	PhaseStarting  WorkspacePhase = "Starting"
	PhaseRunning   WorkspacePhase = "Running"
	PhaseStopping  WorkspacePhase = "Stopping"
	PhaseStopped   WorkspacePhase = "Stopped"
	PhaseFailed    WorkspacePhase = "Failed"
)

// WorkspaceStatus is the observed state of a Workspace.
type WorkspaceStatus struct {
	// phase summarizes the state of the workspace.
	// +optional
	Phase WorkspacePhase `json:"phase,omitempty"`

	// observedGeneration is the generation the status refers to.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// host is the workspace's host, <username>-<name>.<base domain>.
	// +optional
	Host string `json:"host,omitempty"`

	// url is the workspace's URL.
	// +optional
	URL string `json:"url,omitempty"`

	// updateAvailable is true when the template now points to another image or another Docker
	// setting (FP12-F-02).
	// +optional
	UpdateAvailable bool `json:"updateAvailable,omitempty"`

	// backup summarizes the backups of the workspace (FP14-F-07, FP14-F-11).
	// +optional
	Backup *WorkspaceBackupSummary `json:"backup,omitempty"`

	// restore is the progress of spec.restoreFrom (FP14-F-10).
	// +optional
	Restore *RestoreStatus `json:"restore,omitempty"`

	// idle is the state of the idle shutdown, while a timeout applies or after an idle stop
	// (FP7-F-08).
	// +optional
	Idle *IdleStatus `json:"idle,omitempty"`

	// conditions: TemplateFound, OwnerActive, VolumeReady, PodReady, RouteReady.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// WorkspaceBackupSummary is what the workspace card shows about backups.
type WorkspaceBackupSummary struct {
	// active is true while a backup of the workspace waits or runs.
	// +optional
	Active bool `json:"active,omitempty"`

	// nextTime is when the schedule is due next.
	// +optional
	NextTime *metav1.Time `json:"nextTime,omitempty"`

	// lastSuccessTime is when the last completed backup started.
	// +optional
	LastSuccessTime *metav1.Time `json:"lastSuccessTime,omitempty"`

	// lastFailureTime is when the last backup failed; unset after a later success.
	// +optional
	LastFailureTime *metav1.Time `json:"lastFailureTime,omitempty"`

	// lastFailureMessage explains the last failure.
	// +optional
	LastFailureMessage string `json:"lastFailureMessage,omitempty"`
}

// RestorePhase is the state of a restore.
// +kubebuilder:validation:Enum=Running;Completed;Failed
type RestorePhase string

// Phases of a restore.
const (
	RestoreRunning   RestorePhase = "Running"
	RestoreCompleted RestorePhase = "Completed"
	RestoreFailed    RestorePhase = "Failed"
)

// RestoreStatus is the state of a restore; the workspace starts only once it is Completed.
type RestoreStatus struct {
	// phase of the restore.
	// +required
	Phase RestorePhase `json:"phase"`

	// message explains a failure.
	// +optional
	Message string `json:"message,omitempty"`
}

// IdleStatus is what the operator knows about the use of a workspace (ADR-0025).
type IdleStatus struct {
	// timeoutMinutes is the timeout that applies: the workspace's, at most the template's maximum.
	// After an idle stop it is the one that led to it.
	// +required
	TimeoutMinutes int32 `json:"timeoutMinutes"`

	// lastActivity is when the workspace was last used, started, or first checked, whichever is
	// latest; while it is in use it is written at most every five minutes.
	// +optional
	LastActivity *metav1.Time `json:"lastActivity,omitempty"`

	// stoppedAt is when the operator stopped the workspace; the next start removes it.
	// +optional
	StoppedAt *metav1.Time `json:"stoppedAt,omitempty"`

	// message explains why the last use is unknown; the workspace keeps running meanwhile.
	// +optional
	Message string `json:"message,omitempty"`
}

// Workspace is one browser-based development environment with its own home volume.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=ws
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.spec.owner`
// +kubebuilder:printcolumn:name="Template",type=string,JSONPath=`.spec.template`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=`.status.host`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z]([a-z0-9-]{0,34}[a-z0-9])?$')",message="the workspace name (metadata.name) must be 1-36 lowercase letters, digits or dashes, starting with a letter and ending with a letter or digit"
type Workspace struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of the Workspace.
	// +required
	Spec WorkspaceSpec `json:"spec"`

	// status defines the observed state of the Workspace.
	// +optional
	Status WorkspaceStatus `json:"status,omitzero"`
}

// WorkspaceList contains a list of Workspace.
// +kubebuilder:object:root=true
type WorkspaceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Workspace `json:"items"`
}
