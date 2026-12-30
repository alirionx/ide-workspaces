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

// PlatformSettingsName is the name of the only PlatformSettings.
const PlatformSettingsName = "default"

// UserLimits bound what one user may use in total (FP9-F-01, ADR-0026). A missing field is
// unlimited.
type UserLimits struct {
	// workspaces is the number of workspaces, also stopped ones; 0 allows none.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=1000
	Workspaces *int32 `json:"workspaces,omitempty"`

	// cpu is the total of the running workspaces with their Docker sidecars, in cores.
	// +optional
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).isGreaterThan(quantity('0'))",message="cpu must be greater than 0"
	CPU *resource.Quantity `json:"cpu,omitempty"`

	// memory is the total of the running workspaces with their Docker sidecars, e.g. 16Gi.
	// +optional
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).compareTo(quantity('1Mi')) >= 0",message="memory must be at least 1Mi; a number without a unit means bytes"
	Memory *resource.Quantity `json:"memory,omitempty"`

	// storage is the total size of all home volumes, also retained ones, e.g. 100Gi.
	// +optional
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).compareTo(quantity('1Mi')) >= 0",message="storage must be at least 1Mi; a number without a unit means bytes"
	Storage *resource.Quantity `json:"storage,omitempty"`
}

// EgressSettings are the networks workspaces must not reach (FP9-F-20).
type EgressSettings struct {
	// blockedCIDRs are IPv4 and IPv6 ranges in canonical form; the API server's addresses are
	// always blocked besides them. An empty list blocks nothing else.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=100
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:items:XValidation:rule="isCIDR(self) && string(cidr(self).masked()) == self && cidr(self).prefixLength() > 0",message="must be an IP range in canonical form, e.g. 10.0.0.0/8, and not a whole address family"
	BlockedCIDRs []string `json:"blockedCIDRs,omitempty"`
}

// ContainerDefaults are the requests and limits of containers without their own in user namespaces
// (LimitRange, FP9-F-23).
type ContainerDefaults struct {
	// cpu in cores, e.g. "500m".
	// +required
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).isGreaterThan(quantity('0'))",message="cpu must be greater than 0"
	CPU resource.Quantity `json:"cpu"`

	// memory, e.g. 512Mi.
	// +required
	// +kubebuilder:validation:XValidation:rule="quantity(string(self)).compareTo(quantity('1Mi')) >= 0",message="memory must be at least 1Mi; a number without a unit means bytes"
	Memory resource.Quantity `json:"memory"`
}

// OIDCSettings configure the sign-in with an OpenID Connect provider (FP17-F-01, ADR-0028). The
// client secret is in a Secret of its own.
// +kubebuilder:validation:XValidation:rule="!self.enabled || (has(self.issuer) && has(self.clientID) && self.clientID.size() > 0 && has(self.clientSecretRef))",message="enabled needs issuer, clientID and clientSecretRef"
type OIDCSettings struct {
	// enabled turns the sign-in on; false keeps the settings (FP17-F-02).
	// +required
	Enabled bool `json:"enabled"`

	// issuer is the URL of the provider exactly as its discovery document names it.
	// +optional
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.startsWith('https://')",message="issuer must be an https URL"
	Issuer string `json:"issuer,omitempty"`

	// clientID at the provider.
	// +optional
	// +kubebuilder:validation:MaxLength=256
	ClientID string `json:"clientID,omitempty"`

	// clientSecretRef names the Secret in the password namespace with the client secret under the
	// key client-secret (FP17-F-05).
	// +optional
	ClientSecretRef *SecretReference `json:"clientSecretRef,omitempty"`

	// displayName is the provider's name on the sign-in button.
	// +optional
	// +kubebuilder:validation:MaxLength=60
	DisplayName string `json:"displayName,omitempty"`

	// scopes to ask for besides openid; empty means email and profile, and the groups claim when
	// allowedGroups is set (FP17-F-03).
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=20
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=128
	Scopes []string `json:"scopes,omitempty"`

	// groupsClaim names the ID token claim with the groups, also as a dotted path.
	// +optional
	// +kubebuilder:validation:MaxLength=256
	GroupsClaim string `json:"groupsClaim,omitempty"`

	// allowedDomains and allowedGroups restrict who may sign up; both empty allow everyone
	// (FP4-F-05).
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=100
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=253
	AllowedDomains []string `json:"allowedDomains,omitempty"`

	// allowedGroups, see allowedDomains.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=100
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	AllowedGroups []string `json:"allowedGroups,omitempty"`

	// caCertificate holds the certificates (PEM) of a private CA that signed the provider's
	// certificate.
	// +optional
	// +kubebuilder:validation:MaxLength=32768
	CACertificate string `json:"caCertificate,omitempty"`
}

// PlatformSettingsSpec holds what admins changed in the UI. Each block replaces its Helm value as a
// whole; without a block the Helm value applies (ADR-0027).
type PlatformSettingsSpec struct {
	// userLimits replaces the Helm value userLimits, the default of users without own limits.
	// +optional
	UserLimits *UserLimits `json:"userLimits,omitempty"`

	// egress replaces the Helm value operator.egressBlockedCIDRs.
	// +optional
	Egress *EgressSettings `json:"egress,omitempty"`

	// containerDefaults replaces the Helm value operator.limitRange.
	// +optional
	ContainerDefaults *ContainerDefaults `json:"containerDefaults,omitempty"`

	// oidc replaces the Helm value webui.oidc (FP-17, ADR-0028).
	// +optional
	OIDC *OIDCSettings `json:"oidc,omitempty"`
}

// PlatformSettings are the settings of the platform that admins change in the UI; there is at most
// one, named default. The chart never creates it (FP-9, ADR-0027).
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster,path=platformsettings,singular=platformsettings
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default'",message="there is only one PlatformSettings, named default"
type PlatformSettings struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec holds the changed settings.
	// +optional
	Spec PlatformSettingsSpec `json:"spec,omitzero"`
}

// PlatformSettingsList contains a list of PlatformSettings.
// +kubebuilder:object:root=true
type PlatformSettingsList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []PlatformSettings `json:"items"`
}
