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
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	testBase      = "ide.example.test"
	testSystemNS  = "ide-system"
	testPassword  = "correct horse battery"
	testPassword2 = "staple battery horse"
)

// testHash is computed once: argon2id is deliberately slow.
var testHash = sync.OnceValue(func() string {
	h, err := HashPassword(testPassword)
	if err != nil {
		panic(err)
	}
	return h
})

// env is a web UI auth service on a fake cluster with a controllable clock.
type env struct {
	t     *testing.T
	svc   *Service
	store *k8s.Store
	c     client.Client
	mux   *http.ServeMux
	now   time.Time
}

func newEnv(t *testing.T, oidcCfg *OIDCConfig, objs ...client.Object) *env {
	t.Helper()
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&idev1alpha1.WorkspaceUser{}).
		WithIndex(&idev1alpha1.WorkspaceUser{}, k8s.OIDCIdentityIndex, k8s.IndexOIDCIdentity).
		Build()
	return newReplica(t, oidcCfg, c)
}

// newReplica is a web UI on an existing cluster, such as a second replica of another env.
func newReplica(t *testing.T, oidcCfg *OIDCConfig, c client.Client) *env {
	t.Helper()
	store := &k8s.Store{Client: c, SystemNamespace: testSystemNS}
	svc, err := NewService(Config{BaseDomain: testBase, OIDC: oidcCfg}, store, testCodec(t),
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, svc: svc, store: store, c: c, mux: http.NewServeMux(), now: testNow}
	svc.SetClock(func() time.Time { return e.now })
	svc.Register(e.mux)
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	// Stand-ins for the API routes behind the session and admin checks.
	e.mux.Handle("GET /api/test", svc.RequireSession(ok))
	e.mux.Handle("POST /api/test", svc.RequireSession(ok))
	e.mux.Handle("GET /api/admin-test", svc.RequireSession(RequireAdmin(ok)))
	return e
}

func localUser(name string, role idev1alpha1.UserRole) *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: name,
		Spec: idev1alpha1.WorkspaceUserSpec{
			Email: name + "@example.test", Role: role,
			Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthLocal, Local: &idev1alpha1.LocalAuth{
				PasswordSecretRef: idev1alpha1.SecretReference{Name: naming.PasswordSecretName(name)},
			}},
		},
	}
}

func oidcUser(name, issuer, subject string) *idev1alpha1.WorkspaceUser {
	return &idev1alpha1.WorkspaceUser{
		Name: name,
		Spec: idev1alpha1.WorkspaceUserSpec{
			Email: name + "@example.test", Role: idev1alpha1.RoleUser,
			Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthOIDC,
				OIDC: &idev1alpha1.OIDCAuth{Issuer: issuer, Subject: subject}},
		},
	}
}

func disabled(u *idev1alpha1.WorkspaceUser) *idev1alpha1.WorkspaceUser {
	u.Spec.Disabled = true
	return u
}

func passwordSecret(username string) *corev1.Secret {
	return &corev1.Secret{
		Name: naming.PasswordSecretName(username), Namespace: testSystemNS,
		Data: map[string][]byte{"hash": []byte(testHash())},
	}
}

// workspace returns a running workspace of alice.
func workspace(name string) *idev1alpha1.Workspace {
	return &idev1alpha1.Workspace{
		Name: name, Namespace: naming.Namespace("alice"),
		Spec:   idev1alpha1.WorkspaceSpec{Owner: "alice", Running: true},
		Status: idev1alpha1.WorkspaceStatus{Phase: idev1alpha1.PhaseRunning},
	}
}

// notRunning returns a workspace in another state.
func notRunning(ws *idev1alpha1.Workspace, running bool, phase idev1alpha1.WorkspacePhase) *idev1alpha1.Workspace {
	ws.Spec.Running, ws.Status.Phase = running, phase
	return ws
}

// standardObjects: alice and bob (users), root (admin), carol (disabled), all with testPassword;
// alice owns the workspaces backend and frontend.
func standardObjects() []client.Object {
	users := []string{"alice", "bob", "root", "carol"}
	objs := make([]client.Object, 0, 6+len(users))
	objs = append(objs,
		localUser("alice", idev1alpha1.RoleUser), localUser("bob", idev1alpha1.RoleUser),
		localUser("root", idev1alpha1.RoleAdmin), disabled(localUser("carol", idev1alpha1.RoleUser)),
		workspace("backend"), workspace("frontend"),
	)
	for _, u := range users {
		objs = append(objs, passwordSecret(u))
	}
	return objs
}

// user reads a user back from the fake cluster.
func (e *env) user(name string) *idev1alpha1.WorkspaceUser {
	e.t.Helper()
	u, err := e.store.GetUser(context.Background(), name)
	if err != nil {
		e.t.Fatalf("user %s: %v", name, err)
	}
	return u
}

// sessionCookie returns an app session cookie of user issued at iat.
func (e *env) sessionCookie(user string, iat time.Time) *http.Cookie {
	e.t.Helper()
	v, err := e.svc.codec.Seal(PurposeSession, Session{User: user, IssuedAt: iat.Unix(), CSRF: "csrf-" + user},
		iat.Add(SessionTTL))
	if err != nil {
		e.t.Fatal(err)
	}
	return requestCookie(CookieSession, v)
}

// workspaceCookie returns a workspace cookie of user for host issued at iat.
func (e *env) workspaceCookie(user, host string, iat time.Time) *http.Cookie {
	e.t.Helper()
	v, err := e.svc.codec.Seal(PurposeWorkspace, workspaceCookie{User: user, Host: host, IssuedAt: iat.Unix()},
		iat.Add(WorkspaceTTL))
	if err != nil {
		e.t.Fatal(err)
	}
	return requestCookie(CookieWorkspace, v)
}

// requestCookie is a cookie as a browser sends it; the attributes mirror setCookie.
func requestCookie(name, value string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// appRequest builds a request to the app host. Writes carry the app's Origin; csrf, if set, goes
// into the CSRF header.
func (e *env) appRequest(method, target string, body any, csrf string, cookies ...*http.Cookie) *http.Request {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "https://"+naming.AppHost(testBase)+target, r)
	if !safeMethod(method) {
		req.Header.Set("Origin", e.svc.AppOrigin())
	}
	if csrf != "" {
		req.Header.Set(headerCSRF, csrf)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	return req
}

func (e *env) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

// responseCookie returns the cookie name set by a response, or nil.
func responseCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}
	return v
}
