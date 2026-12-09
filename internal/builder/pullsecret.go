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

package builder

import (
	corev1 "k8s.io/api/core/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"

	"github.com/alirionx/ide-workspaces/internal/naming"
)

// PullSecretCopy builds the copy of an image repository's pull Secret in a user namespace,
// ws-pull-<repository> (FP11-F-07, ADR-0019). Only the registry credentials are copied. The copy
// has no owner reference: the workspaces of the namespace share it, the operator removes it once
// no Deployment references it, and it goes with the namespace.
func PullSecretCopy(username, repo string, source *corev1.Secret) *corev1ac.SecretApplyConfiguration {
	labels := naming.UserLabels(username)
	labels[naming.LabelImageRepository] = repo
	return corev1ac.Secret(naming.PullSecretCopyName(repo), naming.Namespace(username)).
		WithLabels(labels).
		WithType(corev1.SecretTypeDockerConfigJson).
		WithData(map[string][]byte{corev1.DockerConfigJsonKey: source.Data[corev1.DockerConfigJsonKey]})
}
