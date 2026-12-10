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
// +kubebuilder:validation:Enum=Pending;Starting;Running;Stopping;Stopped;Failed
type WorkspacePhase string

// Phases of a workspace.
const (
	PhasePending  WorkspacePhase = "Pending"
	PhaseStarting WorkspacePhase = "Starting"
	PhaseRunning  WorkspacePhase = "Running"
	PhaseStopping WorkspacePhase = "Stopping"
	PhaseStopped  WorkspacePhase = "Stopped"
	PhaseFailed   WorkspacePhase = "Failed"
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

	// conditions: TemplateFound, OwnerActive, VolumeReady, PodReady, RouteReady.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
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
