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

type subscription struct {
	namespace string
	names     chan string
	resync    chan struct{}
	done      chan struct{}
}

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

// Notify tells the streams of a namespace that a workspace changed. It never blocks: a stream that
// lags behind gets a full snapshot instead.
func (h *Hub) Notify(namespace, name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.namespace != namespace {
			continue
		}
		select {
		case s.names <- name:
		default:
			select {
			case s.resync <- struct{}{}:
			default:
			}
		}
	}
}

// subscribe returns a subscription to the changes of a namespace and a function that ends it.
func (h *Hub) subscribe(namespace string) (*subscription, func()) {
	s := &subscription{
		namespace: namespace, names: make(chan string, subscriptionBuffer),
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

// Server-sent events of GET /api/events (FP5-F-10):
//
//	snapshot  all workspaces of the user, on connect and whenever the stream lagged behind
//	upsert    one workspace that was created or changed
//	delete    {"name": …} of a workspace that is gone
//	signout   the session ended ("sign out everywhere", disabled); the stream closes
//
// The browser's EventSource reconnects by itself and gets a new snapshot.
func (a *Workspaces) events(w http.ResponseWriter, r *http.Request) {
	user := username(r)
	rc := http.NewResponseController(w)
	sub, cancel := a.hub.subscribe(naming.Namespace(user))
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
		list, err := a.snapshot(r)
		if err != nil {
			a.log.Error("Reading the workspaces of an event stream", "user", user, "error", err)
			return err
		}
		return send("snapshot", list)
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
		case name := <-sub.names:
			ws, getErr := a.store.GetWorkspace(r.Context(), user, name)
			switch {
			case errors.Is(getErr, k8s.ErrNotFound):
				err = send("delete", map[string]string{"name": name})
			case getErr != nil:
				err = getErr
			default:
				err = send("upsert", a.workspaceResponse(ws))
			}
		case <-heartbeat.C:
			if !a.auth.SessionValid(r) {
				_ = send("signout", struct{}{})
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
