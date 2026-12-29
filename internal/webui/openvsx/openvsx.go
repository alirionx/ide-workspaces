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
// exists (FP16-F-04, FP16-F-05). It sends only the ID and the version.
package openvsx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

// Client asks one registry. The zero URL switches the check off.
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
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	publisher, name, _ := strings.Cut(id, ".")
	address := c.URL + "/api/" + url.PathEscape(publisher) + "/" + url.PathEscape(name)
	if version != "" {
		address += "/" + url.PathEscape(version)
	}
	host := strings.TrimPrefix(c.URL, "https://")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Result{State: Unchecked, Reason: host + " could not be asked"}
	}
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Result{State: Unchecked, Reason: host + " does not answer"}
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return Result{State: Missing}
	default:
		return Result{State: Unchecked, Reason: fmt.Sprintf("%s answered with HTTP %d", host, resp.StatusCode)}
	}
	var body struct {
		Name                 string `json:"name"`
		DisplayName          string `json:"displayName"`
		Namespace            string `json:"namespace"`
		NamespaceDisplayName string `json:"namespaceDisplayName"`
		Verified             bool   `json:"verified"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil || body.Name == "" {
		return Result{State: Unchecked, Reason: host + " gave no usable answer"}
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
