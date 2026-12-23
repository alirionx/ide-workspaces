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

package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// reconcileGitCredentials keeps the copy ws-git-credentials of a user namespace in step with the
// user's Secret in the Git credential namespace (FP13-F-05, ADR-0021): it holds the entries in the
// format of Git's credential store while the source has any, and is deleted otherwise. A source
// that cannot be read counts as empty; its content is never logged.
func (r *WorkspaceUserReconciler) reconcileGitCredentials(ctx context.Context, user *idev1alpha1.WorkspaceUser) error {
	entries, err := r.gitCredentials(ctx, user.Name)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		if err := apply(ctx, r.Client, wsbuilder.GitCredentialsCopy(user.Name, entries)); err != nil {
			return fmt.Errorf("applying %s: %w", naming.GitCredentialCopyName, err)
		}
		return nil
	}

	nsName := naming.Namespace(user.Name)
	copied := &corev1.Secret{}
	err = r.Get(ctx, types.NamespacedName{Namespace: nsName, Name: naming.GitCredentialCopyName}, copied)
	if err != nil || !managedByOperator(copied) {
		return client.IgnoreNotFound(err)
	}
	log.FromContext(ctx).Info("Deleting Git credential copy", "namespace", nsName)
	return client.IgnoreNotFound(r.Delete(ctx, copied))
}

// gitCredentials returns a user's entries from the Git credential namespace; none while the
// namespace is not configured or the Secret is missing or damaged.
func (r *WorkspaceUserReconciler) gitCredentials(ctx context.Context, username string) ([]gitcred.Entry, error) {
	if r.GitCredentialNamespace == "" {
		return nil, nil
	}
	name := naming.GitCredentialSecretName(username)
	source := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Namespace: r.GitCredentialNamespace, Name: name}, source)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := gitcred.Decode(source.Data[gitcred.DataKey])
	if err != nil {
		log.FromContext(ctx).Info("The Git credential Secret of a user cannot be read; the user namespace gets none",
			"secret", name, "namespace", r.GitCredentialNamespace)
		return nil, nil
	}
	return entries, nil
}
