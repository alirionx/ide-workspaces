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

// Package features reads the public catalog of Dev Container Features and searches it (FP-18,
// ADR-0029). The catalog is community data without a specified format: only the needed fields are
// kept, and entries that cannot be read are skipped (FP18-F-11).
package features

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
)

// DefaultURL is the catalog of the Dev Container project.
const DefaultURL = "https://containers.dev/static/devcontainer-index.json"

// The limits of FP18-F-02 and FP18-F-10.
const (
	MaxHits    = 30
	refresh    = 6 * time.Hour
	retry      = time.Minute
	timeout    = 15 * time.Second
	maxCatalog = 16 << 20
)

// https is the only scheme a catalog is read with.
const https = "https"

// officialPrefix marks the Features of the Dev Container project.
const officialPrefix = "ghcr.io/devcontainers/features/"

// ErrOff tells that the search is switched off.
var ErrOff = errors.New("the search for Features is switched off")

// LoadError tells why the catalog could not be loaded; Detail is the original error.
type LoadError struct{ Reason, Detail string }

func (e *LoadError) Error() string { return "the catalog of Features cannot be loaded: " + e.Reason }

// detail is the original error behind a LoadError.
func detail(err error) string {
	if e, ok := errors.AsType[*LoadError](err); ok {
		return e.Detail
	}
	return ""
}

// Hit is a Feature as the search shows it. All texts come from its publisher.
type Hit struct {
	// ID is without a version, Reference with the major version.
	ID               string `json:"id"`
	Reference        string `json:"reference"`
	Major            string `json:"major"`
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	Publisher        string `json:"publisher,omitempty"`
	DocumentationURL string `json:"documentationURL,omitempty"`
	Official         bool   `json:"official,omitempty"`
	Deprecated       bool   `json:"deprecated,omitempty"`
	// NoEffect names what the Feature asks for and workspaces do not have (FP18-F-05).
	NoEffect []string `json:"noEffect,omitempty"`
}

// Option is an option of a Feature.
type Option struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	// Default is a string or a boolean; without one it is empty or false.
	Default any `json:"default"`
	// Values are the proposals or, if Fixed, the only values allowed.
	Values []string `json:"values,omitempty"`
	Fixed  bool     `json:"fixed,omitempty"`
}

// Feature is a Feature with its options, in the order of the catalog.
type Feature struct {
	Hit
	Options []Option `json:"options"`

	// title is what comes first in the order of hits, text all that is searched; both lower case.
	title, text string
}

// Result is the answer to a search.
type Result struct {
	Total int   `json:"total"`
	Hits  []Hit `json:"hits"`
}

// Catalog keeps a copy of the catalog in memory. The zero URL switches it off.
type Catalog struct {
	URL  string
	HTTP *http.Client
	// Log gets every failed load; optional.
	Log *slog.Logger

	mu       sync.Mutex
	features []Feature
	byID     map[string]int
	// loading is closed when the running load ends; next is the time of the earliest next one.
	loading chan struct{}
	next    time.Time
	err     error
	now     func() time.Time
}

// ParseURL checks the address of a catalog; empty switches the search off.
func ParseURL(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != https || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q is not an https:// address", s)
	}
	return s, nil
}

// Search returns the Features that contain all words of the query (FP18-F-01), in the order of
// FP18-F-02. Nothing of the query leaves the process.
func (c *Catalog) Search(ctx context.Context, query string) (Result, error) {
	features, _, err := c.get(ctx)
	if err != nil {
		return Result{}, err
	}
	words := strings.Fields(strings.ToLower(query))
	res := Result{Hits: []Hit{}}
	if len(words) == 0 {
		return res, nil
	}
	contains := func(s string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(s, w) })
	}
	type ranked struct {
		*Feature
		inTitle, exact bool
	}
	var found []ranked
	for i := range features {
		f := &features[i]
		if contains(f.text) {
			last := f.ID[strings.LastIndex(f.ID, "/")+1:]
			found = append(found, ranked{Feature: f, inTitle: contains(f.title), exact: last == strings.Join(words, "-")})
		}
	}
	first := func(a, b bool) int {
		switch {
		case a == b:
			return 0
		case a:
			return -1
		}
		return 1
	}
	slices.SortStableFunc(found, func(a, b ranked) int {
		return cmp.Or(first(!a.Deprecated, !b.Deprecated), first(a.Official, b.Official),
			first(a.inTitle, b.inTitle), first(a.exact, b.exact), strings.Compare(a.ID, b.ID))
	})
	res.Total = len(found)
	for _, f := range found[:min(len(found), MaxHits)] {
		res.Hits = append(res.Hits, f.Hit)
	}
	return res, nil
}

