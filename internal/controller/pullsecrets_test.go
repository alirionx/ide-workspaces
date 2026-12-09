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
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// dockerConfig is a registry credential of the tests; it grants nothing.
func dockerConfig(user string) []byte {
	return fmt.Appendf(nil, `{"auths":{"ghcr.io":{"username":%q,"password":"x"}}}`, user)
}

func newPullSource(name string, data []byte) *corev1.Secret {
	return &corev1.Secret{
		Name: name, Namespace: testPullNamespace,
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{corev1.DockerConfigJsonKey: data},
	}
}

func newImageRepository(name, pullSecret string) *idev1alpha1.ImageRepository {
	repo := &idev1alpha1.ImageRepository{
		Name: name,
		Spec: idev1alpha1.ImageRepositorySpec{
			Provider:       idev1alpha1.ProviderGitHub,
			URL:            "https://github.com/example/" + name,
			TokenSecretRef: idev1alpha1.SecretReference{Name: naming.ImageRepoTokenSecretName(name)},
		},
	}
	if pullSecret != "" {
		repo.Spec.PullSecretRef = &idev1alpha1.SecretReference{Name: pullSecret}
	}
	return repo
}

// waitPullSecrets waits until the workspace's Deployment references exactly the given Secrets.
func waitPullSecrets(t *testing.T, ws *idev1alpha1.Workspace, want ...string) {
	t.Helper()
	eventually(t, fmt.Sprintf("imagePullSecrets %v", want), func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		var got []string
		for _, ref := range d.Spec.Template.Spec.ImagePullSecrets {
			got = append(got, ref.Name)
		}
		if !slices.Equal(got, want) {
			return fmt.Errorf("imagePullSecrets are %v", got)
		}
		return nil
	})
}

// waitCopy waits until the copy of a repository's pull Secret holds data, or, with nil, is gone.
func waitCopy(t *testing.T, namespace, repo string, data []byte) {
	t.Helper()
	eventually(t, "pull Secret copy of "+repo, func() error {
		copied := &corev1.Secret{}
		err := get(copied, namespace, naming.PullSecretCopyName(repo))
		switch {
		case data == nil && apierrors.IsNotFound(err):
			return nil
		case data == nil && err == nil:
			return fmt.Errorf("the copy still exists")
		case err != nil:
			return err
		case string(copied.Data[corev1.DockerConfigJsonKey]) != string(data):
			return fmt.Errorf("the copy holds other credentials")
		case copied.Type != corev1.SecretTypeDockerConfigJson ||
			copied.Labels[naming.LabelImageRepository] != repo || !managedByOperator(copied):
			return fmt.Errorf("type %s, labels %v", copied.Type, copied.Labels)
		}
		return nil
	})
}

