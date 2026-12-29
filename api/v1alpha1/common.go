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

// FinalizerCleanup is set on WorkspaceUsers, Workspaces and WorkspaceBackups (FP2-F-02,
// FP2-F-11, FP14-F-09).
const FinalizerCleanup = "ide.appscape.xyz/cleanup"

// Annotations on a Workspace, set by the web UI when needed.
const (
	// AnnotationDeleteData deletes the home volume together with the workspace (ADR-0005), or the
	// snapshot in the bucket together with a WorkspaceBackup (FP14-F-09).
	AnnotationDeleteData = "ide.appscape.xyz/delete-data"
	// AnnotationAdoptVolume lets a new workspace reuse a retained home volume (ADR-0005).
	AnnotationAdoptVolume = "ide.appscape.xyz/adopt-volume"
	// AnnotationRestartRequestedAt restarts the workspace pod when it changes (FP2-F-08).
	AnnotationRestartRequestedAt = "ide.appscape.xyz/restart-requested-at"
)

// Condition types of a WorkspaceUser.
const (
	// ConditionNamespaceReady is true when the user namespace and its policies exist (ADR-0004).
	ConditionNamespaceReady = "NamespaceReady"
	// ConditionDeletionBlocked is true while a deleted user still has workspaces or retained
	// volumes (FP2-F-02).
	ConditionDeletionBlocked = "DeletionBlocked"
)

// Condition types of a Workspace.
const (
	// ConditionTemplateFound is true when the referenced WorkspaceTemplate exists.
	ConditionTemplateFound = "TemplateFound"
	// ConditionOwnerActive is false while the owner is disabled or missing, or does not match the
	// namespace; the workspace is stopped then (ADR-0007, FP2-F-05).
	ConditionOwnerActive = "OwnerActive"
	// ConditionVolumeReady is true when the home volume is bound.
	ConditionVolumeReady = "VolumeReady"
	// ConditionPodReady is true when the code-server pod is ready.
	ConditionPodReady = "PodReady"
	// ConditionRouteReady is true when the HTTPRoute is accepted by the Gateway.
	ConditionRouteReady = "RouteReady"
)

// Condition reasons shared by the operator and the web UI.
const (
	// ReasonOwnerActive: the owner exists, is enabled and matches the namespace.
	ReasonOwnerActive = "OwnerActive"
	// ReasonOwnerDisabled is the reason of OwnerActive=False (ADR-0007).
	ReasonOwnerDisabled = "OwnerDisabled"
	// ReasonOwnerNotFound: the owning WorkspaceUser does not exist.
	ReasonOwnerNotFound = "OwnerNotFound"
	// ReasonOwnerMismatch marks a workspace whose owner does not match its namespace (FP2-F-05).
	ReasonOwnerMismatch = "OwnerMismatch"

	// ReasonTemplateFound and ReasonTemplateNotFound are the reasons of TemplateFound.
	ReasonTemplateFound    = "TemplateFound"
	ReasonTemplateNotFound = "TemplateNotFound"

	// ReasonVolumeBound and ReasonVolumePending describe the binding of the home volume.
	ReasonVolumeBound   = "Bound"
	ReasonVolumePending = "Pending"
	// ReasonVolumeConflict marks a retained volume that was not adopted (ADR-0005).
	ReasonVolumeConflict = "VolumeConflict"
	// ReasonExpansionNotSupported: spec.storage grew, but the StorageClass cannot expand (FP2-F-10).
	ReasonExpansionNotSupported = "ExpansionNotSupported"
	// ReasonResizing: the volume is being expanded.
	ReasonResizing = "Resizing"

	// Reasons of PodReady.
	ReasonPodReady         = "PodReady"
	ReasonPodStarting      = "Starting"
	ReasonPodStopped       = "Stopped"
	ReasonProgressDeadline = "ProgressDeadlineExceeded"
	// ReasonImagePullFailed: the kubelet backs off pulling the image, or the reference is invalid.
	ReasonImagePullFailed = "ImagePullFailed"
	// ReasonContainerFailing: a container crash-loops or cannot be created (ADR-0018).
	ReasonContainerFailing = "ContainerFailing"
	// ReasonPodCreationFailed: the ReplicaSet cannot create the pod, e.g. refused by an admission
	// check (ADR-0018).
	ReasonPodCreationFailed = "PodCreationFailed"
	// ReasonLimitExceeded: a quota refuses the pod or the home volume, because its user is at a
	// limit (FP9-F-07, ADR-0026).
	ReasonLimitExceeded = "LimitExceeded"
	// ReasonWaitingForPodSecurity: a workspace with Docker waits until its namespace enforces the
	// Pod Security level its sidecar needs (FP12-F-03, ADR-0020).
	ReasonWaitingForPodSecurity = "WaitingForPodSecurity"
	// ReasonDockerUnavailable: the workspace has Docker, but the operator has no sidecar image.
	ReasonDockerUnavailable = "DockerUnavailable"

	// ReasonRestoring and ReasonRestoreFailed: the home volume is not restored yet (FP14-F-10).
	ReasonRestoring     = "Restoring"
	ReasonRestoreFailed = "RestoreFailed"
	// ReasonWaitingForBackup: a stopped workspace starts once its running backup has released the
	// home volume (FP14-F-06).
	ReasonWaitingForBackup = "WaitingForBackup"

	// Reasons of RouteReady (FP3-F-02): accepted by the Gateway with resolved backends, not yet
	// processed by the Gateway, or rejected (the message carries the Gateway's reason).
	ReasonRouteAccepted    = "Accepted"
	ReasonRoutePending     = "Pending"
	ReasonRouteNotAccepted = "NotAccepted"

	// Reasons of NamespaceReady.
	ReasonNamespaceReady       = "NamespaceReady"
	ReasonNamespaceTerminating = "NamespaceTerminating"
	// ReasonNamespaceConflict: a namespace of this name exists that the operator did not create;
	// the operator leaves it alone (FP6-F-05).
	ReasonNamespaceConflict = "NamespaceConflict"

	// Reasons of DeletionBlocked.
	ReasonWorkspacesExist      = "WorkspacesExist"
	ReasonRetainedVolumesExist = "RetainedVolumesExist"
	ReasonNamespaceDeleting    = "NamespaceDeleting"
)
