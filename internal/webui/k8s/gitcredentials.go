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

package k8s

import (
	"context"
	"errors"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// ErrGitCredentialsOff is returned while the web UI has no Git credential namespace.
var ErrGitCredentialsOff = errors.New("git credentials are turned off: the web UI has no Git credential namespace (--git-credential-namespace)")

// GitCredentials returns a user's Git credentials and the resource version of their Secret, ""
// when the user has none (FP13-F-02). It reads the Secret by name; the web UI may not list.
func (s *Store) GitCredentials(ctx context.Context, username string) ([]gitcred.Entry, string, error) {
	if s.GitCredentialNamespace == "" {
		return nil, "", nil
	}
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: s.GitCredentialNamespace, Name: naming.GitCredentialSecretName(username)}
	if err := s.Client.Get(ctx, key, secret); err != nil {
		return nil, "", client.IgnoreNotFound(err)
	}
	entries, err := gitcred.Decode(secret.Data[gitcred.DataKey])
	if err != nil {
		// A damaged Secret is replaced by the next change; the operator ignores it meanwhile.
		return nil, secret.ResourceVersion, nil
	}
	return entries, secret.ResourceVersion, nil
}

// SaveGitCredentials writes a user's Git credentials (FP13-F-02). version is the resource version
// GitCredentials returned: "" creates the Secret, any other value replaces it only if nobody
// changed it meanwhile (a Conflict error otherwise). Without entries the Secret is deleted. The
// Secret is owned by the WorkspaceUser, so it goes with the user.
func (s *Store) SaveGitCredentials(ctx context.Context, user *idev1alpha1.WorkspaceUser, entries []gitcred.Entry, version string) error {
	if s.GitCredentialNamespace == "" {
		return ErrGitCredentialsOff
	}
	name := naming.GitCredentialSecretName(user.Name)
	if len(entries) == 0 {
		if version == "" {
			return nil
		}
		secret := &corev1.Secret{Name: name, Namespace: s.GitCredentialNamespace}
		return client.IgnoreNotFound(s.Client.Delete(ctx, secret, client.Preconditions{ResourceVersion: &version}))
	}
	data, err := gitcred.Encode(entries)
	if err != nil {
		return err
	}
	secret := &corev1.Secret{
		Name: name, Namespace: s.GitCredentialNamespace,
		Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI, naming.LabelUser: user.Name},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: idev1alpha1.GroupVersion.String(), Kind: "WorkspaceUser", Name: user.Name, UID: user.UID,
		}},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{gitcred.DataKey: data},
	}
	if version == "" {
		return s.Client.Create(ctx, secret, client.FieldOwner(FieldManager))
	}
	secret.ResourceVersion = version
	return s.Client.Update(ctx, secret, client.FieldOwner(FieldManager))
}

// DeleteCredentials removes the Git and backup credentials of a deleted user at once. Garbage
// collection would do so a little later, and until then a new user of the same name would get them
// (NF-01).
func (s *Store) DeleteCredentials(ctx context.Context, username string) error {
	remove := func(namespace, name string) error {
		if namespace == "" {
			return nil
		}
		return client.IgnoreNotFound(s.Client.Delete(ctx, &corev1.Secret{Name: name, Namespace: namespace}))
	}
	return errors.Join(
		remove(s.GitCredentialNamespace, naming.GitCredentialSecretName(username)),
		remove(s.BackupCredentialNamespace, naming.BackupCredentialSecretName(username)),
	)
}
