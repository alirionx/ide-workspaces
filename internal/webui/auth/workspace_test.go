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
	"cmp"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

const (
	backendHost  = "alice-backend." + testBase
	frontendHost = "alice-frontend." + testBase
	portHost     = "8000-alice-backend." + testBase
)

// authzRequest builds the check request Envoy sends for a request to host (ADR-0010).
func authzRequest(method, host, pathAndQuery string, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, "http://"+host+AuthzPath+pathAndQuery, nil)
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	return req
}

func authz(e *env, host, pathAndQuery string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.svc.AuthzHandler().ServeHTTP(rec, authzRequest(http.MethodGet, host, pathAndQuery, cookies...))
	return rec
}

// appRedirectTarget returns the rd of a redirect to the app's /auth/workspace, or "".
func appRedirectTarget(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || u.Host != "app."+testBase || u.Path != workspaceAuthURL {
		return ""
	}
	return u.Query().Get("rd")
}

func TestAuthz_FP4_F_09(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		host       string
		path       string
		header     http.Header
		cookie     func(*env) *http.Cookie
		setup      func(*env)
		wantStatus int
		wantRD     string // for 302: the rd of the redirect to the app
	}{
		{name: "owner", host: backendHost, path: "/?folder=/home/coder",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("alice", backendHost, testNow) }, wantStatus: http.StatusOK},
		{name: "admin", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("root", backendHost, testNow) }, wantStatus: http.StatusOK},
		{name: "WebSocket with a cookie", host: backendHost, path: "/stable-abc?reconnectionToken=x",
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}},
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("alice", backendHost, testNow) }, wantStatus: http.StatusOK},
		{name: "other user", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("bob", backendHost, testNow) }, wantStatus: http.StatusForbidden},
		{name: "no cookie", host: backendHost, path: "/src/main.go?x=1",
			wantStatus: http.StatusFound, wantRD: "https://" + backendHost + "/src/main.go?x=1"},
		{name: "cookie of another workspace host", host: backendHost, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", frontendHost, testNow) },
			wantStatus: http.StatusFound, wantRD: "https://" + backendHost + "/"},
		{name: "app session cookie value as workspace cookie", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie {
				return requestCookie(CookieWorkspace, e.sessionCookie("alice", testNow).Value)
			}, wantStatus: http.StatusFound},
		{name: "expired cookie", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("alice", backendHost, testNow) },
			setup:  func(e *env) { e.now = e.now.Add(WorkspaceTTL + time.Second) }, wantStatus: http.StatusFound},
		{name: "disabled user", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("carol", backendHost, testNow) }, wantStatus: http.StatusFound},
		{name: "deleted user", host: backendHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("ghost", backendHost, testNow) }, wantStatus: http.StatusFound},
		{name: "workspace deleted", host: "alice-gone." + testBase, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", "alice-gone."+testBase, testNow) },
			wantStatus: http.StatusNotFound},
		{name: "WebSocket without a cookie", host: backendHost, path: "/stable-abc",
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}}, wantStatus: http.StatusUnauthorized},
		{name: "POST without a cookie", method: http.MethodPost, host: backendHost, path: "/upload",
			wantStatus: http.StatusUnauthorized},
		{name: "app host", host: "app." + testBase, path: "/", wantStatus: http.StatusForbidden},
		{name: "foreign host", host: "alice-backend.evil.test", path: "/", wantStatus: http.StatusForbidden},
		// Port hosts (FP10-F-06).
		{name: "port host, owner", host: portHost, path: "/docs",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("alice", portHost, testNow) }, wantStatus: http.StatusOK},
		{name: "port host, admin", host: portHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("root", portHost, testNow) }, wantStatus: http.StatusOK},
		{name: "port host, other user", host: portHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("bob", portHost, testNow) }, wantStatus: http.StatusForbidden},
		{name: "port host, disabled user", host: portHost, path: "/",
			cookie: func(e *env) *http.Cookie { return e.workspaceCookie("carol", portHost, testNow) }, wantStatus: http.StatusFound},
		{name: "port host, no cookie", host: portHost, path: "/docs?x=1",
			wantStatus: http.StatusFound, wantRD: "https://" + portHost + "/docs?x=1"},
		{name: "port host, cookie of the workspace host", host: portHost, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", backendHost, testNow) },
			wantStatus: http.StatusFound, wantRD: "https://" + portHost + "/"},
		{name: "port host, cookie of another port", host: portHost, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", "5173-"+backendHost, testNow) },
			wantStatus: http.StatusFound, wantRD: "https://" + portHost + "/"},
		{name: "workspace host, cookie of a port", host: backendHost, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", portHost, testNow) },
			wantStatus: http.StatusFound, wantRD: "https://" + backendHost + "/"},
		{name: "port host, WebSocket without a cookie", host: portHost, path: "/",
			header: http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}}, wantStatus: http.StatusUnauthorized},
		{name: "port host, preflight without a cookie", method: http.MethodOptions, host: portHost, path: "/",
			wantStatus: http.StatusUnauthorized},
		{name: "port host, workspace deleted", host: "8000-alice-gone." + testBase, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", "8000-alice-gone."+testBase, testNow) },
			wantStatus: http.StatusNotFound},
		{name: "port of code-server", host: "8080-" + backendHost, path: "/",
			cookie:     func(e *env) *http.Cookie { return e.workspaceCookie("alice", "8080-"+backendHost, testNow) },
			wantStatus: http.StatusForbidden},
		{name: "port 0", host: "0-" + backendHost, path: "/", wantStatus: http.StatusForbidden},
		{name: "port with a leading zero", host: "08000-" + backendHost, path: "/", wantStatus: http.StatusForbidden},
		{name: "port above 65535", host: "65536-" + backendHost, path: "/", wantStatus: http.StatusForbidden},
		{name: "callback with an invalid token", host: backendHost, path: callbackPath + "?token=x",
			wantStatus: http.StatusForbidden},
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
			method := tt.method
			if method == "" {
				method = http.MethodGet
			}
			req := authzRequest(method, tt.host, tt.path, c)
			maps.Copy(req.Header, tt.header)
			rec := httptest.NewRecorder()
			e.svc.AuthzHandler().ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantStatus == http.StatusFound {
				rd := appRedirectTarget(t, rec)
				if rd == "" || (tt.wantRD != "" && rd != tt.wantRD) {
					t.Errorf("Location = %q, want the app with rd %q", rec.Header().Get("Location"), tt.wantRD)
				}
			}
			if responseCookie(rec, CookieWorkspace) != nil {
				t.Error("the check set a workspace cookie outside the callback")
			}
		})
	}
}

