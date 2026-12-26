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

package api

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	toolscache "k8s.io/client-go/tools/cache"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

type sseEvent struct {
	name string
	data string
}

// stream is an open event stream of a test server.
type stream struct {
	t      *testing.T
	body   io.ReadCloser
	events chan sseEvent
}

func openStream(t *testing.T, e *env, srv *httptest.Server, actor string) *stream {
	t.Helper()
	return openStreamAt(t, e, srv, actor, "/api/events")
}

func openStreamAt(t *testing.T, e *env, srv *httptest.Server, actor, path string) *stream {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.signIn(req, actor)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	s := &stream{t: t, body: resp.Body, events: make(chan sseEvent, 256)}
	go func() {
		defer close(s.events)
		sc := bufio.NewScanner(resp.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if ev.name != "" {
					s.events <- ev
				}
				ev = sseEvent{}
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				ev.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	t.Cleanup(func() { _ = resp.Body.Close() })
	return s
}

// next returns the next event; ok is false when the stream ended.
func (s *stream) next() (sseEvent, bool) {
	s.t.Helper()
	select {
	case ev, ok := <-s.events:
		return ev, ok
	case <-time.After(5 * time.Second):
		s.t.Fatal("no event within 5 seconds")
		return sseEvent{}, false
	}
}

func (s *stream) expect(name string) sseEvent {
	s.t.Helper()
	ev, ok := s.next()
	if !ok || ev.name != name {
		s.t.Fatalf("event = %+v (open %v), want %s", ev, ok, name)
	}
	return ev
}

func TestEventStream_FP5_F_10(t *testing.T) {
	e, hub := newWorkspaceEnv(t)
	srv := httptest.NewServer(e.mux)
	// Cleanups run last in first out: the streams close before the server waits for them.
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Close)

	alice := openStream(t, e, srv, "alice")
	var list []WorkspaceResponse
	if err := json.Unmarshal([]byte(alice.expect("snapshot").data), &list); err != nil || len(list) != 4 {
		t.Fatalf("snapshot = %v, %v", list, err)
	}

	// A change of bob's namespace does not reach alice; a change of hers does, with the state from
	// the cache.
	hub.Notify(naming.Namespace("bob"), "web")
	ws := desired(e.workspace("alice", "backend"))
	ws.Spec.Running = false
	if _, err := e.store.ApplyWorkspace(t.Context(), ws, false); err != nil {
		t.Fatal(err)
	}
	hub.EventHandler().OnUpdate(nil, e.workspace("alice", "backend"))
	var changed WorkspaceResponse
	if err := json.Unmarshal([]byte(alice.expect("upsert").data), &changed); err != nil ||
		changed.Name != "backend" || changed.Running {
		t.Fatalf("upsert = %+v, %v", changed, err)
	}

	gone := e.workspace("alice", "api")
	if err := e.store.DeleteWorkspace(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	hub.EventHandler().OnDelete(toolscache.DeletedFinalStateUnknown{Key: "ws-alice/api", Obj: gone})
	if ev := alice.expect("delete"); ev.data != `{"name":"api","owner":"alice"}` {
		t.Fatalf("delete = %s", ev.data)
	}

	// A stream that is told to resync gets a new snapshot; TestHubLag covers when that happens.
	hub.mu.Lock()
	for sub := range hub.subs {
		sub.resync <- struct{}{}
	}
	hub.mu.Unlock()
	if err := json.Unmarshal([]byte(alice.expect("snapshot").data), &list); err != nil || len(list) != 3 {
		t.Fatalf("snapshot after a resync = %v, %v", list, err)
	}
}

// A subscription that lags behind is told to resync, once, and never blocks the hub. Nothing reads
// from it here, so the result does not depend on how fast a stream keeps up.
func TestHubLag_FP5_F_10(t *testing.T) {
	hub := NewHub()
	sub, cancel := hub.subscribe(naming.Namespace("alice"))
	defer cancel()

	for range subscriptionBuffer {
		hub.Notify(naming.Namespace("alice"), "backend")
	}
	if len(sub.changes) != subscriptionBuffer || len(sub.resync) != 0 {
		t.Fatalf("full buffer: %d changes, %d resyncs", len(sub.changes), len(sub.resync))
	}
	for range 10 {
		hub.Notify(naming.Namespace("alice"), "backend")
	}
	if len(sub.changes) != subscriptionBuffer || len(sub.resync) != 1 {
		t.Fatalf("lagging behind: %d changes, %d resyncs", len(sub.changes), len(sub.resync))
	}
}

func TestEventStreamEnds_FP5_F_10(t *testing.T) {
	old := HeartbeatInterval
	HeartbeatInterval = 20 * time.Millisecond
	t.Cleanup(func() { HeartbeatInterval = old })

	e, hub := newWorkspaceEnv(t)
	srv := httptest.NewServer(e.mux)
	// Cleanups run last in first out: the streams close before the server waits for them.
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Close)

	// "Sign out everywhere" ends the stream at the next heartbeat.
	alice := openStream(t, e, srv, "alice")
	alice.expect("snapshot")
	user := e.user("alice")
	if err := e.store.PatchUserStatus(t.Context(), user, func(st *idev1alpha1.WorkspaceUserStatus) {
		st.SessionsValidAfter = &metav1.Time{Time: time.Now().Add(time.Second)}
	}); err != nil {
		t.Fatal(err)
	}
	alice.expect("signout")
	if ev, ok := alice.next(); ok {
		t.Fatalf("the stream goes on: %+v", ev)
	}

	// Closing the hub on shutdown ends every stream.
	eve := openStream(t, e, srv, "eve")
	eve.expect("snapshot")
	hub.Close()
	if ev, ok := eve.next(); ok {
		t.Fatalf("the stream goes on: %+v", ev)
	}
	// A stream opened after the shutdown began ends at once.
	bob := openStream(t, e, srv, "bob")
	if ev, ok := bob.next(); ok && ev.name != "snapshot" {
		t.Fatalf("event = %+v", ev)
	}
}
