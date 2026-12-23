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
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/alirionx/ide-workspaces/internal/gitcred"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

func gitSource(t *testing.T, username string, entries ...gitcred.Entry) *corev1.Secret {
	t.Helper()
	data, err := gitcred.Encode(entries)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{
		Name: naming.GitCredentialSecretName(username), Namespace: testGitNamespace,
		Data: map[string][]byte{gitcred.DataKey: data},
	}
}

// waitGitCopy waits until the user namespace's copy holds want in the credential-store format,
// or, with nil, is gone.
func waitGitCopy(t *testing.T, namespace string, want []byte) {
	t.Helper()
	eventually(t, "Git credential copy", func() error {
		copied := &corev1.Secret{}
		err := get(copied, namespace, naming.GitCredentialCopyName)
		switch {
		case want == nil && apierrors.IsNotFound(err):
			return nil
		case want == nil && err == nil:
			return fmt.Errorf("the copy still exists")
		case err != nil:
			return err
		case string(copied.Data[gitcred.StoreKey]) != string(want):
			return fmt.Errorf("the copy holds other credentials")
		case !managedByOperator(copied):
			return fmt.Errorf("labels %v", copied.Labels)
		}
		return nil
	})
}

// TestGitCredentialCopy_FP13_F_05 copies a user's Git credentials into the user namespace in the
// credential-store format, follows changes, repairs a deleted copy, and removes the copy when the
// source is damaged or gone. Another user's Secret does not reach this namespace.
func TestGitCredentialCopy_FP13_F_05(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	user := createUser(t, "gitu")
	other := createUser(t, "gito")
	ns := user.Status.Namespace
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	first := gitcred.Entry{Host: "github.com", Username: "gitu", Token: "first", UpdatedAt: at}
	second := gitcred.Entry{Host: "github.com", Username: "gitu", Token: "second", UpdatedAt: at}
	gitea := gitcred.Entry{Host: "gitea.example.com:3000", Username: "gitu", Token: "g", UpdatedAt: at}

	waitGitCopy(t, ns, nil)
	create(t, gitSource(t, other.Name, gitcred.Entry{Host: "github.com", Username: "o", Token: "o", UpdatedAt: at}))
	waitGitCopy(t, other.Status.Namespace, gitcred.Store([]gitcred.Entry{{Host: "github.com", Username: "o", Token: "o"}}))
	consistently(t, "no copy without own credentials", func() error {
		if err := get(&corev1.Secret{}, ns, naming.GitCredentialCopyName); !apierrors.IsNotFound(err) {
			return fmt.Errorf("copy: %v", err)
		}
		return nil
	})

	source := gitSource(t, user.Name, first)
	create(t, source)
	waitGitCopy(t, ns, gitcred.Store([]gitcred.Entry{first}))

	// A replaced token and a further host reach the copy.
	data, err := gitcred.Encode([]gitcred.Entry{second, gitea})
	if err != nil {
		t.Fatal(err)
	}
	update(t, source, func() { source.Data[gitcred.DataKey] = data })
	waitGitCopy(t, ns, gitcred.Store([]gitcred.Entry{second, gitea}))

	// A copy deleted by hand is repaired.
	if err := k8s.Delete(ctx, &corev1.Secret{Name: naming.GitCredentialCopyName, Namespace: ns}); err != nil {
		t.Fatal(err)
	}
	waitGitCopy(t, ns, gitcred.Store([]gitcred.Entry{second, gitea}))

	// A damaged source counts as empty; an empty list as well.
	update(t, source, func() { source.Data[gitcred.DataKey] = []byte("{") })
	waitGitCopy(t, ns, nil)
	update(t, source, func() { source.Data[gitcred.DataKey] = []byte("[]") })
	waitGitCopy(t, ns, nil)
	update(t, source, func() { source.Data[gitcred.DataKey] = data })
	waitGitCopy(t, ns, gitcred.Store([]gitcred.Entry{second, gitea}))

	// Without the source the copy goes.
	if err := k8s.Delete(ctx, source); err != nil {
		t.Fatal(err)
	}
	waitGitCopy(t, ns, nil)
}
