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
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

func TestLogin_FP4_F_01(t *testing.T) {
	tests := []struct {
		name       string
		body       any
		origin     string // "" keeps the app origin, "-" removes it
		wantStatus int
		wantCode   string
	}{
		{name: "valid user", body: LoginRequest{Username: "alice", Password: testPassword}, wantStatus: http.StatusOK},
		{name: "username is case-insensitive", body: LoginRequest{Username: " Alice ", Password: testPassword},
			wantStatus: http.StatusOK},
		{name: "wrong password", body: LoginRequest{Username: "alice", Password: "wrong password!"},
			wantStatus: http.StatusUnauthorized, wantCode: httpx.CodeUnauthenticated},
		{name: "unknown user", body: LoginRequest{Username: "nobody", Password: testPassword},
			wantStatus: http.StatusUnauthorized, wantCode: httpx.CodeUnauthenticated},
		{name: "OIDC user has no password", body: LoginRequest{Username: "dave", Password: testPassword},
			wantStatus: http.StatusUnauthorized, wantCode: httpx.CodeUnauthenticated},
		{name: "disabled user", body: LoginRequest{Username: "carol", Password: testPassword},
			wantStatus: http.StatusForbidden, wantCode: httpx.CodeForbidden},
		{name: "foreign origin", body: LoginRequest{Username: "alice", Password: testPassword}, origin: "https://evil.test",
			wantStatus: http.StatusForbidden, wantCode: httpx.CodeCSRF},
		{name: "no origin", body: LoginRequest{Username: "alice", Password: testPassword}, origin: "-",
			wantStatus: http.StatusForbidden, wantCode: httpx.CodeCSRF},
		{name: "unknown field", body: map[string]string{"username": "alice", "password": testPassword, "role": "admin"},
			wantStatus: http.StatusBadRequest, wantCode: httpx.CodeInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, &OIDCConfig{Issuer: "https://idp.test"}, append(standardObjects(), oidcUser("dave", "https://idp.test", "dave-sub"))...)
			req := e.appRequest(http.MethodPost, "/api/auth/login", tt.body, "")
			switch tt.origin {
			case "":
			case "-":
				req.Header.Del("Origin")
			default:
				req.Header.Set("Origin", tt.origin)
			}
			rec := e.serve(req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			cookie := responseCookie(rec, CookieSession)
			if tt.wantStatus != http.StatusOK {
				if got := decode[httpx.ErrorResponse](t, rec); got.Code != tt.wantCode {
					t.Errorf("code = %q, want %q", got.Code, tt.wantCode)
				}
				if cookie != nil {
					t.Error("a failed sign-in set a session cookie")
				}
				return
			}
			got := decode[MeResponse](t, rec)
			if got.Username != "alice" || got.Role != "user" || got.AuthType != "local" || got.CSRFToken == "" {
				t.Errorf("me = %+v", got)
			}
			if cookie == nil || !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" ||
				cookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("session cookie = %+v, want host-only, Secure, HttpOnly, Lax", cookie)
			}
			if strings.Contains(rec.Body.String(), "argon2") {
				t.Error("the response shows the password hash")
			}
			if u := e.user("alice"); u.Status.LastLogin == nil || !u.Status.LastLogin.Time.Equal(testNow) {
				t.Errorf("lastLogin = %v, want %v", u.Status.LastLogin, testNow)
			}
			// The cookie opens the API.
			if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", cookie)); rec.Code != http.StatusOK {
				t.Errorf("GET /api/me with the new cookie = %d", rec.Code)
			}
		})
	}
}

