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
package openvsx

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestCheck_FP16_F_04_F_05(t *testing.T) {
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/api/redhat/vscode-yaml", "/api/redhat/vscode-yaml/1.15.0":
			_, _ = w.Write([]byte(`{"name": "vscode-yaml", "displayName": "YAML", "namespace": "redhat", "namespaceDisplayName": "Red Hat", "verified": true}`))
		case "/api/plain/ext":
			_, _ = w.Write([]byte(`{"name": "ext", "namespace": "plain"}`))
		case "/api/broken/ext":
			_, _ = w.Write([]byte(`<html>`))
		case "/api/busy/ext":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, HTTP: srv.Client()}

	for _, tt := range []struct {
		id, version string
		want        Result
	}{
		{"redhat.vscode-yaml", "", Result{State: Found, Name: "YAML", Publisher: "Red Hat", Verified: true}},
		{"redhat.vscode-yaml", "1.15.0", Result{State: Found, Name: "YAML", Publisher: "Red Hat", Verified: true}},
		{"redhat.vscode-yaml", "9.9.9", Result{State: Missing}},
		{"plain.ext", "", Result{State: Found, Name: "ext", Publisher: "plain"}},
		{"ms-python.vscode-pylance", "", Result{State: Missing}},
	} {
		if got := c.Check(t.Context(), tt.id, tt.version); got != tt.want {
			t.Errorf("%s@%s = %+v, want %+v", tt.id, tt.version, got, tt.want)
		}
	}
	for _, id := range []string{"broken.ext", "busy.ext"} {
		if got := c.Check(t.Context(), id, ""); got.State != Unchecked || got.Reason == "" {
			t.Errorf("%s = %+v", id, got)
		}
	}

	// Answers are kept, whatever the case of the ID; missing answers are asked for again.
	before := len(asked)
	c.Check(t.Context(), "RedHat.vscode-yaml", "")
	if len(asked) != before {
		t.Error("a known extension was asked for again")
	}
	c.Check(t.Context(), "busy.ext", "")
	if len(asked) != before+1 {
		t.Error("an unchecked extension was not asked for again")
	}

	srv.Close()
	if got := c.Check(t.Context(), "other.ext", ""); got.State != Unchecked {
		t.Errorf("unreachable = %+v", got)
	}
	if got := (&Client{}).Check(t.Context(), "other.ext", ""); got.State != Unchecked {
		t.Errorf("switched off = %+v", got)
	}
}

func TestParseURL_FP16_F_05(t *testing.T) {
	for in, want := range map[string]string{"": "", DefaultURL: DefaultURL, "https://vsx.example/base/": "https://vsx.example/base"} {
		if got, err := ParseURL(in); err != nil || got != want {
			t.Errorf("ParseURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"http://open-vsx.org", "open-vsx.org", "https://", "https://u:p@x.example", "https://x.example?a=b"} {
		if _, err := ParseURL(in); err == nil {
			t.Errorf("ParseURL(%q) accepted", in)
		}
	}
}

func TestSearch_FP16_F_12(t *testing.T) {
	var query string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		if r.URL.Path != "/api/-/search" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		switch r.URL.Query().Get("query") {
		case "busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "gone":
			w.WriteHeader(http.StatusNotFound)
		case "broken":
			_, _ = w.Write([]byte(`<html>`))
		case "nothing":
			_, _ = w.Write([]byte(`{"offset": 0, "totalSize": 0, "extensions": []}`))
		default:
			_, _ = w.Write([]byte(`{"offset": 0, "totalSize": 5, "extensions": [
				{"name": "vscode-yaml", "namespace": "redhat", "displayName": "YAML", "description": "YAML support", "downloadCount": 9754374, "verified": true, "deprecated": false},
				{"name": "yaml", "namespace": "vscode", "displayName": "YAML Language Basics (built-in)"},
				{"name": "old", "namespace": "jane", "deprecated": true},
				{"name": "", "namespace": "jane"},
				{"name": "plain", "namespace": "jane"}]}`))
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, HTTP: srv.Client()}

	got, err := c.Search(t.Context(), "yaml & more")
	want := []Hit{
		{ID: "redhat.vscode-yaml", Name: "YAML", Description: "YAML support", Downloads: 9754374, Verified: true},
		{ID: "jane.plain", Name: "plain"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Search = %+v, %v", got, err)
	}
	if query != "query=yaml+%26+more&size=30" {
		t.Errorf("query %q", query)
	}
	if got, err := c.Search(t.Context(), "nothing"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("nothing = %+v, %v", got, err)
	}
	for text, want := range map[string]string{"busy": "answered with HTTP 429", "gone": "has no search", "broken": "gave no usable answer"} {
		if _, err := c.Search(t.Context(), text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	srv.Close()
	if _, err := c.Search(t.Context(), "yaml"); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Errorf("unreachable: %v", err)
	}
	if off := (&Client{}); off.Enabled() {
		t.Error("the zero client is enabled")
	} else if _, err := off.Search(t.Context(), "yaml"); err == nil {
		t.Error("the switched-off search answered")
	}
}