func TestAuthzRevokedCookie_FP4_F_11(t *testing.T) {
	e := newEnv(t, nil, standardObjects()...)
	c := e.workspaceCookie("alice", backendHost, testNow)
	e.now = testNow.Add(500 * time.Millisecond)
	if err := e.svc.revokeSessions(t.Context(), e.user("alice"), nil); err != nil {
		t.Fatal(err)
	}
	if rec := authz(e, backendHost, "/", c); rec.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", rec.Code)
	}
}

// TestSessionsOfRecreatedUser checks that sessions and cookies of a deleted user do not carry over
// to a new user of the same name, and that a new user's own sessions stay valid under clock skew
// (FP6-F-05).
func TestSessionsOfRecreatedUser(t *testing.T) {
	e := newEnv(t, nil, standardObjects()...)
	u := e.user("alice")
	u.CreationTimestamp = metav1.NewTime(testNow.Add(time.Hour))
	if e.svc.sessionValid(t.Context(), u, testNow.Unix()) {
		t.Error("a session issued before the user was created is valid")
	}
	iat := e.svc.issuedAt(u)
	if iat != u.CreationTimestamp.Unix() || !e.svc.sessionValid(t.Context(), u, iat) {
		t.Errorf("issuedAt = %d, want the creation time %d and a valid session", iat, u.CreationTimestamp.Unix())
	}
}

// callbackRequest builds the check request of the callback on host.
func callbackRequest(host, token, rd string) *http.Request {
	q := url.Values{"token": {token}, "rd": {rd}}
	return authzRequest(http.MethodGet, host, callbackPath+"?"+q.Encode())
}

