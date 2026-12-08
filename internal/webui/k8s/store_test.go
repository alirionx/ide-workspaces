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
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/alirionx/ide-workspaces/internal/naming"
)

// TestPasswordNamespace checks that password Secrets live in their own namespace, apart from the
// system namespace (ADR-0014).
func TestPasswordNamespace(t *testing.T) {
	scheme, err := Scheme()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, passwordNS, want string
	}{
		{name: "own namespace", passwordNS: "ide-passwords", want: "ide-passwords"},
		{name: "falls back to the system namespace", want: "ide-system"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(scheme).Build()
			s := &Store{Client: c, SystemNamespace: "ide-system", PasswordNamespace: tt.passwordNS}
			if err := s.SetPasswordHash(t.Context(), "alice", "hash"); err != nil {
				t.Fatal(err)
			}
			key := client.ObjectKey{Namespace: tt.want, Name: naming.PasswordSecretName("alice")}
			if err := c.Get(t.Context(), key, &corev1.Secret{}); err != nil {
				t.Fatalf("password Secret not in %s: %v", tt.want, err)
			}
			if h, err := s.PasswordHash(t.Context(), "alice"); err != nil || h != "hash" {
				t.Errorf("PasswordHash = %q, %v", h, err)
			}
			if err := s.DeletePasswordSecret(t.Context(), "alice"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.PasswordHash(t.Context(), "alice"); err != ErrNotFound {
				t.Errorf("after delete: %v, want ErrNotFound", err)
			}
		})
	}
}