func TestLoginRateLimits_FP4_F_14(t *testing.T) {
	t.Run("failures per username", func(t *testing.T) {
		e := newEnv(t, nil, standardObjects()...)
		for i := range userFailures {
			req := e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: "wrong password!"}, "")
			if rec := e.serve(req); rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d", i+1, rec.Code)
			}
		}
		// Even the right password is refused now, with Retry-After.
		rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: testPassword}, ""))
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("status = %d, Retry-After = %q", rec.Code, rec.Header().Get("Retry-After"))
		}
		// Alice from another client address is not locked out (FP6-F-05).
		other := e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: testPassword}, "")
		other.Header.Set("X-Forwarded-For", "198.51.100.7")
		if rec := e.serve(other); rec.Code != http.StatusOK {
			t.Errorf("alice from another address = %d", rec.Code)
		}
		// Other users are not affected.
		if rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "bob", Password: testPassword}, "")); rec.Code != http.StatusOK {
			t.Errorf("bob = %d", rec.Code)
		}
		// After the window, alice may sign in again.
		e.now = e.now.Add(userWindow + time.Second)
		if rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: testPassword}, "")); rec.Code != http.StatusOK {
			t.Errorf("after the window = %d", rec.Code)
		}
	})
	t.Run("attempts per client address", func(t *testing.T) {
		e := newEnv(t, nil, standardObjects()...)
		for i := range ipAttempts {
			// Different usernames, so only the address limit counts.
			req := e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: fmt.Sprintf("nobody%d", i), Password: "x"}, "")
			req.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.7")
			if rec := e.serve(req); rec.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d = %d", i+1, rec.Code)
			}
		}
		req := e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: testPassword}, "")
		req.Header.Set("X-Forwarded-For", "203.0.113.10, 198.51.100.7") // the client part is spoofable, the Gateway's entry not
		if rec := e.serve(req); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", rec.Code)
		}
	})
}

func TestRequireSession_NF_03(t *testing.T) {
	alice := func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }
	tests := []struct {
		name       string
		method     string
		path       string
		cookie     func(*env) *http.Cookie
		csrf       string
		origin     string
		setup      func(*env)
		wantStatus int
		wantCode   string
	}{
		{name: "read with session", method: http.MethodGet, path: "/api/test", cookie: alice, wantStatus: http.StatusOK},
		{name: "no cookie", method: http.MethodGet, path: "/api/test", wantStatus: http.StatusUnauthorized,
			wantCode: httpx.CodeUnauthenticated},
		{name: "tampered cookie", method: http.MethodGet, path: "/api/test",
			cookie: func(e *env) *http.Cookie {
				v := alice(e).Value
				return requestCookie(CookieSession, v[:len(v)-2]+"AA")
			}, wantStatus: http.StatusUnauthorized},
		{name: "workspace cookie value as session", method: http.MethodGet, path: "/api/test",
			cookie: func(e *env) *http.Cookie {
				return requestCookie(CookieSession, e.workspaceCookie("alice", "alice-backend."+testBase, testNow).Value)
			}, wantStatus: http.StatusUnauthorized},
		{name: "expired session", method: http.MethodGet, path: "/api/test", cookie: alice,
			setup: func(e *env) { e.now = e.now.Add(SessionTTL + time.Second) }, wantStatus: http.StatusUnauthorized},
		{name: "deleted user", method: http.MethodGet, path: "/api/test",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("ghost", testNow) }, wantStatus: http.StatusUnauthorized},
		{name: "disabled user", method: http.MethodGet, path: "/api/test",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("carol", testNow) }, wantStatus: http.StatusUnauthorized},
		{name: "write with token and origin", method: http.MethodPost, path: "/api/test", cookie: alice,
			csrf: "csrf-alice", wantStatus: http.StatusOK},
		{name: "write without token", method: http.MethodPost, path: "/api/test", cookie: alice,
			wantStatus: http.StatusForbidden, wantCode: httpx.CodeCSRF},
		{name: "write with another session's token", method: http.MethodPost, path: "/api/test", cookie: alice,
			csrf: "csrf-bob", wantStatus: http.StatusForbidden, wantCode: httpx.CodeCSRF},
		{name: "write from a foreign origin", method: http.MethodPost, path: "/api/test", cookie: alice,
			csrf: "csrf-alice", origin: "https://alice-backend." + testBase, wantStatus: http.StatusForbidden,
			wantCode: httpx.CodeCSRF},
		{name: "user on an admin route", method: http.MethodGet, path: "/api/admin-test", cookie: alice,
			wantStatus: http.StatusForbidden, wantCode: httpx.CodeForbidden},
		{name: "admin on an admin route", method: http.MethodGet, path: "/api/admin-test",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("root", testNow) }, wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil, standardObjects()...)
			var c *http.Cookie
			if tt.cookie != nil {
				c = tt.cookie(e)
			}
			if tt.setup != nil {
				tt.setup(e)
			}
			req := e.appRequest(tt.method, tt.path, nil, tt.csrf, c)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := e.serve(req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantCode != "" {
				if got := decode[httpx.ErrorResponse](t, rec); got.Code != tt.wantCode {
					t.Errorf("code = %q, want %q", got.Code, tt.wantCode)
				}
			}
		})
	}
}

