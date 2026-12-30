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

// Package k8s gives the web UI its view of the cluster: users and workspaces from an informer
// cache (NF-14), Secrets of the system namespace read directly from the API server. The web UI
// writes only WorkspaceUser, Workspace, WorkspaceTemplate, ImageRepository and its Secrets,
// WorkspaceBackup, PlatformSettings, and the users' Git credential and backup target Secrets (hard
// rule 2).
package k8s

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

// FieldManager is the field manager of every write of the web UI.
const FieldManager = "ide-webui"

// OIDCIdentityIndex indexes WorkspaceUsers by their OIDC identity, issuer and subject (FP4-F-04).
const OIDCIdentityIndex = "spec.auth.oidc.identity"

// passwordHashKey is the key of the hash in a password Secret.
const passwordHashKey = "hash"

// ErrNotFound is returned when a user, workspace or Secret does not exist.
var ErrNotFound = errors.New("not found")

// Store reads and writes the web UI's resources.
type Store struct {
	// Client reads WorkspaceUsers and Workspaces from the cache and Secrets and volumes from the
	// API server; it writes to the API server.
	Client client.Client
	// Cache reads the PlatformSettings for the checks of every request (FP17-F-07); nil uses Client.
	Cache client.Reader
	// SystemNamespace holds the keys and the initial admin's password.
	SystemNamespace string
	// PasswordNamespace holds the users' password Secrets, apart from the TLS key, DNS token and
	// other Secrets of the system namespace (ADR-0014); empty means SystemNamespace.
	PasswordNamespace string
	// PullSecretNamespace holds the pull Secrets of image repositories, which the operator copies
	// into user namespaces (FP11-F-07, ADR-0019).
	PullSecretNamespace string
	// GitCredentialNamespace holds the users' Git credential Secrets, which the operator copies
	// into their namespaces (FP13-F-02, ADR-0021); empty turns Git credentials off.
	GitCredentialNamespace string
	// BackupCredentialNamespace holds the users' backup target Secrets, which the operator reads
	// (FP14-F-01, ADR-0022); empty turns backups off.
	BackupCredentialNamespace string
	// Defaults are the Helm values that PlatformSettings can override (FP9-F-18, ADR-0027).
	Defaults platform.Values
	// Logs reads container logs for the diagnostics (FP5-F-08).
	Logs LogReader
}

// Scheme returns the scheme of the web UI.
func Scheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := idev1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return scheme, nil
}

// NewCluster returns the cache and client of the web UI; the caller starts it and waits for the
// cache before serving. Users, workspaces and templates are cached. Secrets, volumes, pods, events,
// and StorageClasses are read from the API server: the web UI needs only a few of them, and a cache
// would hold every one of them in the cluster in memory. PlatformSettings are read there too, so a
// change counts at once; only the checks of every request read them from the cache (Store.Cache).
func NewCluster(cfg *rest.Config) (cluster.Cluster, error) {
	scheme, err := Scheme()
	if err != nil {
		return nil, err
	}
	c, err := cluster.New(cfg, func(o *cluster.Options) {
		o.Scheme = scheme
		o.Client.Cache = &client.CacheOptions{
			DisableFor: []client.Object{
				&corev1.Secret{}, &corev1.PersistentVolumeClaim{}, &corev1.Pod{}, &corev1.Event{},
				&storagev1.StorageClass{}, &idev1alpha1.PlatformSettings{},
			},
		}
	})
	if err != nil {
		return nil, err
	}
	if err := c.GetFieldIndexer().IndexField(context.Background(), &idev1alpha1.WorkspaceUser{},
		OIDCIdentityIndex, IndexOIDCIdentity); err != nil {
		return nil, err
	}
	return c, nil
}

// IndexOIDCIdentity is the index function of OIDCIdentityIndex.
func IndexOIDCIdentity(obj client.Object) []string {
	user, ok := obj.(*idev1alpha1.WorkspaceUser)
	if !ok || user.Spec.Auth.OIDC == nil {
		return nil
	}
	return []string{OIDCIdentityKey(user.Spec.Auth.OIDC.Issuer, user.Spec.Auth.OIDC.Subject)}
}

