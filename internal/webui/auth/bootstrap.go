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

package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// Keys of the Secrets the web UI bootstraps.
const (
	MasterKeySecretKey     = "master-key"
	InitialPasswordKey     = "password"
	generatedPasswordBytes = 18 // 24 characters
)

// LoadCodec returns the codec with the master key from the keys Secret, which the first replica
// generates (FP4-F-08). Every replica uses the same key.
func LoadCodec(ctx context.Context, store *k8s.Store, secretName string) (*Codec, error) {
	key, err := store.EnsureSecretValue(ctx, secretName, MasterKeySecretKey, NewMasterKey)
	if err != nil {
		return nil, fmt.Errorf("loading the master key from secret %s: %w", secretName, err)
	}
	return NewCodec(key)
}

// InitialAdmin configures the admin created on first start (FP4-F-02).
type InitialAdmin struct {
	Username string
	Email    string
	// SecretName holds the password under the key "password": an existing Secret named in the
	// Helm values, or one the web UI generates (decision of 2026-12-05).
	SecretName string
}

// EnsureInitialAdmin creates a local admin who must change the password on first sign-in, unless
// an admin exists already.
func EnsureInitialAdmin(ctx context.Context, store *k8s.Store, admin InitialAdmin, log *slog.Logger) error {
	exists, err := store.AdminExists(ctx)
	if err != nil || exists {
		return err
	}
	if err := naming.ValidateUsername(admin.Username); err != nil {
		return fmt.Errorf("initial admin: %w", err)
	}
	if _, err := store.GetUser(ctx, admin.Username); err == nil {
		return fmt.Errorf("initial admin: no admin exists, but the username %q is taken by a user without the admin role; "+
			"grant that user the admin role with kubectl or choose another initial admin username", admin.Username)
	} else if !errors.Is(err, k8s.ErrNotFound) {
		return err
	}

	password, err := store.EnsureSecretValue(ctx, admin.SecretName, InitialPasswordKey, func() ([]byte, error) {
		s, err := RandomString(generatedPasswordBytes)
		return []byte(s), err
	})
	if err != nil {
		return fmt.Errorf("initial admin password: %w", err)
	}
	if err := CheckPasswordPolicy(string(password)); err != nil {
		return fmt.Errorf("initial admin password in secret %s: %w", admin.SecretName, err)
	}
	hash, err := HashPassword(string(password))
	if err != nil {
		return err
	}
	if err := store.SetPasswordHash(ctx, admin.Username, hash); err != nil {
		return err
	}
	user := &idev1alpha1.WorkspaceUser{
		Name: admin.Username,
		Spec: idev1alpha1.WorkspaceUserSpec{
			DisplayName: "Administrator", Email: admin.Email, Role: idev1alpha1.RoleAdmin,
			Auth: idev1alpha1.UserAuth{
				Type:  idev1alpha1.AuthLocal,
				Local: &idev1alpha1.LocalAuth{PasswordSecretRef: idev1alpha1.SecretReference{Name: naming.PasswordSecretName(admin.Username)}},
			},
		},
	}
	if err := store.CreateUser(ctx, user); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return nil // another replica was faster
		}
		return err
	}
	if err := store.PatchUserStatus(ctx, user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.MustChangePassword = true
	}); err != nil {
		return err
	}
	log.Info("Created the initial admin; the password is in the secret", "user", admin.Username, "secret", admin.SecretName)
	return nil
}
