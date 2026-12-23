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
	"strings"

	corev1 "k8s.io/api/core/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"

	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// Git credentials in workspace pods (FP13-F-05, FP13-F-06, ADR-0021).
const (
	gitCredVolume = "git-credentials"
	// GitCredentialDir is where the containers ide, git-clone and dotfiles find the credentials.
	GitCredentialDir = "/var/run/ide-workspaces/git" //nolint:gosec // G101: a path, not a credential
	// GitCredentialFile is the credential-store file in GitCredentialDir.
	GitCredentialFile = GitCredentialDir + "/" + gitcred.StoreKey

	envGitConfigCount  = "GIT_CONFIG_COUNT"
	envGitConfigKey    = "GIT_CONFIG_KEY_"
	envGitConfigValue  = "GIT_CONFIG_VALUE_"
	gitCredentialsMode = int32(0o440)
)

// GitCredentialHelper is Git's credential.helper in workspace pods: it answers only "get" from the
// mounted file and ignores "store" and "erase", as the file is read-only. A missing file yields no
// credentials, so a user without any gets Git's usual prompt or error.
const GitCredentialHelper = `!f() { test "$1" != get || exec git credential-store --file=` + GitCredentialFile + ` get; }; f`

// GitCredentialsCopy builds the copy of a user's Git credentials in the user namespace,
// ws-git-credentials, in the format of Git's credential store (FP13-F-05). It has no owner
// reference: it goes with the namespace, and the operator deletes it when the source is gone.
func GitCredentialsCopy(username string, entries []gitcred.Entry) *corev1ac.SecretApplyConfiguration {
	return corev1ac.Secret(naming.GitCredentialCopyName, naming.Namespace(username)).
		WithLabels(naming.UserLabels(username)).
		WithType(corev1.SecretTypeOpaque).
		WithData(map[string][]byte{gitcred.StoreKey: gitcred.Store(entries)})
}

// gitCredentialVolume is the optional Secret volume of the copy: the pod starts without it, and
// its template does not depend on whether the user has credentials (FP13-F-06).
func gitCredentialVolume() *corev1ac.VolumeApplyConfiguration {
	return corev1ac.Volume().
		WithName(gitCredVolume).
		WithSecret(corev1ac.SecretVolumeSource().
			WithSecretName(naming.GitCredentialCopyName).
			WithOptional(true).
			WithDefaultMode(gitCredentialsMode))
}

func gitCredentialMount() *corev1ac.VolumeMountApplyConfiguration {
	return corev1ac.VolumeMount().WithName(gitCredVolume).WithMountPath(GitCredentialDir).WithReadOnly(true)
}

// gitCredentialEnv configures the helper through Git's environment, so ~/.gitconfig stays the
// user's own (FP13-F-06).
func gitCredentialEnv() []*corev1ac.EnvVarApplyConfiguration {
	return []*corev1ac.EnvVarApplyConfiguration{
		corev1ac.EnvVar().WithName(envGitConfigCount).WithValue("1"),
		corev1ac.EnvVar().WithName(envGitConfigKey + "0").WithValue("credential.helper"),
		corev1ac.EnvVar().WithName(envGitConfigValue + "0").WithValue(GitCredentialHelper),
	}
}

// isGitConfigEnv reports whether a variable belongs to Git's configuration by environment, which
// the builder sets itself and therefore removes from the template's environment.
func isGitConfigEnv(name string) bool {
	return name == envGitConfigCount ||
		strings.HasPrefix(name, envGitConfigKey) || strings.HasPrefix(name, envGitConfigValue)
}
