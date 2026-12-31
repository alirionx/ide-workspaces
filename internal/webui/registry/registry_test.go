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

package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
)

const (
	pullUser  = "robot"
	pullToken = "pull-very-secret-456"
	manifest  = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`
)

var manifestDigest = func() string {
	h := sha256.Sum256([]byte(manifest))
	return "sha256:" + hex.EncodeToString(h[:])
}()

// fakeRegistry serves one image, acme/python:1.0.0, behind the chosen authentication.
type fakeRegistry struct {
	// auth is "none", "bearer-public", "bearer-private" or "basic".
	auth string
	// realm overrides the token realm.
	realm string
	// noDigestHeader leaves out Docker-Content-Digest.
	noDigestHeader bool
	// status answers every manifest request with this status, if set.
	status int
	scopes []string
	srv    *httptest.Server
}

func newFakeRegistry(t *testing.T, auth string) *fakeRegistry {
	f := &fakeRegistry{auth: auth}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) host() string { return strings.TrimPrefix(f.srv.URL, "https://") }

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/token" {
		f.scopes = append(f.scopes, r.URL.Query().Get("service")+" "+r.URL.Query().Get("scope"))
		user, pass, ok := r.BasicAuth()
		if f.auth == "bearer-private" && (!ok || user != pullUser || pass != pullToken) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "registry-jwt"})
		return
	}
	if r.URL.Path != "/v2/acme/python/manifests/1.0.0" && f.status == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	authorized := false
	switch f.auth {
	case "none":
		authorized = true
	case "bearer-public", "bearer-private":
		authorized = r.Header.Get("Authorization") == "Bearer registry-jwt"
		realm := f.realm
		if realm == "" {
			realm = f.srv.URL + "/token"
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="fake-registry",scope="repository:acme/python:pull"`)
	case "basic":
		user, pass, ok := r.BasicAuth()
		authorized = ok && user == pullUser && pass == pullToken
		w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
	}
	if !authorized {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	if !f.noDigestHeader {
		w.Header().Set("Docker-Content-Digest", manifestDigest)
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(manifest))
	}
}

func TestParseRef_FP11_F_06(t *testing.T) {
	tests := []struct {
		image string
		want  Ref
		ok    bool
	}{
		{"ghcr.io/alirionx/python:1.2.0", Ref{"ghcr.io", "alirionx/python", "1.2.0"}, true},
		{"git.example.test:3443/team/sub/go:sha-abc", Ref{"git.example.test:3443", "team/sub/go", "sha-abc"}, true},
		{"localhost:5000/x:1", Ref{"localhost:5000", "x", "1"}, true},
		{"python:1.2.0", Ref{}, false},
		{"library/python:1", Ref{}, false},
		{"ghcr.io/a/python", Ref{}, false},
		{"ghcr.io/a/python:", Ref{}, false},
		{"ghcr.io/a/python@sha256:" + strings.Repeat("a", 64), Ref{}, false},
		{"ghcr.io:443/a", Ref{}, false},
	}
	for _, tt := range tests {
		got, err := ParseRef(tt.image)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseRef(%q) = %+v, %v", tt.image, got, err)
		}
		if tt.ok && got.String() != tt.image {
			t.Errorf("String() = %q, want %q", got.String(), tt.image)
		}
	}
}