// TestPullSecretCopies_FP11_F_07 copies an image repository's pull Secret into the namespace of a
// workspace whose template names the repository, follows rotation and removed credentials, and
// removes the copy with the last workspace that uses it.
func TestPullSecretCopies_FP11_F_07(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	source := newPullSource(naming.ImageRepoPullSecretName("ps-private"), dockerConfig("first"))
	create(t, source)
	repo := newImageRepository("ps-private", source.Name)
	create(t, repo)
	create(t, newImageRepository("ps-public", ""))

	tmpl := newTemplate("ps-tmpl", "ghcr.io/example/devbox:1.0.0")
	tmpl.Spec.ImageRepository = repo.Name
	create(t, tmpl)
	publicTmpl := newTemplate("ps-public-tmpl", "ghcr.io/example/public:1.0.0")
	publicTmpl.Spec.ImageRepository = "ps-public"
	create(t, publicTmpl)

	user := createUser(t, "pullu")
	ns := user.Status.Namespace
	ws := newWorkspace("pullu", "private", tmpl.Name)
	create(t, ws)
	public := newWorkspace("pullu", "public", publicTmpl.Name)
	create(t, public)

	waitPullSecrets(t, ws, naming.PullSecretCopyName(repo.Name))
	waitCopy(t, ns, repo.Name, dockerConfig("first"))
	waitPullSecrets(t, public) // no pull credentials: nothing to reference
	waitCopy(t, ns, "ps-public", nil)

	// A rotated credential reaches the copy without touching the Deployment.
	update(t, source, func() { source.Data[corev1.DockerConfigJsonKey] = dockerConfig("second") })
	waitCopy(t, ns, repo.Name, dockerConfig("second"))

	// A copy changed or deleted by hand is repaired.
	if err := k8s.Delete(ctx, &corev1.Secret{Name: naming.PullSecretCopyName(repo.Name), Namespace: ns}); err != nil {
		t.Fatal(err)
	}
	waitCopy(t, ns, repo.Name, dockerConfig("second"))

	// Without pull credentials the reference and the copy go; with them they come back.
	update(t, repo, func() { repo.Spec.PullSecretRef = nil })
	waitPullSecrets(t, ws)
	waitCopy(t, ns, repo.Name, nil)
	update(t, repo, func() { repo.Spec.PullSecretRef = &idev1alpha1.SecretReference{Name: source.Name} })
	waitPullSecrets(t, ws, naming.PullSecretCopyName(repo.Name))
	waitCopy(t, ns, repo.Name, dockerConfig("second"))

	// The copy goes with the last workspace that uses it. envtest runs no garbage collector, so
	// the test deletes the Deployment, as the collector would.
	if err := k8s.Delete(ctx, ws); err != nil {
		t.Fatal(err)
	}
	eventually(t, "workspace deleted", func() error {
		if err := get(&idev1alpha1.Workspace{}, ws.Namespace, ws.Name); !apierrors.IsNotFound(err) {
			return fmt.Errorf("workspace still exists: %v", err)
		}
		return nil
	})
	consistently(t, "copy kept while the Deployment references it", func() error {
		return get(&corev1.Secret{}, ns, naming.PullSecretCopyName(repo.Name))
	})
	if err := k8s.Delete(ctx, &appsv1.Deployment{Name: naming.DeploymentName(ws.Name), Namespace: ns}); err != nil {
		t.Fatal(err)
	}
	waitCopy(t, ns, repo.Name, nil)
}

// TestPullSecretWithoutTemplate_FP11_F_07 keeps the reference and the copy of a workspace whose
// template was deleted, like its environment (FP2-F-06).
func TestPullSecretWithoutTemplate_FP11_F_07(t *testing.T) {
	requireEnvtest(t)
	source := newPullSource(naming.ImageRepoPullSecretName("ps-orphan"), dockerConfig("orphan"))
	create(t, source)
	create(t, newImageRepository("ps-orphan", source.Name))
	tmpl := newTemplate("ps-orphan-tmpl", "ghcr.io/example/devbox:1.0.0")
	tmpl.Spec.ImageRepository = "ps-orphan"
	create(t, tmpl)
	user := createUser(t, "pullorphan")
	ws := newWorkspace("pullorphan", "orphan", tmpl.Name)
	create(t, ws)
	waitPullSecrets(t, ws, naming.PullSecretCopyName("ps-orphan"))
	waitCopy(t, user.Status.Namespace, "ps-orphan", dockerConfig("orphan"))

	if err := k8s.Delete(context.Background(), tmpl); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, ws, idev1alpha1.ConditionTemplateFound, metav1.ConditionFalse, idev1alpha1.ReasonTemplateNotFound)
	consistently(t, "reference and copy kept", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		if len(d.Spec.Template.Spec.ImagePullSecrets) != 1 {
			return fmt.Errorf("imagePullSecrets are %v", d.Spec.Template.Spec.ImagePullSecrets)
		}
		return get(&corev1.Secret{}, user.Status.Namespace, naming.PullSecretCopyName("ps-orphan"))
	})
}
