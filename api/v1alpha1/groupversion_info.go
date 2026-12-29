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

// Package v1alpha1 contains the API of ide-workspaces: WorkspaceUser, WorkspaceTemplate and
// Workspace (requirements section 5). The API may change incompatibly until version 1.0.
// +kubebuilder:object:generate=true
// +groupName=ide.appscape.xyz
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the group version used to register these objects.
	GroupVersion = schema.GroupVersion{Group: "ide.appscape.xyz", Version: "v1alpha1"}

	// SchemeBuilder registers the types of this group version; the package depends only on
	// k8s.io/apimachinery, so clients can import it cheaply.
	SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)

	// AddToScheme adds the types in this group-version to the given scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

func addKnownTypes(scheme *runtime.Scheme) error {
	scheme.AddKnownTypes(GroupVersion,
		&WorkspaceUser{}, &WorkspaceUserList{},
		&WorkspaceTemplate{}, &WorkspaceTemplateList{},
		&Workspace{}, &WorkspaceList{},
		&ImageRepository{}, &ImageRepositoryList{},
		&WorkspaceBackup{}, &WorkspaceBackupList{},
		&PlatformSettings{}, &PlatformSettingsList{},
	)
	metav1.AddToGroupVersion(scheme, GroupVersion)
	return nil
}
