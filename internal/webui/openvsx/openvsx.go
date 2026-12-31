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
// Package openvsx asks Open VSX, the extension registry of code-server, whether an extension
// exists (FP16-F-04), and searches it (FP16-F-12). It sends only the ID and the version, or the
// text of the search (FP16-F-05).
package openvsx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultURL is the public registry.
const DefaultURL = "https://open-vsx.org"

const (
	// timeout bounds one question, so that a slow registry never holds up saving an image.
	timeout = 5 * time.Second
	// cacheTTL and cacheSize bound the answers kept in memory.
	cacheTTL  = 5 * time.Minute
	cacheSize = 1000
	// searchSize is the number of hits asked for.
	searchSize = 30
	// builtinNamespace holds the extensions that are part of VS Code, and so of code-server.
	builtinNamespace = "vscode"
	// maxBody bounds an answer; one with many versions has some 10 KiB.
	maxBody = 2 << 20
)

// State tells what is known about an extension.
type State string

// The states of an extension; Unchecked means that the registry did not answer, or that the check
// is off.
const (
	Found     State = "found"
	Missing   State = "missing"
	Unchecked State = "unchecked"
)

// Result is the answer for one extension.
type Result struct {
	State State `json:"state"`
	// Name and Publisher are the display names; Verified tells whether the registry has verified
	// that the publisher owns its namespace.
	Name      string `json:"name,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Verified  bool   `json:"verified,omitempty"`
	// Reason tells why the extension is unchecked.
	Reason string `json:"reason,omitempty"`
}

// Hit is one extension that a search found. All texts come from its publisher.
type Hit struct {
	// ID is <publisher>.<name>.
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Downloads   int64  `json:"downloads"`
	Verified    bool   `json:"verified,omitempty"`
}

// Client asks one registry. The zero URL switches the check and the search off.
type Client struct {
	URL  string
	HTTP *http.Client

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	result  Result
	expires time.Time
}

// ParseURL checks the address of a registry; empty switches the check off.
func ParseURL(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q is not an https:// address", s)
	}
	return strings.TrimSuffix(s, "/"), nil
}

// Check looks up <publisher>.<name>, in a version or, without one, at all. The caller has checked
// the format of both. It never fails: without an answer the extension is Unchecked.
func (c *Client) Check(ctx context.Context, id, version string) Result {
	if c.URL == "" {
		return Result{State: Unchecked, Reason: "the check is switched off"}
	}
	key := strings.ToLower(id) + "@" + version
	if r, ok := c.cached(key); ok {
		return r
	}
	r := c.ask(ctx, id, version)
	if r.State != Unchecked {
		c.store(key, r)
	}
	return r
}

func (c *Client) cached(key string) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	return e.result, ok && time.Now().Before(e.expires)
}

func (c *Client) store(key string, r Result) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil || len(c.cache) >= cacheSize {
		c.cache = map[string]entry{}
	}
	c.cache[key] = entry{result: r, expires: time.Now().Add(cacheTTL)}
}

func (c *Client) ask(ctx context.Context, id, version string) Result {
	publisher, name, _ := strings.Cut(id, ".")
	path := "/api/" + url.PathEscape(publisher) + "/" + url.PathEscape(name)
	if version != "" {
		path += "/" + url.PathEscape(version)
	}
	var body struct {
		Name                 string `json:"name"`
		DisplayName          string `json:"displayName"`
		Namespace            string `json:"namespace"`
		NamespaceDisplayName string `json:"namespaceDisplayName"`
		Verified             bool   `json:"verified"`
	}
	err := c.get(ctx, path, &body)
	switch {
	case errors.Is(err, errNotFound):
		return Result{State: Missing}
	case err != nil:
		return Result{State: Unchecked, Reason: err.Error()}
	case body.Name == "":
		return Result{State: Unchecked, Reason: c.host() + " gave no usable answer"}
	}
	r := Result{State: Found, Name: body.DisplayName, Publisher: body.NamespaceDisplayName, Verified: body.Verified}
	if r.Name == "" {
		r.Name = body.Name
	}
	if r.Publisher == "" {
		r.Publisher = body.Namespace
	}
	return r
}

// Enabled tells whether there is a registry to ask.
func (c *Client) Enabled() bool { return c.URL != "" }

// Search returns the best hits for a text, without extensions that code-server brings along and
// deprecated ones (FP16-F-12). The error tells why there is no answer.
func (c *Client) Search(ctx context.Context, text string) ([]Hit, error) {
	if !c.Enabled() {
		return nil, errors.New("the search is switched off")
	}
	var body struct {
		Extensions []struct {
			Name          string `json:"name"`
			Namespace     string `json:"namespace"`
			DisplayName   string `json:"displayName"`
			Description   string `json:"description"`
			DownloadCount int64  `json:"downloadCount"`
			Verified      bool   `json:"verified"`
			Deprecated    bool   `json:"deprecated"`
		} `json:"extensions"`
	}
	query := url.Values{"query": {text}, "size": {strconv.Itoa(searchSize)}}
	switch err := c.get(ctx, "/api/-/search?"+query.Encode(), &body); {
	case errors.Is(err, errNotFound):
		return nil, fmt.Errorf("%s has no search", c.host())
	case err != nil:
		return nil, err
	}
	hits := make([]Hit, 0, len(body.Extensions))
	for _, e := range body.Extensions {
		if e.Name == "" || e.Namespace == "" || e.Deprecated || strings.EqualFold(e.Namespace, builtinNamespace) {
			continue
		}
		h := Hit{ID: e.Namespace + "." + e.Name, Name: e.DisplayName, Description: e.Description,
			Downloads: e.DownloadCount, Verified: e.Verified}
		if h.Name == "" {
			h.Name = e.Name
		}
		hits = append(hits, h)
	}
	return hits, nil
}

var errNotFound = errors.New("not found")

func (c *Client) host() string { return strings.TrimPrefix(c.URL, "https://") }

// get reads one answer of the registry. Its errors are meant for the user.
func (c *Client) get(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+path, nil)
	if err != nil {
		return fmt.Errorf("%s could not be asked", c.host())
	}
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s does not answer", c.host())
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return errNotFound
	default:
		return fmt.Errorf("%s answered with HTTP %d", c.host(), resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(into); err != nil {
		return fmt.Errorf("%s gave no usable answer", c.host())
	}
	return nil
}
