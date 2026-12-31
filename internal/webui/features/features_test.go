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

package features

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// source is a fake catalog source; status, body and delay can be changed while it runs.
type source struct {
	*httptest.Server
	calls  atomic.Int32
	mu     sync.Mutex
	status int
	body   string
	target string
	hold   chan struct{}
	urls   []string
}

func newSource(t *testing.T) *source {
	t.Helper()
	index, err := os.ReadFile("testdata/index.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &source{status: http.StatusOK, body: string(index)}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.calls.Add(1)
		s.mu.Lock()
		status, body, target, hold := s.status, s.body, s.target, s.hold
		s.urls = append(s.urls, r.URL.String())
		s.mu.Unlock()
		if hold != nil {
			<-hold
		}
		if target != "" {
			w.Header().Set("Location", target)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *source) answer(status int, body, target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body, s.target = status, body, target
}

func (s *source) catalog() *Catalog {
	return &Catalog{URL: s.URL + "/index.json", HTTP: s.Client()}
}

func ids(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, strings.TrimPrefix(h.ID, "ghcr.io/"))
	}
	return out
}

func TestSearch_FP18_F_01_F_02(t *testing.T) {
	c := newSource(t).catalog()
	for _, tt := range []struct {
		query string
		want  []string
	}{
		// Official first, the exact name before others, ID and name before the description,
		// deprecated last.
		{"node", []string{"devcontainers/features/node", "devcontainers/features/nodes-only", "devcontainers/features/typescript-node",
			"jane/features/node", "jane/features/eslint", "jane/features/old-node"}},
		{" NODE  yarn ", []string{"devcontainers/features/node"}},
		{"docker in docker", []string{"devcontainers/features/docker-in-docker"}},
		{"moby", []string{"devcontainers/features/docker-in-docker"}},
		{"no-such-feature", []string{}},
		{"  ", []string{}},
	} {
		res, err := c.Search(t.Context(), tt.query)
		if err != nil || res.Total != len(tt.want) || !reflect.DeepEqual(ids(res.Hits), tt.want) {
			t.Errorf("%q: %v, total %d, %v", tt.query, ids(res.Hits), res.Total, err)
		}
	}
}

func TestSearchLimit_FP18_F_02(t *testing.T) {
	s := newSource(t)
	list := make([]string, 0, 45)
	for i := range 45 {
		list = append(list, fmt.Sprintf(`{"id": "ghcr.io/a/b/tool-%d", "version": "1.0.0", "name": "Tool"}`, i))
	}
	s.answer(http.StatusOK, `{"collections": [{"features": [`+strings.Join(list, ",")+`]}]}`, "")
	res, err := s.catalog().Search(t.Context(), "tool")
	if err != nil || res.Total != 45 || len(res.Hits) != MaxHits {
		t.Errorf("total %d, %d hits, %v", res.Total, len(res.Hits), err)
	}
}

func TestGet_FP18_F_05_F_06_F_11(t *testing.T) {
	s := newSource(t)
	c := s.catalog()
	f, ok, err := c.Get(t.Context(), "ghcr.io/devcontainers/features/node:1")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := Hit{ID: "ghcr.io/devcontainers/features/node", Reference: "ghcr.io/devcontainers/features/node:2", Major: "2",
		Name: "Node.js (via nvm), yarn and pnpm.", Description: "Installs Node.js, nvm, yarn, pnpm, and needed dependencies.",
		Publisher: "Dev Container Spec Maintainers", Official: true,
		DocumentationURL: "https://github.com/devcontainers/features/tree/main/src/node"}
	if !reflect.DeepEqual(f.Hit, want) {
		t.Errorf("hit = %+v", f.Hit)
	}
	options := []Option{
		{Name: "version", Type: "string", Description: "Select a version", Default: "lts", Values: []string{"lts", "22"}},
		{Name: "nodeGypDependencies", Type: "boolean", Default: true},
		{Name: "installYarn", Type: "boolean", Default: false},
		{Name: "arch", Type: "string", Default: "", Values: []string{"x64", "arm64"}, Fixed: true},
	}
	if !reflect.DeepEqual(f.Options, options) {
		t.Errorf("options = %+v", f.Options)
	}

	for _, tt := range []struct {
		id       string
		ok       bool
		noEffect []string
		link     string
		options  int
	}{
		{"ghcr.io/devcontainers/features/docker-in-docker", true, []string{"privileged mode", "mounts", "its entrypoint", "postCreateCommand"}, "", 0},
		{"ghcr.io/jane/features/node@sha256:abc", true, nil, "", 0},
		{"ghcr.io/jane/features/old-node:0.3", true, nil, "http://example.org/old", 0},
		// The major version comes from the version, and broken options are skipped.
		{"ghcr.io/Jane/features/Mixed:2", true, nil, "", 1},
		{"ghcr.io/jane/features/bad id", false, nil, "", 0},
		{"localhost:5000/jane/node", false, nil, "", 0},
		{"", false, nil, "", 0},
	} {
		f, ok, err := c.Get(t.Context(), tt.id)
		if err != nil || ok != tt.ok || !reflect.DeepEqual(f.NoEffect, tt.noEffect) || f.DocumentationURL != tt.link || len(f.Options) != tt.options {
			t.Errorf("%s: %v %+v %v", tt.id, ok, f, err)
		}
	}
	if n := s.calls.Load(); n != 1 {
		t.Errorf("the source was asked %d times", n)
	}
	if len(s.urls) != 1 || s.urls[0] != "/index.json" {
		t.Errorf("requests = %v", s.urls)
	}
}

