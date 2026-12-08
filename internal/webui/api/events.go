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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// HeartbeatInterval is the time between two heartbeats of an event stream. It stays well below
// Envoy's stream idle timeout of 5 minutes on the app listener (FP5-F-10, ADR-0009); each
// heartbeat also checks that the session is still valid.
var HeartbeatInterval = 25 * time.Second

// subscriptionBuffer is the number of changed workspaces a stream may lag behind before it falls
// back to a full snapshot.
const subscriptionBuffer = 64

// Hub fans the workspace informer's events out to the event streams of the signed-in users. An
// event only names the changed workspace; the stream reads its current state from the cache, so a
// late event never shows an old state.
type Hub struct {
	mu     sync.Mutex
	subs   map[*subscription]struct{}
	closed bool
}

// subscription receives the changed workspaces of one namespace, or of all user namespaces when
// namespace is empty (an admin's stream, FP8-F-02).
type subscription struct {
	namespace string
	changes   chan workspaceRef
	resync    chan struct{}
	done      chan struct{}
}

// workspaceRef names a changed workspace.
type workspaceRef struct{ namespace, name string }

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{subs: map[*subscription]struct{}{}}
}

// EventHandler returns the handler to register on the workspace informer.
func (h *Hub) EventHandler() toolscache.ResourceEventHandler {
	return toolscache.ResourceEventHandlerFuncs{
		AddFunc:    h.notifyObject,
		UpdateFunc: func(_, obj any) { h.notifyObject(obj) },
		DeleteFunc: h.notifyObject,
	}
}

func (h *Hub) notifyObject(obj any) {
	if tombstone, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	if o, ok := obj.(client.Object); ok {
		h.Notify(o.GetNamespace(), o.GetName())
	}
}

// Notify tells the streams of a namespace, and those of all namespaces, that a workspace changed.
// It never blocks: a stream that lags behind gets a full snapshot instead.
func (h *Hub) Notify(namespace, name string) {
	if _, ok := naming.UsernameFromNamespace(namespace); !ok {
		return // the operator never runs a workspace outside a user namespace
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.namespace != "" && s.namespace != namespace {
			continue
		}
		select {
		case s.changes <- workspaceRef{namespace: namespace, name: name}:
		default:
			select {
			case s.resync <- struct{}{}:
			default:
			}
		}
	}
}

// subscribe returns a subscription to the changes of a namespace ("" for all) and a function that
// ends it.
func (h *Hub) subscribe(namespace string) (*subscription, func()) {
	s := &subscription{
		namespace: namespace, changes: make(chan workspaceRef, subscriptionBuffer),
		resync: make(chan struct{}, 1), done: make(chan struct{}),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(s.done)
		return s, func() {}
	}
	h.subs[s] = struct{}{}
	return s, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[s]; ok {
			delete(h.subs, s)
			close(s.done)
		}
	}
}

// Close ends every stream, e.g. on shutdown, where open streams would otherwise delay it.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		delete(h.subs, s)
		close(s.done)
	}
}

// Server-sent events of GET /api/events (FP5-F-10) and GET /api/admin/events (FP8-F-02):
//
//	snapshot  all workspaces of the user (of all users for admins), on connect and whenever the
//	          stream lagged behind
//	upsert    one workspace that was created or changed
//	delete    {"owner": …, "name": …} of a workspace that is gone
//	signout   the session ended ("sign out everywhere", disabled); the stream closes
//
// The browser's EventSource reconnects by itself and gets a new snapshot. An admin's stream simply
// ends when the user is no longer an admin; the reconnect is then refused.
func (a *Workspaces) events(w http.ResponseWriter, r *http.Request) {
	a.stream(w, r, naming.Namespace(username(r)), a.snapshot, nil)
}

func (a *Workspaces) adminEvents(w http.ResponseWriter, r *http.Request) {
	stillAdmin := func() bool {
		p, ok := a.auth.SessionPrincipal(r)
		return ok && p.User.Spec.Role == idev1alpha1.RoleAdmin
	}
	a.stream(w, r, "", a.snapshotAll, stillAdmin)
}

// stream serves an event stream of a namespace ("" for all); allowed, if set, is checked with
// every heartbeat besides the session.
func (a *Workspaces) stream(w http.ResponseWriter, r *http.Request, namespace string,
	list func(*http.Request) ([]WorkspaceResponse, error), allowed func() bool) {
	user := username(r)
	rc := http.NewResponseController(w)
	sub, cancel := a.hub.subscribe(namespace)
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(event string, data any) error {
		payload, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
			return err
		}
		return rc.Flush()
	}
	snapshot := func() error {
		out, err := list(r)
		if err != nil {
			a.log.Error("Reading the workspaces of an event stream", "user", user, "error", err)
			return err
		}
		return send("snapshot", out)
	}

	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil {
		return
	}
	if snapshot() != nil {
		return
	}
	heartbeat := time.NewTicker(HeartbeatInterval)
	defer heartbeat.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-sub.done:
			return
		case <-sub.resync:
			err = snapshot()
		case ref := <-sub.changes:
			err = a.sendChange(r, ref, send)
		case <-heartbeat.C:
			if !a.auth.SessionValid(r) {
				_ = send("signout", struct{}{})
				return
			}
			if allowed != nil && !allowed() {
				return
			}
			if _, err = fmt.Fprint(w, ": heartbeat\n\n"); err == nil {
				err = rc.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// sendChange sends the current state of a changed workspace from the cache.
func (a *Workspaces) sendChange(r *http.Request, ref workspaceRef, send func(string, any) error) error {
	owner, _ := naming.UsernameFromNamespace(ref.namespace)
	ws, err := a.store.GetWorkspace(r.Context(), owner, ref.name)
	switch {
	case errors.Is(err, k8s.ErrNotFound):
		return send("delete", map[string]string{"owner": owner, "name": ref.name})
	case err != nil:
		return err
	default:
		return send("upsert", a.workspaceResponse(r.Context(), ws))
	}
}
