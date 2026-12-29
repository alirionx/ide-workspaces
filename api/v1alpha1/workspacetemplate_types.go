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

// WorkspaceTemplateSpec is the desired state of a WorkspaceTemplate.
type WorkspaceTemplateSpec struct {
	// displayName is the name shown in the UI.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=100
	DisplayName string `json:"displayName"`

	// description tells users what the image contains.
	// +optional
	// +kubebuilder:validation:MaxLength=1000
	Description string `json:"description,omitempty"`

	// image is the workspace image; it SHOULD carry a digest. New workspaces copy it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image"`

	// defaults are the values a new workspace starts with.
	// +required
	Defaults TemplateResources `json:"defaults"`

	// limits are the upper bounds a user may choose.
	// +required
	Limits TemplateResources `json:"limits"`

	// env is set in the workspace container.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	Env []EnvVar `json:"env,omitempty"`

	// deprecated hides the template for new workspaces and template switches; workspaces that
	// already use it keep it (FP8-F-09).
	// +optional
	Deprecated bool `json:"deprecated,omitempty"`

	// imageRepository names the ImageRepository the image comes from; its pull credentials are
	// copied into the user namespaces of the template's workspaces (FP11-F-07).
	// +optional
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$')",message="imageRepository must be the name of an image repository"
	ImageRepository string `json:"imageRepository,omitempty"`

	// docker enables Docker inside the template's workspaces: a rootless dockerd in a sidecar with
	// these fixed resources (FP12-F-01, ADR-0020). New workspaces and template switches copy it.
	// +optional
	Docker *DockerSpec `json:"docker,omitempty"`

	// idleTimeout stops the template's workspaces while nobody uses them (FP7-F-01, ADR-0025).
	// Unset: they stop only if their users choose a timeout.
	// +optional
	IdleTimeout *IdleTimeoutSpec `json:"idleTimeout,omitempty"`
}

// IdleTimeoutSpec is the idle timeout of a template's workspaces, in minutes.
// +kubebuilder:validation:XValidation:rule="!has(self.maxMinutes) || self.defaultMinutes <= self.maxMinutes",message="idleTimeout.defaultMinutes must not exceed idleTimeout.maxMinutes"
type IdleTimeoutSpec struct {
	// defaultMinutes is copied into new workspaces.
	// +required
	// +kubebuilder:validation:Minimum=5
	// +kubebuilder:validation:Maximum=10080
	DefaultMinutes int32 `json:"defaultMinutes"`

	// maxMinutes is the longest timeout users may choose; with it they cannot switch the idle
	// shutdown off. It applies at once to all workspaces of the template (FP7-F-03).
	// +optional
	// +kubebuilder:validation:Minimum=5
	// +kubebuilder:validation:Maximum=10080
	MaxMinutes *int32 `json:"maxMinutes,omitempty"`
}

// DockerSpec are the fixed CPU and memory of the Docker sidecar; requests equal limits, and all
// containers started inside the workspace share them (ADR-0020).
// +kubebuilder:validation:XValidation:rule="quantity(string(self.cpu)).isGreaterThan(quantity('0'))",message="docker.cpu must be greater than 0"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.memory)).isGreaterThan(quantity('0'))",message="docker.memory must be greater than 0"
type DockerSpec struct {
	// cpu in cores, e.g. "2" or "500m".
	// +required
	CPU resource.Quantity `json:"cpu"`

	// memory, e.g. 4Gi.
	// +required
	Memory resource.Quantity `json:"memory"`
}

// TemplateResources are CPU, memory and storage of a template.
// +kubebuilder:validation:XValidation:rule="quantity(string(self.cpu)).isGreaterThan(quantity('0'))",message="cpu must be greater than 0"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.memory)).isGreaterThan(quantity('0'))",message="memory must be greater than 0"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.storage)).isGreaterThan(quantity('0'))",message="storage must be greater than 0"
type TemplateResources struct {
	// cpu in cores, e.g. "1" or "500m".
	// +required
	CPU resource.Quantity `json:"cpu"`

	// memory, e.g. 2Gi.
	// +required
	Memory resource.Quantity `json:"memory"`

	// storage of the home volume, e.g. 10Gi.
	// +required
	Storage resource.Quantity `json:"storage"`
}

// EnvVar is an environment variable with a literal value.
type EnvVar struct {
	// name of the variable.
	// +required
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	Name string `json:"name"`

	// value of the variable.
	// +optional
	// +kubebuilder:validation:MaxLength=4096
	Value string `json:"value,omitempty"`
}

// WorkspaceTemplate describes an image and the resources workspaces may use; maintained by admins.
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=wstemplate
// +kubebuilder:printcolumn:name="Display Name",type=string,JSONPath=`.spec.displayName`
// +kubebuilder:printcolumn:name="Image",type=string,JSONPath=`.spec.image`,priority=1
// +kubebuilder:printcolumn:name="Deprecated",type=boolean,JSONPath=`.spec.deprecated`
// +kubebuilder:printcolumn:name="Repository",type=string,JSONPath=`.spec.imageRepository`,priority=1
// +kubebuilder:printcolumn:name="Docker CPU",type=string,JSONPath=`.spec.docker.cpu`,priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="quantity(string(self.spec.defaults.cpu)).compareTo(quantity(string(self.spec.limits.cpu))) <= 0",message="defaults.cpu must not exceed limits.cpu"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.spec.defaults.memory)).compareTo(quantity(string(self.spec.limits.memory))) <= 0",message="defaults.memory must not exceed limits.memory"
// +kubebuilder:validation:XValidation:rule="quantity(string(self.spec.defaults.storage)).compareTo(quantity(string(self.spec.limits.storage))) <= 0",message="defaults.storage must not exceed limits.storage"
type WorkspaceTemplate struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the template.
	// +required
	Spec WorkspaceTemplateSpec `json:"spec"`
}

// WorkspaceTemplateList contains a list of WorkspaceTemplate.
// +kubebuilder:object:root=true
type WorkspaceTemplateList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []WorkspaceTemplate `json:"items"`
}