func TestCallback_FP4_F_10(t *testing.T) {
	seal := func(e *env, user, host string) string {
		v, err := e.svc.codec.Seal(PurposeCallback, callbackToken{User: user, Host: host, IssuedAt: e.now.Unix()},
			e.now.Add(CallbackTTL))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	tests := []struct {
		name       string
		host       string
		token      func(*env) string
		rd         string
		setup      func(*env)
		wantStatus int
		wantLoc    string
	}{
		{name: "owner", host: backendHost, token: func(e *env) string { return seal(e, "alice", backendHost) },
			rd: "/?folder=/home/coder", wantStatus: http.StatusFound, wantLoc: "/?folder=/home/coder"},
		{name: "admin", host: backendHost, token: func(e *env) string { return seal(e, "root", backendHost) },
			rd: "/", wantStatus: http.StatusFound, wantLoc: "/"},
		{name: "port host", host: portHost, token: func(e *env) string { return seal(e, "alice", portHost) },
			rd: "/docs", wantStatus: http.StatusFound, wantLoc: "/docs"},
		{name: "token of the workspace host on a port host", host: portHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "/", wantStatus: http.StatusForbidden},
		{name: "token replayed on another host", host: frontendHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "/", wantStatus: http.StatusForbidden},
		{name: "token of another user", host: backendHost,
			token: func(e *env) string { return seal(e, "bob", backendHost) }, rd: "/", wantStatus: http.StatusForbidden},
		{name: "user disabled after the token", host: backendHost,
			token: func(e *env) string { return seal(e, "carol", backendHost) }, rd: "/", wantStatus: http.StatusForbidden},
		{name: "sessions revoked after the token", host: backendHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "/",
			setup: func(e *env) {
				e.now = e.now.Add(500 * time.Millisecond)
				if err := e.svc.revokeSessions(t.Context(), e.user("alice"), nil); err != nil {
					t.Fatal(err)
				}
			}, wantStatus: http.StatusForbidden},
		{name: "workspace cookie value as token", host: backendHost,
			token: func(e *env) string { return e.workspaceCookie("alice", backendHost, testNow).Value },
			rd:    "/", wantStatus: http.StatusForbidden},
		{name: "garbage token", host: backendHost, token: func(*env) string { return "garbage" }, rd: "/",
			wantStatus: http.StatusForbidden},
		{name: "expired token starts over", host: backendHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "/src",
			setup: func(e *env) { e.now = e.now.Add(CallbackTTL + time.Second) }, wantStatus: http.StatusFound},
		{name: "rd to another host", host: backendHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "//evil.test/", wantStatus: http.StatusBadRequest},
		{name: "rd with a scheme", host: backendHost,
			token: func(e *env) string { return seal(e, "alice", backendHost) }, rd: "https://evil.test/", wantStatus: http.StatusBadRequest},
		{name: "workspace deleted", host: "alice-gone." + testBase,
			token: func(e *env) string { return seal(e, "alice", "alice-gone."+testBase) }, rd: "/", wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil, standardObjects()...)
			token := tt.token(e)
			if tt.setup != nil {
				tt.setup(e)
			}
			rec := httptest.NewRecorder()
			e.svc.AuthzHandler().ServeHTTP(rec, callbackRequest(tt.host, token, tt.rd))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			cookie := responseCookie(rec, CookieWorkspace)
			if tt.wantLoc == "" {
				if cookie != nil {
					t.Error("a refused callback set a workspace cookie")
				}
				if tt.wantStatus == http.StatusFound && appRedirectTarget(t, rec) == "" {
					t.Errorf("Location = %q, want the app", rec.Header().Get("Location"))
				}
				return
			}
			if loc := rec.Header().Get("Location"); loc != tt.wantLoc {
				t.Errorf("Location = %q, want %q", loc, tt.wantLoc)
			}
			if cookie == nil || cookie.Domain != "" || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" {
				t.Fatalf("workspace cookie = %+v, want host-only, Secure, HttpOnly", cookie)
			}
			if rec := authz(e, tt.host, "/", cookie); rec.Code != http.StatusOK {
				t.Errorf("check with the new cookie = %d", rec.Code)
			}
			if rec := authz(e, frontendHost, "/", cookie); rec.Code != http.StatusFound {
				t.Errorf("the new cookie on another host = %d, want 302", rec.Code)
			}
		})
	}
}