func TestDigest_FP11_F_06(t *testing.T) {
	creds := &Credentials{Username: pullUser, Password: pullToken}
	tests := []struct {
		name     string
		auth     string
		setup    func(f *fakeRegistry)
		creds    *Credentials
		image    string
		wantKind gitprovider.Kind
		wantMsg  string
	}{
		{name: "anonymous registry", auth: "none"},
		{name: "public image behind a token service", auth: "bearer-public"},
		{name: "private image with credentials", auth: "bearer-private", creds: creds},
		{name: "private image without credentials", auth: "bearer-private", wantKind: gitprovider.KindUnauthorized, wantMsg: "is private; add pull credentials"},
		{name: "private image with wrong credentials", auth: "bearer-private", creds: &Credentials{Username: pullUser, Password: "wrong"}, wantKind: gitprovider.KindUnauthorized, wantMsg: "refused the pull credentials"},
		{name: "basic authentication", auth: "basic", creds: creds},
		{name: "basic authentication without credentials", auth: "basic", wantKind: gitprovider.KindUnauthorized, wantMsg: "add pull credentials"},
		{name: "digest computed from the manifest", auth: "bearer-public", setup: func(f *fakeRegistry) { f.noDigestHeader = true }},
		{name: "version not built yet", auth: "bearer-public", image: "acme/python:9.9.9", wantKind: gitprovider.KindNotFound, wantMsg: "wait until its build has finished"},
		{name: "rate limit", auth: "none", setup: func(f *fakeRegistry) { f.status = http.StatusTooManyRequests }, wantKind: gitprovider.KindRateLimited, wantMsg: "limits the number"},
		{name: "server error", auth: "none", setup: func(f *fakeRegistry) { f.status = http.StatusBadGateway }, wantKind: gitprovider.KindOther, wantMsg: "HTTP 502"},
		{name: "token service over plain HTTP", auth: "bearer-public", setup: func(f *fakeRegistry) { f.realm = "http://evil.test/token" }, wantKind: gitprovider.KindOther, wantMsg: "names no HTTPS token service"},
		{name: "token service on another host", auth: "bearer-public", setup: func(f *fakeRegistry) { f.realm = "https://evil.test/token" }, creds: creds, wantKind: gitprovider.KindOther, wantMsg: "on another host, evil.test"},
		{name: "image without a tag", auth: "none", image: "acme/python", wantKind: gitprovider.KindInvalid, wantMsg: "<registry>/<repository>:<tag>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRegistry(t, tt.auth)
			if tt.setup != nil {
				tt.setup(f)
			}
			image := tt.image
			if image == "" {
				image = "acme/python:1.0.0"
			}
			c := &Client{HTTP: f.srv.Client()}
			got, err := c.Digest(context.Background(), f.host()+"/"+image, tt.creds)
			if tt.wantKind != "" {
				var e *gitprovider.Error
				if !errors.As(err, &e) || e.Kind != tt.wantKind || !strings.Contains(e.Message, tt.wantMsg) {
					t.Fatalf("err = %#v, want %s containing %q", err, tt.wantKind, tt.wantMsg)
				}
				if strings.Contains(e.Message+e.Detail, pullToken) {
					t.Errorf("credentials in the error: %q / %q", e.Message, e.Detail)
				}
				return
			}
			if err != nil || got != manifestDigest {
				t.Fatalf("digest = %q, %v, want %s", got, err, manifestDigest)
			}
			if strings.HasPrefix(tt.auth, "bearer") && (len(f.scopes) != 1 || f.scopes[0] != "fake-registry repository:acme/python:pull") {
				t.Errorf("token requests = %v", f.scopes)
			}
		})
	}

	t.Run("unreachable registry", func(t *testing.T) {
		f := newFakeRegistry(t, "none")
		host, client := f.host(), f.srv.Client()
		f.srv.Close()
		_, err := (&Client{HTTP: client}).Digest(context.Background(), host+"/acme/python:1.0.0", creds)
		if !errors.Is(err, gitprovider.ErrUnreachable) || strings.Contains(err.Error(), pullToken) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestParseChallenge_FP11_F_06(t *testing.T) {
	scheme, params := parseChallenge(`Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:a/b:pull,push"`)
	if scheme != "bearer" || params["realm"] != "https://ghcr.io/token" || params["service"] != "ghcr.io" || params["scope"] != "repository:a/b:pull,push" {
		t.Errorf("bearer = %s %v", scheme, params)
	}
	scheme, params = parseChallenge(`Basic realm=registry, charset="UTF-8"`)
	if scheme != "basic" || params["realm"] != "registry" || params["charset"] != "UTF-8" {
		t.Errorf("basic = %s %v", scheme, params)
	}
	if scheme, params = parseChallenge(`Bearer realm="unterminated`); scheme != "bearer" || len(params) != 0 {
		t.Errorf("broken = %s %v", scheme, params)
	}
}
