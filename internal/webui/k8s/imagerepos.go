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
	"encoding/base64"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// repoTokenKey is the key of the repository token in its Secret.
const repoTokenKey = "token"

// ListImageRepositories returns all image repositories from the cache (FP-11).
func (s *Store) ListImageRepositories(ctx context.Context) ([]idev1alpha1.ImageRepository, error) {
	list := &idev1alpha1.ImageRepositoryList{}
	if err := s.Client.List(ctx, list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// GetImageRepository returns an image repository from the cache, or ErrNotFound.
func (s *Store) GetImageRepository(ctx context.Context, name string) (*idev1alpha1.ImageRepository, error) {
	r := &idev1alpha1.ImageRepository{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: name}, r); err != nil {
		return nil, notFound(err)
	}
	return r, nil
}

// CreateImageRepository creates an image repository; AlreadyExists when the name is taken.
func (s *Store) CreateImageRepository(ctx context.Context, r *idev1alpha1.ImageRepository) error {
	return s.Client.Create(ctx, r, client.FieldOwner(FieldManager))
}

// UpdateImageRepository writes a changed image repository; Conflict when it changed meanwhile.
func (s *Store) UpdateImageRepository(ctx context.Context, r *idev1alpha1.ImageRepository) error {
	return s.Client.Update(ctx, r, client.FieldOwner(FieldManager))
}

// DeleteImageRepository deletes an image repository and its Secrets (FP11-F-08).
func (s *Store) DeleteImageRepository(ctx context.Context, r *idev1alpha1.ImageRepository) error {
	if err := s.DeleteImageRepoPullSecret(ctx, r.Name); err != nil {
		return err
	}
	token := &corev1.Secret{Name: naming.ImageRepoTokenSecretName(r.Name), Namespace: s.passwordNamespace()}
	if err := client.IgnoreNotFound(s.Client.Delete(ctx, token)); err != nil {
		return err
	}
	return client.IgnoreNotFound(s.Client.Delete(ctx, r, client.Preconditions{UID: &r.UID}))
}

// ImageRepoToken returns the token of an image repository, or ErrNotFound.
func (s *Store) ImageRepoToken(ctx context.Context, repo string) (string, error) {
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: s.passwordNamespace(), Name: naming.ImageRepoTokenSecretName(repo)}
	if err := s.Client.Get(ctx, key, secret); err != nil {
		return "", notFound(err)
	}
	if t := string(secret.Data[repoTokenKey]); t != "" {
		return t, nil
	}
	return "", ErrNotFound
}

// SetImageRepoToken creates or replaces the token Secret in the password namespace (ADR-0019),
// owned by the image repository so that it goes with it.
func (s *Store) SetImageRepoToken(ctx context.Context, r *idev1alpha1.ImageRepository, token string) error {
	return s.applySecret(ctx, &corev1.Secret{
		Name: naming.ImageRepoTokenSecretName(r.Name), Namespace: s.passwordNamespace(),
		Labels:          repoSecretLabels(r.Name),
		OwnerReferences: []metav1.OwnerReference{repoOwner(r)},
		Type:            corev1.SecretTypeOpaque,
		Data:            map[string][]byte{repoTokenKey: []byte(token)},
	})
}

// dockerConfig is the content of a kubernetes.io/dockerconfigjson Secret.
type dockerConfig struct {
	Auths map[string]dockerAuth `json:"auths"`
}

type dockerAuth struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Auth     string `json:"auth"`
}

// SetImageRepoPullSecret creates or replaces the pull Secret of an image repository in the
// pull-secret namespace (FP11-F-07), for the registry host.
func (s *Store) SetImageRepoPullSecret(ctx context.Context, r *idev1alpha1.ImageRepository, host, username, password string) error {
	if s.PullSecretNamespace == "" {
		return fmt.Errorf("the web UI has no pull-secret namespace (--pull-secret-namespace)")
	}
	cfg, err := json.Marshal(dockerConfig{Auths: map[string]dockerAuth{host: {
		Username: username, Password: password,
		Auth: base64.StdEncoding.EncodeToString([]byte(username + ":" + password)),
	}}})
	if err != nil {
		return err
	}
	return s.applySecret(ctx, &corev1.Secret{
		Name: naming.ImageRepoPullSecretName(r.Name), Namespace: s.PullSecretNamespace,
		Labels:          repoSecretLabels(r.Name),
		OwnerReferences: []metav1.OwnerReference{repoOwner(r)},
		Type:            corev1.SecretTypeDockerConfigJson,
		Data:            map[string][]byte{corev1.DockerConfigJsonKey: cfg},
	})
}

// ImageRepoPullCredentials returns the pull credentials of an image repository for host, or
// ErrNotFound when it has none.
func (s *Store) ImageRepoPullCredentials(ctx context.Context, repo, host string) (username, password string, err error) {
	if s.PullSecretNamespace == "" {
		return "", "", ErrNotFound
	}
	secret := &corev1.Secret{}
	key := client.ObjectKey{Namespace: s.PullSecretNamespace, Name: naming.ImageRepoPullSecretName(repo)}
	if err := s.Client.Get(ctx, key, secret); err != nil {
		return "", "", notFound(err)
	}
	var cfg dockerConfig
	if err := json.Unmarshal(secret.Data[corev1.DockerConfigJsonKey], &cfg); err != nil {
		return "", "", fmt.Errorf("the pull Secret %s/%s cannot be read", key.Namespace, key.Name)
	}
	a, ok := cfg.Auths[host]
	if !ok {
		return "", "", ErrNotFound
	}
	return a.Username, a.Password, nil
}

// DeleteImageRepoPullSecret removes the pull Secret of an image repository, if any.
func (s *Store) DeleteImageRepoPullSecret(ctx context.Context, repo string) error {
	if s.PullSecretNamespace == "" {
		return nil
	}
	secret := &corev1.Secret{Name: naming.ImageRepoPullSecretName(repo), Namespace: s.PullSecretNamespace}
	return client.IgnoreNotFound(s.Client.Delete(ctx, secret))
}

func repoSecretLabels(repo string) map[string]string {
	return map[string]string{naming.LabelManagedBy: naming.ManagedByWebUI, naming.LabelImageRepository: repo}
}

// repoOwner makes a Secret go with its image repository; a namespaced object may have a
// cluster-scoped owner.
func repoOwner(r *idev1alpha1.ImageRepository) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: idev1alpha1.GroupVersion.String(), Kind: "ImageRepository", Name: r.Name, UID: r.UID,
	}
}

// applySecret creates a Secret or replaces the data, labels and owners of an existing one. The
// web UI may only get, create, update and delete Secrets there, so this is not server-side apply.
func (s *Store) applySecret(ctx context.Context, secret *corev1.Secret) error {
	err := s.Client.Create(ctx, secret, client.FieldOwner(FieldManager))
	if !apierrors.IsAlreadyExists(err) {
		return err
	}
	existing := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKeyFromObject(secret), existing); err != nil {
		return err
	}
	if existing.Type != secret.Type {
		// The type of a Secret is immutable.
		if err := s.Client.Delete(ctx, existing, client.Preconditions{UID: &existing.UID}); err != nil {
			return err
		}
		return s.Client.Create(ctx, secret, client.FieldOwner(FieldManager))
	}
	existing.Data, existing.Labels, existing.OwnerReferences = secret.Data, secret.Labels, secret.OwnerReferences
	return s.Client.Update(ctx, existing, client.FieldOwner(FieldManager))
}
