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

// GitProvider is the host of an image repository (FP11-F-02).
// +kubebuilder:validation:Enum=github;gitea
type GitProvider string

const (
	// ProviderGitHub is github.com; the web UI uses a fine-grained personal access token.
	ProviderGitHub GitProvider = "github"
	// ProviderGitea is a Gitea instance; the web UI uses an access token.
	ProviderGitea GitProvider = "gitea"
)

// ImageRepositorySpec links a Git repository whose CI builds workspace images (ADR-0019).
// +kubebuilder:validation:XValidation:rule="self.provider != 'github' || self.url.startsWith('https://github.com/')",message="a github repository must be on https://github.com/"
type ImageRepositorySpec struct {
	// provider is github or gitea; it cannot be changed.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="provider is immutable"
	Provider GitProvider `json:"provider"`

	// url is the repository's HTTPS URL, https://<host>/<owner>/<repository>, without .git; the
	// registry follows from it. It cannot be changed.
	// +required
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="self.matches('^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$')",message="url must be https://<host>/<owner>/<repository>"
	// +kubebuilder:validation:XValidation:rule="!self.endsWith('.git')",message="url must not end with .git"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="url is immutable"
	URL string `json:"url"`

	// branch receives the commits of the web UI and triggers the builds.
	// +optional
	// +kubebuilder:default=main
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:XValidation:rule="self.matches('^[A-Za-z0-9._/-]+$') && !self.contains('..') && !self.startsWith('-') && !self.startsWith('/') && !self.endsWith('/')",message="branch must be a plain branch name"
	Branch string `json:"branch,omitempty"`

	// tokenSecretRef names the Secret with the repository token in the password namespace; the
	// web UI writes and reads it, the operator never does.
	// +required
	TokenSecretRef SecretReference `json:"tokenSecretRef"`

	// pullSecretRef names a kubernetes.io/dockerconfigjson Secret in the pull-secret namespace,
	// for private images; the operator copies it into the user namespaces that need it.
	// +optional
	PullSecretRef *SecretReference `json:"pullSecretRef,omitempty"`
}

// ImageRepository links a GitHub or Gitea repository whose CI builds workspace images. Image
// definitions, builds and digests are read live from the provider; the resource holds only the
// link (FP-11, ADR-0019).
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,shortName=imagerepo
// +kubebuilder:printcolumn:name="Provider",type=string,JSONPath=`.spec.provider`
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.spec.url`
// +kubebuilder:printcolumn:name="Branch",type=string,JSONPath=`.spec.branch`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$')",message="the image repository name (metadata.name) must be 1-40 lowercase letters, digits or dashes, starting with a letter and ending with a letter or digit"
type ImageRepository struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec links the repository.
	// +required
	Spec ImageRepositorySpec `json:"spec"`
}

// ImageRepositoryList contains a list of ImageRepository.
// +kubebuilder:object:root=true
type ImageRepositoryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []ImageRepository `json:"items"`
}