// OIDCIdentityKey is the index key of an OIDC identity.
func OIDCIdentityKey(issuer, subject string) string {
	return issuer + "\n" + subject
}

// GetUser returns a user, or ErrNotFound.
func (s *Store) GetUser(ctx context.Context, name string) (*idev1alpha1.WorkspaceUser, error) {
	user := &idev1alpha1.WorkspaceUser{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: name}, user); err != nil {
		return nil, notFound(err)
	}
	return user, nil
}

// UserByOIDC returns the user linked to an OIDC identity, or ErrNotFound.
func (s *Store) UserByOIDC(ctx context.Context, issuer, subject string) (*idev1alpha1.WorkspaceUser, error) {
	list := &idev1alpha1.WorkspaceUserList{}
	if err := s.Client.List(ctx, list, client.MatchingFields{OIDCIdentityIndex: OIDCIdentityKey(issuer, subject)}); err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, ErrNotFound
	}
	return &list.Items[0], nil
}

// ListUsers returns all users.
func (s *Store) ListUsers(ctx context.Context) ([]idev1alpha1.WorkspaceUser, error) {
	list := &idev1alpha1.WorkspaceUserList{}
	if err := s.Client.List(ctx, list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// AdminExists reports whether at least one user has the admin role.
func (s *Store) AdminExists(ctx context.Context) (bool, error) {
	users, err := s.ListUsers(ctx)
	if err != nil {
		return false, err
	}
	for i := range users {
		if users[i].Spec.Role == idev1alpha1.RoleAdmin {
			return true, nil
		}
	}
	return false, nil
}

// GetWorkspace returns a workspace of a user, or ErrNotFound.
func (s *Store) GetWorkspace(ctx context.Context, username, name string) (*idev1alpha1.Workspace, error) {
	ws := &idev1alpha1.Workspace{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: naming.Namespace(username), Name: name}, ws); err != nil {
		return nil, notFound(err)
	}
	return ws, nil
}

// CountWorkspacesAndVolumes returns the number of workspaces and of home volumes (retained or
// not) in a user's namespace; a user with either cannot be deleted (FP4-F-12).
func (s *Store) CountWorkspacesAndVolumes(ctx context.Context, username string) (workspaces, volumes int, err error) {
	ns := naming.Namespace(username)
	wsList := &idev1alpha1.WorkspaceList{}
	if err := s.Client.List(ctx, wsList, client.InNamespace(ns)); err != nil {
		return 0, 0, err
	}
	pvcs := &corev1.PersistentVolumeClaimList{}
	if err := s.Client.List(ctx, pvcs, client.InNamespace(ns),
		client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator}); err != nil {
		return 0, 0, err
	}
	return len(wsList.Items), len(pvcs.Items), nil
}

// CreateUser creates a user; it returns an AlreadyExists error when the name is taken.
func (s *Store) CreateUser(ctx context.Context, user *idev1alpha1.WorkspaceUser) error {
	return s.Client.Create(ctx, user, client.FieldOwner(FieldManager))
}

// PatchUser changes a user's spec with an optimistic lock, so concurrent admins do not overwrite
// each other's changes.
func (s *Store) PatchUser(ctx context.Context, user *idev1alpha1.WorkspaceUser, mutate func(*idev1alpha1.WorkspaceUser)) error {
	orig := user.DeepCopy()
	mutate(user)
	return s.Client.Patch(ctx, user, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}),
		client.FieldOwner(FieldManager))
}

// PatchUserStatus changes the fields of a user's status the web UI owns (mustChangePassword,
// sessionsValidAfter, lastLogin); the operator patches the others.
func (s *Store) PatchUserStatus(ctx context.Context, user *idev1alpha1.WorkspaceUser, mutate func(*idev1alpha1.WorkspaceUserStatus)) error {
	orig := user.DeepCopy()
	mutate(&user.Status)
	return s.Client.Status().Patch(ctx, user, client.MergeFrom(orig), client.FieldOwner(FieldManager))
}