func TestWorkspaceAuth_FP4_F_10(t *testing.T) {
	tests := []struct {
		name       string
		rd         string
		cookie     func(*env) *http.Cookie
		wantStatus int
		wantLogin  bool
	}{
		{name: "owner", rd: "https://" + backendHost + "/src?x=1",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusFound},
		{name: "admin", rd: "https://" + backendHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("root", testNow) }, wantStatus: http.StatusFound},
		{name: "port host", rd: "https://" + portHost + "/docs?x=1",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusFound},
		{name: "port host, not signed in", rd: "https://" + portHost + "/docs", wantStatus: http.StatusFound, wantLogin: true},
		{name: "port host, other user", rd: "https://" + portHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("bob", testNow) }, wantStatus: http.StatusForbidden},
		{name: "port of code-server", rd: "https://8080-" + backendHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusBadRequest},
		{name: "port above 65535", rd: "https://65536-" + backendHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusBadRequest},
		{name: "not signed in", rd: "https://" + backendHost + "/", wantStatus: http.StatusFound, wantLogin: true},
		{name: "password change due", rd: "https://" + backendHost + "/",
			cookie: func(e *env) *http.Cookie {
				u := e.user("root")
				u.Status.MustChangePassword = true
				if err := e.c.Status().Update(t.Context(), u); err != nil {
					t.Fatal(err)
				}
				return e.sessionCookie("root", testNow)
			}, wantStatus: http.StatusFound, wantLogin: true},
		{name: "other user", rd: "https://" + backendHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("bob", testNow) }, wantStatus: http.StatusForbidden},
		{name: "other user's missing workspace is not revealed", rd: "https://alice-gone." + testBase + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("bob", testNow) }, wantStatus: http.StatusForbidden},
		{name: "workspace missing", rd: "https://alice-gone." + testBase + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusNotFound},
		{name: "rd outside the base domain", rd: "https://alice-backend.evil.test/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusBadRequest},
		{name: "rd to the app", rd: "https://app." + testBase + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusBadRequest},
		{name: "rd over http", rd: "http://" + backendHost + "/",
			cookie: func(e *env) *http.Cookie { return e.sessionCookie("alice", testNow) }, wantStatus: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil, standardObjects()...)
			var c *http.Cookie
			if tt.cookie != nil {
				c = tt.cookie(e)
			}
			rec := e.serve(e.appRequest(http.MethodGet, workspaceAuthURL+"?"+url.Values{"rd": {tt.rd}}.Encode(), nil, "", c))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantStatus != http.StatusFound {
				return
			}
			loc, err := url.Parse(rec.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantLogin {
				if loc.Path != "/login" || !strings.Contains(loc.Query().Get("next"), url.QueryEscape(tt.rd)) {
					t.Errorf("Location = %q, want /login with next", loc)
				}
				return
			}
			target, _ := ParseWorkspaceTarget(tt.rd, testBase)
			if loc.Scheme != "https" || loc.Host != target.Host || loc.Path != callbackPath || loc.Query().Get("rd") != target.Path {
				t.Fatalf("Location = %q, want the callback of %s", loc, target.Host)
			}
			// The whole flow: the callback on the workspace host turns the token into a cookie.
			cb := httptest.NewRecorder()
			e.svc.AuthzHandler().ServeHTTP(cb, authzRequest(http.MethodGet, loc.Host, loc.RequestURI()))
			if cb.Code != http.StatusFound || cb.Header().Get("Location") != target.Path {
				t.Fatalf("callback = %d, Location %q", cb.Code, cb.Header().Get("Location"))
			}
			if rec := authz(e, target.Host, target.Path, responseCookie(cb, CookieWorkspace)); rec.Code != http.StatusOK {
				t.Errorf("check after the flow = %d", rec.Code)
			}
		})
	}
}

func TestAuditOncePerCookie_FP4_F_18(t *testing.T) {
	e := newEnv(t, nil, standardObjects()...)
	var logs bytes.Buffer
	e.svc.log = slog.New(slog.NewJSONHandler(&logs, nil))
	audits := func() int { return strings.Count(logs.String(), `"audit":true`) }

	callback := func(user string) (*http.Cookie, string) {
		token, err := e.svc.codec.Seal(PurposeCallback, callbackToken{User: user, Host: backendHost}, e.now.Add(CallbackTTL))
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		e.svc.AuthzHandler().ServeHTTP(rec, callbackRequest(backendHost, token, "/"))
		return responseCookie(rec, CookieWorkspace), token
	}

	cookie, token := callback("root")
	if audits() != 1 || !strings.Contains(logs.String(), `"user":"root"`) || !strings.Contains(logs.String(), `"owner":"alice"`) {
		t.Fatalf("after the admin's callback: %s", logs.String())
	}
	for range 3 {
		if rec := authz(e, backendHost, "/", cookie); rec.Code != http.StatusOK {
			t.Fatalf("check = %d", rec.Code)
		}
	}
	if audits() != 1 {
		t.Errorf("checks with the same cookie logged again: %d events", audits())
	}
	callback("alice")
	if audits() != 1 {
		t.Errorf("the owner's access was audited: %d events", audits())
	}
	callback("root")
	if audits() != 2 {
		t.Errorf("a new cookie of the admin: %d events, want 2", audits())
	}
	// FP4-F-19: neither tokens nor cookies reach the log.
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), cookie.Value) {
		t.Error("the log contains a token or cookie")
	}
}

