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
	"github.com/alirionx/ide-workspaces/internal/backup"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// ErrBackupsOff is returned while the web UI has no backup credential namespace.
var ErrBackupsOff = errors.New("backups are turned off: the web UI has no backup credential namespace (--backup-credential-namespace)")

// BackupTarget returns a user's backup target and the resource version of its Secret, nil and ""
// without one (FP14-F-01). A damaged Secret yields nil with its version, so the next change
// replaces it. It reads the Secret by name; the web UI may not list.
func (s *Store) BackupTarget(ctx context.Context, username string) (*backup.Target, string, error) {
	if s.BackupCredentialNamespace == "" {
		return nil, "", nil
	}
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: s.BackupCredentialNamespace, Name: naming.BackupCredentialSecretName(username)}
	if err := s.Client.Get(ctx, key, secret); err != nil {
		return nil, "", client.IgnoreNotFound(err)
	}
	target, err := backup.Decode(secret.Data[backup.DataKey])
	if err != nil {
		return nil, secret.ResourceVersion, nil
	}
	return target, secret.ResourceVersion, nil
}

// SaveBackupTarget writes a user's backup target. version is the resource version BackupTarget
// returned: "" creates the Secret, any other value replaces it only if nobody changed it meanwhile
// (a Conflict error otherwise). The Secret is owned by the WorkspaceUser, so it goes with the user.
func (s *Store) SaveBackupTarget(ctx context.Context, user *idev1alpha1.WorkspaceUser, target *backup.Target, version string) error {
	if s.BackupCredentialNamespace == "" {
		return ErrBackupsOff
	}
	data, err := backup.Encode(target)
	if err != nil {
		return err
	}
	secret := &corev1.Secret{
		Name: naming.BackupCredentialSecretName(user.Name), Namespace: s.BackupCredentialNamespace,
		Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI, naming.LabelUser: user.Name},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: idev1alpha1.GroupVersion.String(), Kind: "WorkspaceUser", Name: user.Name, UID: user.UID,
		}},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{backup.DataKey: data},
	}
	if version == "" {
		return s.Client.Create(ctx, secret, client.FieldOwner(FieldManager))
	}
	secret.ResourceVersion = version
	return s.Client.Update(ctx, secret, client.FieldOwner(FieldManager))
}

// DeleteBackupTarget removes a user's backup target; the operator then drops the list of backups,
// and the data stays in the bucket (FP14-F-01).
func (s *Store) DeleteBackupTarget(ctx context.Context, username string) error {
	if s.BackupCredentialNamespace == "" {
		return ErrBackupsOff
	}
	return s.Client.Delete(ctx, &corev1.Secret{
		Name: naming.BackupCredentialSecretName(username), Namespace: s.BackupCredentialNamespace,
	})
}

// ListBackups returns the backups of a user from the cache.
func (s *Store) ListBackups(ctx context.Context, username string) ([]idev1alpha1.WorkspaceBackup, error) {
	list := &idev1alpha1.WorkspaceBackupList{}
	if err := s.Client.List(ctx, list, client.InNamespace(naming.Namespace(username))); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// GetBackup returns a backup of a user from the cache, or ErrNotFound.
func (s *Store) GetBackup(ctx context.Context, username, name string) (*idev1alpha1.WorkspaceBackup, error) {
	b := &idev1alpha1.WorkspaceBackup{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: naming.Namespace(username), Name: name}, b); err != nil {
		return nil, notFound(err)
	}
	return b, nil
}

// CreateBackup asks the operator for a backup (FP14-F-05). The finalizer keeps the resource until
// the operator has deleted its snapshot.
func (s *Store) CreateBackup(ctx context.Context, username string, b *idev1alpha1.WorkspaceBackup) error {
	b.Namespace = naming.Namespace(username)
	b.Labels = map[string]string{naming.LabelUser: username}
	b.Finalizers = []string{idev1alpha1.FinalizerCleanup}
	return s.Client.Create(ctx, b, client.FieldOwner(FieldManager))
}

// DeleteBackup deletes a backup and marks that its snapshot goes too, which the operator does only
// with this annotation (FP14-F-09, hard rule 8).
func (s *Store) DeleteBackup(ctx context.Context, b *idev1alpha1.WorkspaceBackup) error {
	marked := b.DeepCopy()
	if marked.Annotations == nil {
		marked.Annotations = map[string]string{}
	}
	marked.Annotations[idev1alpha1.AnnotationDeleteData] = "true"
	if err := s.Client.Patch(ctx, marked, client.MergeFrom(b), client.FieldOwner(FieldManager)); err != nil {
		return err
	}
	return s.Client.Delete(ctx, marked, client.Preconditions{UID: &b.UID})
}