// DeleteUser deletes a user; the operator removes the namespace (FP2-F-02).
func (s *Store) DeleteUser(ctx context.Context, user *idev1alpha1.WorkspaceUser) error {
	return client.IgnoreNotFound(s.Client.Delete(ctx, user, client.Preconditions{UID: &user.UID}))
}

// PasswordHash returns the stored password hash of a local user, or ErrNotFound.
func (s *Store) PasswordHash(ctx context.Context, username string) (string, error) {
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: s.passwordNamespace(), Name: naming.PasswordSecretName(username)}
	if err := s.Client.Get(ctx, key, secret); err != nil {
		return "", notFound(err)
	}
	hash := string(secret.Data[passwordHashKey])
	if hash == "" {
		return "", ErrNotFound
	}
	return hash, nil
}

// SetPasswordHash creates or replaces the password Secret of a local user.
func (s *Store) SetPasswordHash(ctx context.Context, username, hash string) error {
	secret := &corev1.Secret{
		Name: naming.PasswordSecretName(username), Namespace: s.passwordNamespace(),
		Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI, naming.LabelUser: username},
		Type:   corev1.SecretTypeOpaque,
		Data:   map[string][]byte{passwordHashKey: []byte(hash)},
	}
	err := s.Client.Create(ctx, secret, client.FieldOwner(FieldManager))
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKeyFromObject(secret), existing); err != nil {
		return err
	}
	existing.Data = secret.Data
	existing.Labels = secret.Labels
	return s.Client.Update(ctx, existing, client.FieldOwner(FieldManager))
}

// DeletePasswordSecret removes the password Secret of a user, if any.
func (s *Store) DeletePasswordSecret(ctx context.Context, username string) error {
	secret := &corev1.Secret{Name: naming.PasswordSecretName(username), Namespace: s.passwordNamespace()}
	return client.IgnoreNotFound(s.Client.Delete(ctx, secret))
}

func (s *Store) passwordNamespace() string {
	if s.PasswordNamespace != "" {
		return s.PasswordNamespace
	}
	return s.SystemNamespace
}

// EnsureSecretValue returns the value under key in a Secret of the system namespace, creating the
// Secret with generate() when it does not exist. Replicas starting at the same time agree on one
// value: whoever creates the Secret first wins, the others read it.
func (s *Store) EnsureSecretValue(ctx context.Context, name, key string, generate func() ([]byte, error)) ([]byte, error) {
	secret := &corev1.Secret{}
	objKey := client.ObjectKey{Namespace: s.SystemNamespace, Name: name}
	err := s.Client.Get(ctx, objKey, secret)
	switch {
	case err == nil:
		if v := secret.Data[key]; len(v) > 0 {
			return v, nil
		}
		return nil, fmt.Errorf("secret %s/%s has no key %q", s.SystemNamespace, name, key)
	case !apierrors.IsNotFound(err):
		return nil, err
	}
	value, err := generate()
	if err != nil {
		return nil, err
	}
	secret = &corev1.Secret{
		Name: name, Namespace: s.SystemNamespace,
		Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI},
		Type:   corev1.SecretTypeOpaque,
		Data:   map[string][]byte{key: value},
	}
	if err := s.Client.Create(ctx, secret, client.FieldOwner(FieldManager)); err != nil {
		if !apierrors.IsAlreadyExists(err) {
			return nil, err
		}
		return s.EnsureSecretValue(ctx, name, key, func() ([]byte, error) {
			return nil, errors.New("secret vanished after a concurrent create")
		})
	}
	return value, nil
}

// SecretValue returns the value under key in a Secret of the system namespace, or ErrNotFound.
func (s *Store) SecretValue(ctx context.Context, name, key string) ([]byte, error) {
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.SystemNamespace, Name: name}, secret); err != nil {
		return nil, notFound(err)
	}
	v, ok := secret.Data[key]
	if !ok {
		return nil, fmt.Errorf("secret %s/%s has no key %q: %w", s.SystemNamespace, name, key, ErrNotFound)
	}
	return v, nil
}

// Now returns metav1.Time for status timestamps.
func Now(t time.Time) *metav1.Time {
	mt := metav1.NewTime(t.UTC().Truncate(time.Second))
	return &mt
}

func notFound(err error) error {
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}