func TestMustChangePassword_FP4_F_02(t *testing.T) {
	root := localUser("root", "admin")
	root.Status.MustChangePassword = true
	e := newEnv(t, nil, root, passwordSecret("root"))
	cookie := e.sessionCookie("root", testNow)

	rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", cookie))
	if rec.Code != http.StatusOK || !decode[MeResponse](t, rec).MustChangePassword {
		t.Fatalf("GET /api/me = %d %s", rec.Code, rec.Body)
	}
	rec = e.serve(e.appRequest(http.MethodGet, "/api/admin-test", nil, "", cookie))
	if got := decode[httpx.ErrorResponse](t, rec); rec.Code != http.StatusForbidden || got.Code != httpx.CodePasswordChangeRequired {
		t.Fatalf("other route = %d %+v", rec.Code, got)
	}

	rec = e.serve(e.appRequest(http.MethodPost, "/api/auth/password",
		ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: testPassword2}, "csrf-root", cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("changing the password = %d %s", rec.Code, rec.Body)
	}
	if e.user("root").Status.MustChangePassword {
		t.Error("mustChangePassword is still set")
	}
	newCookie := responseCookie(rec, CookieSession)
	if rec := e.serve(e.appRequest(http.MethodGet, "/api/admin-test", nil, "", newCookie)); rec.Code != http.StatusOK {
		t.Errorf("admin route after the change = %d", rec.Code)
	}
}

func TestChangePassword_FP4_F_01(t *testing.T) {
	tests := []struct {
		name       string
		user       string
		req        ChangePasswordRequest
		wantStatus int
	}{
		{name: "valid", user: "alice", req: ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: testPassword2},
			wantStatus: http.StatusOK},
		{name: "wrong current password", user: "alice",
			req: ChangePasswordRequest{CurrentPassword: "not the password", NewPassword: testPassword2}, wantStatus: http.StatusBadRequest},
		{name: "too short", user: "alice", req: ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: "short"},
			wantStatus: http.StatusBadRequest},
		{name: "unchanged", user: "alice", req: ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: testPassword},
			wantStatus: http.StatusBadRequest},
		{name: "OIDC user", user: "dave", req: ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: testPassword2},
			wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, &OIDCConfig{Issuer: "https://idp.test"}, append(standardObjects(), oidcUser("dave", "https://idp.test", "dave-sub"))...)
			e.now = testNow.Add(500 * time.Millisecond) // within the second the old session was issued in
			old := e.sessionCookie(tt.user, testNow)
			oldWS := e.workspaceCookie(tt.user, "alice-backend."+testBase, testNow)
			rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/password", tt.req, "csrf-"+tt.user, old))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			login := func(password string) int {
				return e.serve(e.appRequest(http.MethodPost, "/api/auth/login",
					LoginRequest{Username: tt.user, Password: password}, "")).Code
			}
			if tt.wantStatus != http.StatusOK {
				if tt.user == "alice" && login(testPassword) != http.StatusOK {
					t.Error("the old password stopped working after a refused change")
				}
				return
			}
			// FP4-F-11: other sessions and workspace cookies end, the new session works.
			if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", old)); rec.Code != http.StatusUnauthorized {
				t.Errorf("old session = %d, want 401", rec.Code)
			}
			if rec := authz(e, "alice-backend."+testBase, "/", oldWS); rec.Code != http.StatusFound {
				t.Errorf("old workspace cookie = %d, want 302", rec.Code)
			}
			if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", responseCookie(rec, CookieSession))); rec.Code != http.StatusOK {
				t.Errorf("new session = %d", rec.Code)
			}
			if login(testPassword) != http.StatusUnauthorized || login(testPassword2) != http.StatusOK {
				t.Error("the passwords did not swap")
			}
		})
	}
}

