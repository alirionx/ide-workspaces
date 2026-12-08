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

// Package server wires the HTTP routes of the web UI: health endpoints, the REST API and the
// embedded single-page app.
package server

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/alirionx/ide-workspaces/internal/version"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

// Server serves the web UI.
type Server struct {
	mux    *http.ServeMux
	static fs.FS
	log    *slog.Logger
	auth   *auth.Service
	apis   []Routes
}

// Routes is a part of the REST API that registers its own routes.
type Routes interface {
	Register(mux *http.ServeMux)
}

// Option configures a Server.
type Option func(*Server)

// WithAuth adds sign-in, sessions and workspace access (FP-4); without it the server serves only
// health endpoints and the SPA.
func WithAuth(a *auth.Service) Option {
	return func(s *Server) { s.auth = a }
}

// WithRoutes adds parts of the REST API, such as the user administration.
func WithRoutes(r ...Routes) Option {
	return func(s *Server) { s.apis = append(s.apis, r...) }
}

// New returns the web UI handler. static holds the built SPA (index.html and assets); it may be
// empty in development, where Vite serves the SPA and proxies /api to this server.
func New(static fs.FS, log *slog.Logger, opts ...Option) *Server {
	s := &Server{mux: http.NewServeMux(), static: static, log: log}
	for _, o := range opts {
		o(s)
	}
	s.routes()
	return s
}

// Handle registers an additional handler, e.g. the REST API of a later pack.
func (s *Server) Handle(pattern string, h http.Handler) {
	s.mux.Handle(pattern, h)
}

func (s *Server) routes() {
	// Probes for Kubernetes (NF-23); FP0-F-03.
	s.mux.HandleFunc("GET /healthz", s.handleProbe)
	s.mux.HandleFunc("GET /readyz", s.handleProbe)

	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	if s.auth != nil {
		s.auth.Register(s.mux)
	}
	for _, r := range s.apis {
		r.Register(s.mux)
	}
	// Unknown API paths answer with JSON, never with the SPA's index.html; without a session
	// with 401 like every other API path.
	var notFound http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "not found")
	})
	if s.auth != nil {
		notFound = s.auth.RequireSession(notFound)
	}
	s.mux.Handle("/api/", notFound)

	// Registered without a method: "GET /" would conflict with the method-less "/api/" pattern.
	s.mux.HandleFunc("/", s.handleSPA)
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w.Header())
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleProbe(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// HealthResponse is the body of GET /api/health.
type HealthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, HealthResponse{Status: "ok", Version: version.Version})
}

// handleSPA serves files of the built SPA and falls back to index.html for client-side routes.
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" {
		if info, err := fs.Stat(s.static, name); err == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash into every asset name.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			// fs.FS rejects ".." and absolute paths (fs.ValidPath), and name is cleaned above.
			http.ServeFileFS(w, r, s.static, name) //nolint:gosec // G703: cannot leave the embedded FS
			return
		}
		// A missing file with an extension is a real 404, not a client-side route.
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
	}

	index, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.log.Error("Failed to read index.html", "error", err)
		}
		http.Error(w, "The web UI is not built. Run 'make web' and rebuild the binary.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(index)
}

func setSecurityHeaders(h http.Header) {
	// Content security policy (NF-03); writes are protected by CSRF tokens and the Origin check
	// in internal/webui/auth. Vuetify injects its theme as inline styles, hence 'unsafe-inline'
	// for styles only.
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; "+
		"style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; "+
		"connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	// The app is HTTPS only (the Gateway redirects HTTP); browsers ignore the header over plain
	// HTTP in local development. Without includeSubDomains: other hosts under the base domain are
	// not the app's to decide (FP6-F-05).
	h.Set("Strict-Transport-Security", "max-age=31536000")
}
