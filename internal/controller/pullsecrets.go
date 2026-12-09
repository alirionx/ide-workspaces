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
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	wsbuilder "github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// +kubebuilder:rbac:groups=ide.appscape.xyz,resources=imagerepositories,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch;create;update;patch;delete

// pullSource is the pull Secret of an image repository (FP11-F-07, ADR-0019).
type pullSource struct {
	// referenced is true when the repository has pull credentials: the workspace pods then
	// reference the copy. It depends only on the repository's spec, so a Secret that is missing
	// for a moment does not restart workspaces.
	referenced bool
	// secret is the Secret in the pull-secret namespace, nil if it is missing or not a
	// kubernetes.io/dockerconfigjson Secret.
	secret *corev1.Secret
}

// lookupPullSource reads an image repository and its pull Secret. A missing repository, one
// without pull credentials, or an empty pull-secret namespace (copies disabled) yield nothing.
func lookupPullSource(ctx context.Context, c client.Reader, pullNamespace, repo string) (pullSource, error) {
	if pullNamespace == "" || repo == "" {
		return pullSource{}, nil
	}
	ir := &idev1alpha1.ImageRepository{}
	if err := c.Get(ctx, types.NamespacedName{Name: repo}, ir); err != nil {
		return pullSource{}, client.IgnoreNotFound(err)
	}
	if ir.Spec.PullSecretRef == nil {
		return pullSource{}, nil
	}
	src := pullSource{referenced: true}
	secret := &corev1.Secret{}
	err := c.Get(ctx, types.NamespacedName{Namespace: pullNamespace, Name: ir.Spec.PullSecretRef.Name}, secret)
	switch {
	case apierrors.IsNotFound(err):
		log.FromContext(ctx).Info("The pull Secret of an image repository is missing",
			"imageRepository", repo, "secret", ir.Spec.PullSecretRef.Name)
	case err != nil:
		return pullSource{}, err
	case secret.Type != corev1.SecretTypeDockerConfigJson || len(secret.Data[corev1.DockerConfigJsonKey]) == 0:
		log.FromContext(ctx).Info("The pull Secret of an image repository is no kubernetes.io/dockerconfigjson Secret",
			"imageRepository", repo, "secret", ir.Spec.PullSecretRef.Name)
	default:
		src.secret = secret
	}
	return src, nil
}

// syncPullSecretCopy applies the copy of a repository's pull Secret in a user namespace, or
// deletes the copy when there is nothing to copy.
func syncPullSecretCopy(ctx context.Context, c client.Client, username, repo string, src pullSource) error {
	if src.secret != nil {
		if err := apply(ctx, c, wsbuilder.PullSecretCopy(username, repo, src.secret)); err != nil {
			return fmt.Errorf("applying pull Secret %s: %w", naming.PullSecretCopyName(repo), err)
		}
		return nil
	}
	return deletePullSecretCopy(ctx, c, naming.Namespace(username), repo)
}

func deletePullSecretCopy(ctx context.Context, c client.Client, namespace, repo string) error {
	copied := &corev1.Secret{}
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: naming.PullSecretCopyName(repo)}, copied)
	if err != nil || !managedByOperator(copied) {
		return client.IgnoreNotFound(err)
	}
	log.FromContext(ctx).Info("Deleting pull Secret copy", "namespace", namespace, "secret", copied.Name)
	return client.IgnoreNotFound(c.Delete(ctx, copied))
}

// reconcilePullSecrets keeps the pull Secret copies of a user namespace in step (FP11-F-07): a
// copy exists for every image repository that a Deployment of the namespace references or that
// the template of one of its workspaces names, as long as the repository has pull credentials;
// any other copy is deleted. Counting the templates as well keeps a copy that a workspace has
// just created before its Deployment reaches the cache.
func (r *WorkspaceUserReconciler) reconcilePullSecrets(ctx context.Context, user *idev1alpha1.WorkspaceUser) error {
	nsName := naming.Namespace(user.Name)
	needed, err := r.neededPullRepos(ctx, nsName)
	if err != nil {
		return err
	}
	for _, repo := range needed {
		src, err := lookupPullSource(ctx, r.Client, r.PullSecretNamespace, repo)
		if err != nil {
			return err
		}
		if err := syncPullSecretCopy(ctx, r.Client, user.Name, repo, src); err != nil {
			return err
		}
	}

	copies := &corev1.SecretList{}
	if err := r.List(ctx, copies, client.InNamespace(nsName), client.HasLabels{naming.LabelImageRepository},
		client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator}); err != nil {
		return fmt.Errorf("listing pull Secret copies: %w", err)
	}
	for i := range copies.Items {
		repo, ok := naming.RepoFromPullSecretCopy(copies.Items[i].Name)
		if ok && slices.Contains(needed, repo) {
			continue
		}
		log.FromContext(ctx).Info("Deleting unused pull Secret copy", "namespace", nsName, "secret", copies.Items[i].Name)
		if err := r.Delete(ctx, &copies.Items[i]); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}

// neededPullRepos returns the image repositories whose pull Secret a user namespace needs, sorted.
func (r *WorkspaceUserReconciler) neededPullRepos(ctx context.Context, nsName string) ([]string, error) {
	var repos []string
	deployments := &appsv1.DeploymentList{}
	if err := r.List(ctx, deployments, client.InNamespace(nsName),
		client.MatchingLabels{naming.LabelManagedBy: naming.ManagedByOperator}); err != nil {
		return nil, fmt.Errorf("listing Deployments: %w", err)
	}
	for i := range deployments.Items {
		for _, ref := range deployments.Items[i].Spec.Template.Spec.ImagePullSecrets {
			if repo, ok := naming.RepoFromPullSecretCopy(ref.Name); ok {
				repos = append(repos, repo)
			}
		}
	}

	workspaces := &idev1alpha1.WorkspaceList{}
	if err := r.List(ctx, workspaces, client.InNamespace(nsName)); err != nil {
		return nil, fmt.Errorf("listing workspaces: %w", err)
	}
	for i := range workspaces.Items {
		if !workspaces.Items[i].DeletionTimestamp.IsZero() {
			continue
		}
		tmpl := &idev1alpha1.WorkspaceTemplate{}
		err := r.Get(ctx, types.NamespacedName{Name: workspaces.Items[i].Spec.Template}, tmpl)
		if client.IgnoreNotFound(err) != nil {
			return nil, err
		}
		if err == nil && tmpl.Spec.ImageRepository != "" {
			repos = append(repos, tmpl.Spec.ImageRepository)
		}
	}
	slices.Sort(repos)
	return slices.Compact(repos), nil
}