// TestStartPage_FP7_F_10: a browser tab that opens a workspace which is not running goes to the
// start page, after the access check; every other request is answered as before.
func TestStartPage_FP7_F_10(t *testing.T) {
	const (
		stopped     = "alice-stopped." + testBase
		starting    = "alice-starting." + testBase
		stoppedPort = "5173-alice-stopped." + testBase
	)
	document := http.Header{"Sec-Fetch-Dest": {"document"}}
	start := func(name, rd string) string {
		return "https://app." + testBase + "/start/alice/" + name + "?" + url.Values{"rd": {rd}}.Encode()
	}
	tests := []struct {
		name, method, user, host, path string
		header                         http.Header
		wantStatus                     int
		wantStart                      string
	}{
		{name: "owner", user: "alice", host: stopped, path: "/?folder=/home/coder", header: document,
			wantStatus: http.StatusFound, wantStart: start("stopped", "https://"+stopped+"/?folder=/home/coder")},
		{name: "admin", user: "root", host: stopped, path: "/", header: document,
			wantStatus: http.StatusFound, wantStart: start("stopped", "https://"+stopped+"/")},
		{name: "port host", user: "alice", host: stoppedPort, path: "/docs", header: document,
			wantStatus: http.StatusFound, wantStart: start("stopped", "https://"+stoppedPort+"/docs")},
		{name: "still starting", user: "alice", host: starting, path: "/", header: document,
			wantStatus: http.StatusFound, wantStart: start("starting", "https://"+starting+"/")},
		{name: "running", user: "alice", host: backendHost, path: "/", header: document, wantStatus: http.StatusOK},
		{name: "other user", user: "bob", host: stopped, path: "/", header: document, wantStatus: http.StatusForbidden},
		{name: "a script of the page", user: "alice", host: stopped, path: "/x.js",
			header: http.Header{"Sec-Fetch-Dest": {"script"}}, wantStatus: http.StatusOK},
		{name: "a frame", user: "alice", host: stopped, path: "/",
			header: http.Header{"Sec-Fetch-Dest": {"iframe"}}, wantStatus: http.StatusOK},
		{name: "without the header", user: "alice", host: stopped, path: "/", wantStatus: http.StatusOK},
		{name: "a form", method: http.MethodPost, user: "alice", host: stopped, path: "/", header: document,
			wantStatus: http.StatusOK},
		{name: "a WebSocket", user: "alice", host: stopped, path: "/", wantStatus: http.StatusOK,
			header: http.Header{"Sec-Fetch-Dest": {"document"}, "Upgrade": {"websocket"}}},
	}
	objs := append(standardObjects(),
		notRunning(workspace("stopped"), false, idev1alpha1.PhaseStopped),
		notRunning(workspace("starting"), true, idev1alpha1.PhaseStarting))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, nil, objs...)
			method := cmp.Or(tt.method, http.MethodGet)
			req := authzRequest(method, tt.host, tt.path, e.workspaceCookie(tt.user, tt.host, testNow))
			maps.Copy(req.Header, tt.header)
			rec := httptest.NewRecorder()
			e.svc.AuthzHandler().ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus || rec.Header().Get("Location") != tt.wantStart {
				t.Errorf("authz = %d %q, want %d %q", rec.Code, rec.Header().Get("Location"), tt.wantStatus, tt.wantStart)
			}
			if method != http.MethodGet {
				return
			}

			// Without a workspace cookie the browser comes through the app.
			target := "https://" + tt.host + tt.path
			appReq := e.appRequest(http.MethodGet, workspaceAuthURL+"?"+url.Values{"rd": {target}}.Encode(), nil, "",
				e.sessionCookie(tt.user, testNow))
			maps.Copy(appReq.Header, tt.header)
			rec = httptest.NewRecorder()
			e.mux.ServeHTTP(rec, appReq)
			loc := rec.Header().Get("Location")
			switch {
			case tt.wantStart != "":
				if "https://app."+testBase+loc != tt.wantStart {
					t.Errorf("workspace auth = %d %q, want %q", rec.Code, loc, tt.wantStart)
				}
			case tt.wantStatus == http.StatusForbidden:
				if rec.Code != http.StatusForbidden {
					t.Errorf("workspace auth = %d, want 403", rec.Code)
				}
			default:
				if !strings.HasPrefix(loc, "https://"+tt.host+callbackPath) {
					t.Errorf("workspace auth = %d %q, want the callback", rec.Code, loc)
				}
			}
		})
	}
}
