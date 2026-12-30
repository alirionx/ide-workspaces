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

	corev1 "k8s.io/api/core/v1"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

// Settings returns the settings that apply and the PlatformSettings behind them, nil without any
// (FP9-F-18). They are read from the API server, so every replica acts on a change at once
// (FP9-F-19).
func (s *Store) Settings(ctx context.Context) (platform.Values, *idev1alpha1.PlatformSettings, error) {
	ps := &idev1alpha1.PlatformSettings{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: idev1alpha1.PlatformSettingsName}, ps); err != nil {
		if notFound(err) == ErrNotFound {
			return s.Defaults, nil, nil
		}
		return platform.Values{}, nil, err
	}
	values, err := s.Defaults.With(ps)
	return values, ps, err
}

// CachedSettings returns the PlatformSettings from the cache, nil without any: for the checks of
// every request, which must not call the API server (NF-14, FP17-F-07).
func (s *Store) CachedSettings(ctx context.Context) (*idev1alpha1.PlatformSettings, error) {
	var reader client.Reader = s.Client
	if s.Cache != nil {
		reader = s.Cache
	}
	ps := &idev1alpha1.PlatformSettings{}
	if err := reader.Get(ctx, client.ObjectKey{Name: idev1alpha1.PlatformSettingsName}, ps); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return ps, nil
}

// oidcClientSecretKey is the key of the OIDC client secret in its Secret.
const oidcClientSecretKey = "client-secret"

// OIDCClientSecret returns the client secret set in the UI, or ErrNotFound (FP17-F-05).
func (s *Store) OIDCClientSecret(ctx context.Context, ref *idev1alpha1.SecretReference) (string, error) {
	if ref == nil {
		return "", ErrNotFound
	}
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.passwordNamespace(), Name: ref.Name}, secret); err != nil {
		return "", notFound(err)
	}
	value := string(secret.Data[oidcClientSecretKey])
	if value == "" {
		return "", ErrNotFound
	}
	return value, nil
}

// CreateOIDCClientSecret stores a client secret in a new Secret, so the settings switch to it in
// one step (FP17-F-05).
func (s *Store) CreateOIDCClientSecret(ctx context.Context, value string) (*idev1alpha1.SecretReference, error) {
	secret := &corev1.Secret{
		Name: naming.OIDCClientSecretName(utilrand.String(8)), Namespace: s.passwordNamespace(),
		Labels: map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI},
		Type:   corev1.SecretTypeOpaque,
		Data:   map[string][]byte{oidcClientSecretKey: []byte(value)},
	}
	if err := s.Client.Create(ctx, secret, client.FieldOwner(FieldManager)); err != nil {
		return nil, err
	}
	return &idev1alpha1.SecretReference{Name: secret.Name}, nil
}

// DeleteOIDCClientSecret removes a client secret that is no longer used. It touches only Secrets
// this web UI names, whatever the reference says.
func (s *Store) DeleteOIDCClientSecret(ctx context.Context, ref *idev1alpha1.SecretReference) error {
	if ref == nil || !naming.IsOIDCClientSecret(ref.Name) {
		return nil
	}
	return client.IgnoreNotFound(s.Client.Delete(ctx, &corev1.Secret{Name: ref.Name, Namespace: s.passwordNamespace()}))
}

// SaveSettings creates the PlatformSettings or updates those read before; a change made in the
// meantime gives an AlreadyExists or Conflict error (FP9-F-24).
func (s *Store) SaveSettings(ctx context.Context, ps *idev1alpha1.PlatformSettings) error {
	if ps.ResourceVersion == "" {
		return s.Client.Create(ctx, ps, client.FieldOwner(FieldManager))
	}
	return s.Client.Update(ctx, ps, client.FieldOwner(FieldManager))
}

// UserLimits returns the limits that apply to a user (FP9-F-02).
func (s *Store) UserLimits(ctx context.Context, username string) (idev1alpha1.UserLimits, error) {
	values, _, err := s.Settings(ctx)
	if err != nil {
		return idev1alpha1.UserLimits{}, err
	}
	user, err := s.GetUser(ctx, username)
	if err != nil && err != ErrNotFound {
		return idev1alpha1.UserLimits{}, err
	}
	return limits.For(user, values.UserLimits), nil
}

// HomeVolumes returns all home volumes of a user, retained or not, from the API server.
func (s *Store) HomeVolumes(ctx context.Context, username string) ([]corev1.PersistentVolumeClaim, error) {
	return s.volumes(ctx, client.InNamespace(naming.Namespace(username)))
}

// AllHomeVolumes returns the home volumes of all users, for admins (FP9-F-15).
func (s *Store) AllHomeVolumes(ctx context.Context) ([]corev1.PersistentVolumeClaim, error) {
	return s.volumes(ctx)
}

func (s *Store) volumes(ctx context.Context, opts ...client.ListOption) ([]corev1.PersistentVolumeClaim, error) {
	list := &corev1.PersistentVolumeClaimList{}
	opts = append(opts, client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator})
	if err := s.Client.List(ctx, list, opts...); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// Usage returns what a user uses of the limits (FP9-F-08).
func (s *Store) Usage(ctx context.Context, username string) (limits.Usage, error) {
	workspaces, err := s.ListWorkspaces(ctx, username)
	if err != nil {
		return limits.Usage{}, err
	}
	volumes, err := s.HomeVolumes(ctx, username)
	if err != nil {
		return limits.Usage{}, err
	}
	return limits.Use(workspaces, volumes), nil
}