// Get returns a Feature by its ID, with or without a version; ok is false if the catalog does not
// have it.
func (c *Catalog) Get(ctx context.Context, id string) (f Feature, ok bool, err error) {
	features, byID, err := c.get(ctx)
	if err != nil {
		return Feature{}, false, err
	}
	i, ok := byID[withoutVersion(strings.ToLower(id))]
	if !ok {
		return Feature{}, false, nil
	}
	return features[i], true, nil
}

// withoutVersion cuts off a tag or digest; a colon before the last slash belongs to a port.
func withoutVersion(id string) string {
	id, _, _ = strings.Cut(id, "@")
	if i := strings.LastIndex(id, ":"); i > strings.LastIndex(id, "/") {
		return id[:i]
	}
	return id
}

// get returns the current copy. Only the first use waits for the source; later refreshes run in
// the background, and a failed one keeps the old copy (FP18-F-10).
func (c *Catalog) get(ctx context.Context) ([]Feature, map[string]int, error) {
	if c.URL == "" {
		return nil, nil, ErrOff
	}
	c.mu.Lock()
	if c.now == nil {
		c.now = time.Now
	}
	if c.loading == nil && !c.now().Before(c.next) {
		c.loading = make(chan struct{})
		// The load serves all requests, so it does not end with the one that started it.
		go c.load(context.WithoutCancel(ctx), c.loading)
	}
	loading := c.loading
	if c.features == nil && loading != nil {
		c.mu.Unlock()
		select {
		case <-loading:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		c.mu.Lock()
	}
	defer c.mu.Unlock()
	if c.features == nil {
		return nil, nil, c.err
	}
	return c.features, c.byID, nil
}

func (c *Catalog) load(ctx context.Context, done chan struct{}) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	list, err := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.err, c.next = err, c.now().Add(retry)
		if c.Log != nil {
			c.Log.Warn("The catalog of Features could not be loaded", "error", err, "details", detail(err), "oldCopy", c.features != nil)
		}
	} else {
		c.features, c.byID = list, make(map[string]int, len(list))
		for i, f := range list {
			c.byID[f.ID] = i
		}
		c.err, c.next = nil, c.now().Add(refresh)
	}
	c.loading = nil
	close(done)
}

func (c *Catalog) fetch(ctx context.Context) ([]Feature, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return nil, &LoadError{Reason: "its address is invalid", Detail: err.Error()}
	}
	host := req.URL.Host
	req.Header.Set("Accept", "application/json")
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != https || len(via) >= 5 {
			return errors.New("redirect refused: " + r.URL.Host)
		}
		return nil
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, &LoadError{Reason: host + " does not answer", Detail: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &LoadError{Reason: fmt.Sprintf("%s answered with HTTP %d", host, resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalog+1))
	if err != nil {
		return nil, &LoadError{Reason: host + " did not send all of it", Detail: err.Error()}
	}
	if len(body) > maxCatalog {
		return nil, &LoadError{Reason: fmt.Sprintf("%s sent more than %d MiB", host, maxCatalog>>20)}
	}
	list, err := parse(body)
	if err != nil {
		return nil, &LoadError{Reason: host + " sent something else than a catalog of Features", Detail: err.Error()}
	}
	return list, nil
}

