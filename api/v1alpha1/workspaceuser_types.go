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

// UserRole is the role of a user in the platform.
// +kubebuilder:validation:Enum=user;image-maintainer;admin
type UserRole string

const (
	// RoleUser may manage their own workspaces.
	RoleUser UserRole = "user"
	// RoleImageMaintainer may additionally manage image repositories and images (FP11-F-01).
	RoleImageMaintainer UserRole = "image-maintainer"
	// RoleAdmin may additionally manage users and enter every workspace.
	RoleAdmin UserRole = "admin"
)

// AuthType is the single auth source of a user (ADR-0003).
// +kubebuilder:validation:Enum=local;oidc
type AuthType string

const (
	// AuthLocal users sign in with a password stored as argon2id hash in a Secret.
	AuthLocal AuthType = "local"
	// AuthOIDC users sign in through the configured OpenID Connect provider.
	AuthOIDC AuthType = "oidc"
)

// WorkspaceUserSpec is the desired state of a WorkspaceUser.
type WorkspaceUserSpec struct {
	// displayName is the name shown in the UI.
	// +optional
	// +kubebuilder:validation:MaxLength=100
	DisplayName string `json:"displayName,omitempty"`

	// email is the user's email address, informational only; accounts are never linked by email.
	// +optional
	// +kubebuilder:validation:MaxLength=254
	// +kubebuilder:validation:Format=email
	Email string `json:"email,omitempty"`

	// role is user, image-maintainer or admin; roles are managed only in the app (FP4-F-07, FP11-F-01).
	// +optional
	// +kubebuilder:default=user
	Role UserRole `json:"role,omitempty"`

	// disabled refuses sign-in and workspace access and stops the user's workspaces (ADR-0007).
	// +optional
	Disabled bool `json:"disabled,omitempty"`

	// auth is the user's single auth source.
	// +required
	Auth UserAuth `json:"auth"`

	// dotfilesRepo is the user's dotfiles repository, prefilled for new workspaces; public HTTPS
	// repositories only (FP12-F-08).
	// +optional
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.startsWith('https://') && isURL(self)",message="dotfilesRepo must be an https URL"
	DotfilesRepo string `json:"dotfilesRepo,omitempty"`

	// limits replaces the default limits of the installation for this user as a whole; an empty
	// block lifts all limits (FP9-F-01, FP9-F-02, ADR-0026).
	// +optional
	Limits *UserLimits `json:"limits,omitempty"`
}

// UserAuth is the auth source of a user; exactly the block matching type is set.
// +kubebuilder:validation:XValidation:rule="self.type != 'oidc' || (has(self.oidc) && !has(self.local))",message="auth.type oidc needs auth.oidc and no auth.local"
// +kubebuilder:validation:XValidation:rule="self.type != 'local' || (has(self.local) && !has(self.oidc))",message="auth.type local needs auth.local and no auth.oidc"
type UserAuth struct {
	// type is local or oidc; it cannot be changed (ADR-0003).
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="auth.type is immutable"
	Type AuthType `json:"type"`

	// oidc links the user to an identity of the OpenID Connect provider.
	// +optional
	OIDC *OIDCAuth `json:"oidc,omitempty"`

	// local references the user's password Secret in the system namespace.
	// +optional
	Local *LocalAuth `json:"local,omitempty"`
}

// OIDCAuth links a user to an OpenID Connect identity by issuer and subject.
type OIDCAuth struct {
	// issuer is the issuer URL of the identity provider.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.startsWith('https://') || self.startsWith('http://')",message="issuer must be an http or https URL"
	Issuer string `json:"issuer"`

	// subject is the subject claim (sub) of the identity.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	Subject string `json:"subject"`
}

// LocalAuth references the password of a local user.
type LocalAuth struct {
	// passwordSecretRef names the Secret with the argon2id hash in the system namespace.
	// +required
	PasswordSecretRef SecretReference `json:"passwordSecretRef"`
}

// SecretReference names a Secret in the system namespace.
type SecretReference struct {
	// name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`
}

// WorkspaceUserStatus is the observed state of a WorkspaceUser.
type WorkspaceUserStatus struct {
	// namespace is the user's namespace, ws-<username>.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	// mustChangePassword forces a local user to change the password at the next sign-in.
	// +optional
	MustChangePassword bool `json:"mustChangePassword,omitempty"`

	// sessionsValidAfter invalidates every app and workspace session issued before it.
	// +optional
	SessionsValidAfter *metav1.Time `json:"sessionsValidAfter,omitempty"`

	// lastLogin is the time of the last successful sign-in.
	// +optional
	LastLogin *metav1.Time `json:"lastLogin,omitempty"`

	// backup is the state of the user's backup target (FP14-F-03).
	// +optional
	Backup *BackupTargetStatus `json:"backup,omitempty"`

	// conditions: NamespaceReady.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// BackupTargetPhase is the state of a backup target.
// +kubebuilder:validation:Enum=Checking;Ready;Failed
type BackupTargetPhase string

// Phases of a backup target.
const (
	BackupTargetChecking BackupTargetPhase = "Checking"
	BackupTargetReady    BackupTargetPhase = "Ready"
	BackupTargetFailed   BackupTargetPhase = "Failed"
)

// BackupTargetStatus is what the operator knows about a user's backup target; it never holds keys
// or the password (hard rule 10).
type BackupTargetStatus struct {
	// targetID identifies the target; a new target gets a new one.
	// +required
	TargetID string `json:"targetID"`

	// revision is the revision of the target the phase refers to.
	// +required
	Revision string `json:"revision"`

	// phase is Checking, Ready or Failed.
	// +required
	Phase BackupTargetPhase `json:"phase"`

	// message explains a failure.
	// +optional
	Message string `json:"message,omitempty"`

	// checkedAt is when the check finished.
	// +optional
	CheckedAt *metav1.Time `json:"checkedAt,omitempty"`

	// listed counts the snapshots already read while the repository is being listed (FP14-F-04).
	// +optional
	Listed int32 `json:"listed,omitempty"`

	// lastPruneTime is when unused data was last removed from the bucket (FP14-F-08).
	// +optional
	LastPruneTime *metav1.Time `json:"lastPruneTime,omitempty"`
}

// WorkspaceUser is a user of the platform; its name is the username (requirements section 5).
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=wsuser
// +kubebuilder:printcolumn:name="Role",type=string,JSONPath=`.spec.role`
// +kubebuilder:printcolumn:name="Auth",type=string,JSONPath=`.spec.auth.type`
// +kubebuilder:printcolumn:name="Disabled",type=boolean,JSONPath=`.spec.disabled`
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespace`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z][a-z0-9]{1,19}$')",message="the username (metadata.name) must be 2-20 lowercase letters or digits, starting with a letter"
// +kubebuilder:validation:XValidation:rule="!(self.metadata.name in ['api', 'app', 'auth', 'system', 'www'])",message="the username (metadata.name) is reserved"
type WorkspaceUser struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of the WorkspaceUser.
	// +required
	Spec WorkspaceUserSpec `json:"spec"`

	// status defines the observed state of the WorkspaceUser.
	// +optional
	Status WorkspaceUserStatus `json:"status,omitzero"`
}

// WorkspaceUserList contains a list of WorkspaceUser.
// +kubebuilder:object:root=true
type WorkspaceUserList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []WorkspaceUser `json:"items"`
}