func TestLoadErrors_FP18_F_10_F_12(t *testing.T) {
	for _, tt := range []struct {
		name, body, target string
		status             int
		reason             string
	}{
		{"unavailable", "", "", 503, "answered with HTTP 503"},
		{"not JSON", "<html>", "", 200, "something else than a catalog"},
		{"no Features", `{"collections": []}`, "", 200, "something else than a catalog"},
		{"too large", `{"collections": "` + strings.Repeat("x", maxCatalog) + `"}`, "", 200, "more than 16 MiB"},
		{"redirect to http", "", "http://example.org/index.json", 302, "does not answer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSource(t)
			s.answer(tt.status, tt.body, tt.target)
			c := s.catalog()
			_, err := c.Search(t.Context(), "node")
			e, ok := errors.AsType[*LoadError](err)
			if !ok || !strings.Contains(e.Error(), tt.reason) {
				t.Fatalf("error = %v", err)
			}
			// The next attempt follows after a minute at the earliest.
			if _, _, err := c.Get(t.Context(), "x"); err == nil || s.calls.Load() != 1 {
				t.Errorf("second request: %v, %d calls", err, s.calls.Load())
			}
		})
	}

	s := newSource(t)
	c := s.catalog()
	s.Close()
	if _, err := c.Search(t.Context(), "node"); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Errorf("unreachable: %v", err)
	}
	if _, err := (&Catalog{}).Search(t.Context(), "node"); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
}

func TestRefresh_FP18_F_10(t *testing.T) {
	s := newSource(t)
	c := s.catalog()
	var mu sync.Mutex
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	c.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	forward := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }
	total := func() int {
		t.Helper()
		res, err := c.Search(t.Context(), "node")
		if err != nil {
			t.Fatal(err)
		}
		return res.Total
	}
	// settled waits for a refresh in the background.
	settled := func() {
		c.mu.Lock()
		loading := c.loading
		c.mu.Unlock()
		if loading != nil {
			<-loading
		}
	}

	// Requests at the same time share one load, and one that gives up does not end it.
	s.hold = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	first := make(chan error)
	go func() { _, err := c.Search(ctx, "node"); first <- err }()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := c.Search(t.Context(), "node"); err != nil {
				t.Error(err)
			}
		})
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled request: %v", err)
	}
	close(s.hold)
	wg.Wait()
	if n := s.calls.Load(); n != 1 {
		t.Fatalf("the source was asked %d times", n)
	}

	want := total()
	forward(refresh - time.Second)
	total()
	settled()
	if n := s.calls.Load(); n != 1 {
		t.Errorf("asked again before %s: %d calls", refresh, n)
	}

	// A failed refresh keeps the old copy; the next attempt follows after a minute.
	s.answer(http.StatusServiceUnavailable, "", "")
	forward(2 * time.Second)
	for range 3 {
		if got := total(); got != want {
			t.Errorf("total = %d, want %d", got, want)
		}
		settled()
	}
	if n := s.calls.Load(); n != 2 {
		t.Errorf("%d calls after a failed refresh, want 2", n)
	}
	s.answer(http.StatusOK, `{"collections": [{"features": [{"id": "ghcr.io/a/b/node", "version": "1.0.0"}]}]}`, "")
	forward(retry)
	total()
	settled()
	if got := total(); got != 1 {
		t.Errorf("total = %d after the refresh, want 1", got)
	}
}

func TestParseURL_FP18_F_09(t *testing.T) {
	for _, tt := range []struct {
		in string
		ok bool
	}{
		{"", true}, {DefaultURL, true}, {"https://mirror.example.org:8443/features.json", true},
		{"http://containers.dev/index.json", false}, {"https://", false}, {"file:///etc/passwd", false},
		{"https://user:secret@example.org/index.json", false}, {"https://example.org/index.json?token=x", false},
	} {
		if got, err := ParseURL(tt.in); (err == nil) != tt.ok || (tt.ok && got != tt.in) {
			t.Errorf("%q: %q %v", tt.in, got, err)
		}
	}
}