func TestLogoutEverywhere_FP4_F_11(t *testing.T) {
	e := newEnv(t, nil, standardObjects()...)
	e.now = testNow.Add(500 * time.Millisecond)
	first, second := e.sessionCookie("alice", testNow), e.sessionCookie("alice", testNow)
	ws := e.workspaceCookie("alice", "alice-backend."+testBase, testNow)
	bob := e.sessionCookie("bob", testNow)

	if rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/logout-everywhere", nil, "", first)); rec.Code != http.StatusForbidden {
		t.Fatalf("without CSRF token = %d, want 403", rec.Code)
	}
	rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/logout-everywhere", nil, "csrf-alice", first))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if c := responseCookie(rec, CookieSession); c == nil || c.MaxAge >= 0 {
		t.Errorf("the session cookie is not cleared: %+v", c)
	}
	for name, c := range map[string]*http.Cookie{"this session": first, "other session": second} {
		if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", c)); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, rec.Code)
		}
	}
	if rec := authz(e, "alice-backend."+testBase, "/", ws); rec.Code != http.StatusFound {
		t.Errorf("workspace cookie = %d, want 302", rec.Code)
	}
	if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", bob)); rec.Code != http.StatusOK {
		t.Errorf("bob's session = %d, want 200", rec.Code)
	}
	// A sign-in within the same second is valid: sessionsValidAfter is rounded up, issuedAt follows.
	rec = e.serve(e.appRequest(http.MethodPost, "/api/auth/login", LoginRequest{Username: "alice", Password: testPassword}, ""))
	if rec := e.serve(e.appRequest(http.MethodGet, "/api/me", nil, "", responseCookie(rec, CookieSession))); rec.Code != http.StatusOK {
		t.Errorf("new session in the same second = %d, want 200", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	e := newEnv(t, nil, standardObjects()...)
	rec := e.serve(e.appRequest(http.MethodPost, "/api/auth/logout", nil, "", e.sessionCookie("alice", testNow)))
	if c := responseCookie(rec, CookieSession); rec.Code != http.StatusNoContent || c == nil || c.MaxAge >= 0 {
		t.Fatalf("status = %d, cookie = %+v", rec.Code, c)
	}
	req := e.appRequest(http.MethodPost, "/api/auth/logout", nil, "")
	req.Header.Set("Origin", "https://evil.test")
	if rec := e.serve(req); rec.Code != http.StatusForbidden {
		t.Errorf("foreign origin = %d, want 403", rec.Code)
	}
}

func TestAuthConfig(t *testing.T) {
	e := newEnv(t, nil)
	if got := decode[ConfigResponse](t, e.serve(e.appRequest(http.MethodGet, "/api/auth/config", nil, ""))); got.OIDC {
		t.Errorf("config = %+v, want OIDC off", got)
	}
	e = newEnv(t, &OIDCConfig{Issuer: "https://idp.test", ClientID: "ide", DisplayName: "Company SSO"})
	if got := decode[ConfigResponse](t, e.serve(e.appRequest(http.MethodGet, "/api/auth/config", nil, ""))); !got.OIDC ||
		got.OIDCName != "Company SSO" {
		t.Errorf("config = %+v", got)
	}
}