// parse reads the catalog and keeps what the search needs; it fails only if there is no Feature
// at all.
func parse(body []byte) ([]Feature, error) {
	var index struct {
		Collections []json.RawMessage `json:"collections"`
	}
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, err
	}
	var out []Feature
	seen := map[string]bool{}
	for _, raw := range index.Collections {
		var collection map[string]json.RawMessage
		if json.Unmarshal(raw, &collection) != nil {
			continue
		}
		var source, list = map[string]json.RawMessage{}, []json.RawMessage{}
		_ = json.Unmarshal(collection["sourceInformation"], &source)
		_ = json.Unmarshal(collection["features"], &list)
		for _, r := range list {
			if f, ok := parseFeature(r, text(source["maintainer"])); ok && !seen[f.ID] {
				seen[f.ID] = true
				out = append(out, f)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no Features found")
	}
	return out, nil
}

// unsupported are the properties of a Feature that end up in a label of the image, which
// ide-workspaces does not read: workspaces are locked down and have a start of their own.
var unsupported = []struct{ key, name string }{
	{"privileged", "privileged mode"},
	{"capAdd", "extra capabilities"},
	{"securityOpt", "security options"},
	{"mounts", "mounts"},
	{"entrypoint", "its entrypoint"},
	{"init", "its init process"},
	{"onCreateCommand", "onCreateCommand"},
	{"updateContentCommand", "updateContentCommand"},
	{"postCreateCommand", "postCreateCommand"},
	{"postStartCommand", "postStartCommand"},
	{"postAttachCommand", "postAttachCommand"},
}

func parseFeature(raw json.RawMessage, publisher string) (Feature, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return Feature{}, false
	}
	// The Dev Containers CLI turns IDs into lower case, too: a registry knows nothing else.
	id, major := strings.ToLower(text(m["id"])), text(m["majorVersion"])
	if major == "" {
		major, _, _ = strings.Cut(text(m["version"]), ".")
	}
	reference := id + ":" + major
	if withoutVersion(id) != id || imagedef.ValidateFeatureID(reference) != nil {
		return Feature{}, false
	}
	f := Feature{
		ID: id, Reference: reference, Major: major, Name: text(m["name"]), Description: text(m["description"]),
		Publisher: publisher, DocumentationURL: link(text(m["documentationURL"])),
		Official: strings.HasPrefix(id, officialPrefix), Deprecated: set(m["deprecated"]),
		Options: parseOptions(m["options"]),
	}
	if f.Name == "" {
		f.Name = id[strings.LastIndex(id, "/")+1:]
	}
	for _, u := range unsupported {
		if set(m[u.key]) {
			f.NoEffect = append(f.NoEffect, u.name)
		}
	}
	f.title = strings.ToLower(f.ID + "\n" + f.Name)
	f.text = strings.ToLower(f.title + "\n" + f.Description + "\n" + strings.Join(texts(m["keywords"]), "\n"))
	return f, true
}

// parseOptions reads the options in the order of the catalog, which a Go map would lose. Those
// that are not an object, or that no image could be saved with, are skipped.
func parseOptions(raw json.RawMessage) []Option {
	out := []Option{}
	var options map[string]json.RawMessage
	if json.Unmarshal(raw, &options) != nil {
		return out
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	_, _ = dec.Token() // the opening brace
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return out
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return out
		}
		name, _ := key.(string)
		var m map[string]json.RawMessage
		if !imagedef.ValidOptionName(name) || json.Unmarshal(value, &m) != nil || m == nil {
			continue
		}
		o := Option{Name: name, Type: "string", Description: text(m["description"]), Default: text(m["default"]), Values: texts(m["proposals"])}
		if text(m["type"]) == "boolean" {
			// Some publishers write "true" instead of true.
			o.Type, o.Default, o.Values = "boolean", set(m["default"]) && text(m["default"]) != "false", nil
		} else if enum := texts(m["enum"]); len(enum) > 0 {
			o.Values, o.Fixed = enum, true
		}
		out = append(out, o)
	}
	return out
}

// text returns a string, or "" for anything else.
func text(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return strings.TrimSpace(s)
}

// texts returns the strings of a list.
func texts(raw json.RawMessage) []string {
	var list []json.RawMessage
	_ = json.Unmarshal(raw, &list)
	var out []string
	for _, r := range list {
		if s := text(r); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// set tells whether a property is there and neither false nor empty.
func set(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch val := v.(type) {
	case nil:
		return false
	case bool:
		return val
	case string:
		return val != ""
	case []any:
		return len(val) > 0
	case map[string]any:
		return len(val) > 0
	}
	return true
}

// link returns an address with http or https, or "" for anything else (FP18-F-11).
func link(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != https && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return u.String()
}
