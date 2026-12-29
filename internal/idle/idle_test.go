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

package idle

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/utils/ptr"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func TestTimeout_FP7_F_03(t *testing.T) {
	tests := []struct {
		name     string
		own      *int32
		template *idev1alpha1.IdleTimeoutSpec
		missing  bool
		want     int32
	}{
		{name: "nothing set", want: 0},
		{name: "only the workspace", own: ptr.To[int32](60), want: 60},
		{name: "the default is not read", template: &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 30}, want: 0},
		{name: "below the maximum", own: ptr.To[int32](60),
			template: &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 30, MaxMinutes: ptr.To[int32](120)}, want: 60},
		{name: "above the maximum", own: ptr.To[int32](600),
			template: &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 30, MaxMinutes: ptr.To[int32](120)}, want: 120},
		{name: "only the maximum",
			template: &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 30, MaxMinutes: ptr.To[int32](120)}, want: 120},
		{name: "template missing", own: ptr.To[int32](60), missing: true, want: 60},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws := &idev1alpha1.Workspace{Spec: idev1alpha1.WorkspaceSpec{IdleTimeoutMinutes: tt.own}}
			tmpl := &idev1alpha1.WorkspaceTemplate{Spec: idev1alpha1.WorkspaceTemplateSpec{IdleTimeout: tt.template}}
			if tt.missing {
				tmpl = nil
			}
			if got := Timeout(ws, tmpl); got != tt.want {
				t.Errorf("Timeout = %d, want %d", got, tt.want)
			}
		})
	}
}

// probe starts a server in place of code-server and returns a Prober for its port.
func probe(t *testing.T, h http.HandlerFunc) *Prober {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return newProber(n)
}

func TestLastUse_FP7_F_04(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    time.Time
		wantErr string
	}{
		{name: "used", handler: answer(http.StatusOK, `{"status":"alive","lastHeartbeat":1798542153345}`),
			want: time.UnixMilli(1798542153345)},
		{name: "not used yet", handler: answer(http.StatusOK, `{"status":"expired","lastHeartbeat":0}`)},
		{name: "another answer", handler: answer(http.StatusOK, `{"status":"ok"}`), wantErr: "last use"},
		{name: "negative", handler: answer(http.StatusOK, `{"lastHeartbeat":-1}`), wantErr: "last use"},
		{name: "not JSON", handler: answer(http.StatusOK, `<html>`), wantErr: "last use"},
		{name: "too long", handler: answer(http.StatusOK, `{"lastHeartbeat":1,"x":"`+strings.Repeat("x", maxAnswer)+`"}`),
			wantErr: "too long"},
		{name: "error status", handler: answer(http.StatusInternalServerError, ""), wantErr: "status 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := probe(t, tt.handler).LastUse(t.Context(), "127.0.0.1")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !got.Equal(tt.want) {
				t.Errorf("LastUse = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

// TestLastUseRedirect_FP7_F_04 checks that a workspace cannot send the operator elsewhere.
func TestLastUseRedirect_FP7_F_04(t *testing.T) {
	var followed atomic.Bool
	p := probe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthPath {
			followed.Store(true)
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	if _, err := p.LastUse(t.Context(), "127.0.0.1"); err == nil || followed.Load() {
		t.Errorf("error = %v, followed = %v, want an error without following", err, followed.Load())
	}
}

// TestLastUseClosesConnection_FP7_F_04: code-server counts an open connection as use, so every
// check has to ask for its connection to be closed.
func TestLastUseClosesConnection_FP7_F_04(t *testing.T) {
	addrs := map[string]bool{}
	p := probe(t, func(w http.ResponseWriter, r *http.Request) {
		if !r.Close {
			t.Error("the request does not ask to close the connection")
		}
		addrs[r.RemoteAddr] = true
		_, _ = w.Write([]byte(`{"lastHeartbeat":1}`))
	})
	for range 3 {
		if _, err := p.LastUse(t.Context(), "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	if len(addrs) != 3 {
		t.Errorf("%d connections for 3 checks", len(addrs))
	}
}

func TestLastUseUnreachable_FP7_F_07(t *testing.T) {
	p := probe(t, func(http.ResponseWriter, *http.Request) {})
	for _, ip := range []string{"", "example.org", "127.0.0.1:80"} {
		if _, err := p.LastUse(t.Context(), ip); err == nil {
			t.Errorf("LastUse(%q) succeeded", ip)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.port = l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if _, err := p.LastUse(t.Context(), "127.0.0.1"); err == nil || strings.Contains(err.Error(), "healthz") {
		t.Errorf("error = %v, want a short reason", err)
	}
}

// TestLastUseTimeout_FP7_F_07: users read the reason on the card, so it is in plain words.
func TestLastUseTimeout_FP7_F_07(t *testing.T) {
	p := probe(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	p.client.Timeout = 50 * time.Millisecond
	if _, err := p.LastUse(t.Context(), "127.0.0.1"); err == nil || err.Error() != "code-server did not answer within 50ms" {
		t.Errorf("error = %v", err)
	}
}
