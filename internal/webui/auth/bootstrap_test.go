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
	"log/slog"
	"net/http"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

const initialAdminSecret = "ide-workspaces-initial-admin"

func initialAdmin() InitialAdmin {
	return InitialAdmin{Username: "admin", Email: "admin@example.test", SecretName: initialAdminSecret}
}

func TestEnsureInitialAdmin_FP4_F_02(t *testing.T) {
	log := slog.New(slog.DiscardHandler)

	t.Run("generated password", func(t *testing.T) {
		e := newEnv(t, nil)
		if err := EnsureInitialAdmin(t.Context(), e.store, initialAdmin(), log); err != nil {
			t.Fatal(err)
		}
		u := e.user("admin")
		if u.Spec.Role != idev1alpha1.RoleAdmin || u.Spec.Auth.Type != idev1alpha1.AuthLocal || !u.Status.MustChangePassword {
			t.Errorf("initial admin = %+v %+v", u.Spec, u.Status)
		}
		password, err := e.store.SecretValue(t.Context(), initialAdminSecret, InitialPasswordKey)
		if err != nil || CheckPasswordPolicy(string(password)) != nil {
			t.Fatalf("generated password: %v", err)
		}
		// A second start (or replica) changes nothing.
		if err := EnsureInitialAdmin(t.Context(), e.store, initialAdmin(), log); err != nil {
			t.Fatal(err)
		}
		again, _ := e.store.SecretValue(t.Context(), initialAdminSecret, InitialPasswordKey)
		if string(again) != string(password) {
			t.Error("a second start replaced the password")
		}
		// The password signs in, and the admin must change it first.
		rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "admin", Password: string(password)}, ""))
		if rec.Code != http.StatusOK || !decode[MeResponse](t, rec).MustChangePassword {
			t.Errorf("sign-in = %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("password from an existing secret", func(t *testing.T) {
		secret := &corev1.Secret{
			Name: initialAdminSecret, Namespace: testSystemNS,
			Data: map[string][]byte{InitialPasswordKey: []byte(testPassword)},
		}
		e := newEnv(t, nil, secret)
		if err := EnsureInitialAdmin(t.Context(), e.store, initialAdmin(), log); err != nil {
			t.Fatal(err)
		}
		rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "admin", Password: testPassword}, ""))
		if rec.Code != http.StatusOK {
			t.Errorf("sign-in = %d", rec.Code)
		}
	})

	tests := []struct {
		name  string
		admin InitialAdmin
		objs  []client.Object
	}{
		{name: "weak password in the secret", admin: initialAdmin(), objs: []client.Object{&corev1.Secret{
			Name: initialAdminSecret, Namespace: testSystemNS,
			Data: map[string][]byte{InitialPasswordKey: []byte("short")},
		}}},
		{name: "username taken by a user", admin: initialAdmin(), objs: []client.Object{localUser("admin", idev1alpha1.RoleUser)}},
		{name: "reserved username", admin: InitialAdmin{Username: "www", SecretName: initialAdminSecret}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil, tt.objs...)
			if err := EnsureInitialAdmin(t.Context(), e.store, tt.admin, log); err == nil {
				t.Error("want an error")
			}
			if ok, _ := e.store.AdminExists(t.Context()); ok {
				t.Error("an admin was created")
			}
		})
	}

	t.Run("an admin exists", func(t *testing.T) {
		e := newEnv(t, nil, localUser("boss", idev1alpha1.RoleAdmin))
		if err := EnsureInitialAdmin(t.Context(), e.store, initialAdmin(), log); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.GetUser(t.Context(), "admin"); err == nil {
			t.Error("admin was created although an admin exists")
		}
		if _, err := e.store.SecretValue(t.Context(), initialAdminSecret, InitialPasswordKey); err == nil {
			t.Error("a password secret was generated although an admin exists")
		}
	})
}

func TestLoadCodec_FP4_F_08(t *testing.T) {
	e := newEnv(t, nil)
	first, err := LoadCodec(t.Context(), e.store, "ide-workspaces-keys")
	if err != nil {
		t.Fatal(err)
	}
	// A second replica loads the same key and opens the first one's cookies.
	second, err := LoadCodec(t.Context(), e.store, "ide-workspaces-keys")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := first.Seal(PurposeSession, Session{User: "alice"}, testNow.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got Session
	if err := second.Open(PurposeSession, sealed, testNow, &got); err != nil || got.User != "alice" {
		t.Errorf("Open = %v, %+v", err, got)
	}
}
