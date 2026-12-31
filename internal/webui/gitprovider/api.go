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

package gitprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// maxResponseBytes bounds every response body; image definitions are a few KiB.
const maxResponseBytes = 2 << 20

// apiClient is the JSON-over-HTTPS client both providers share.
type apiClient struct {
	http *http.Client
	// base is the API root, e.g. https://api.github.com.
	base string
	// host names the provider in messages.
	host string
	// header sets authentication and the provider's headers.
	header func(h http.Header)
	// classify translates provider-specific error responses; nil falls back to the defaults.
	classify func(status int, h http.Header, msg string) *Error
}

// do sends a request and decodes a JSON answer into out. path is relative to base and already
// escaped.
func (c *apiClient) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	u := c.base + "/" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ide-workspaces")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.header(req.Header)

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{
			Kind:    KindUnreachable,
			Message: fmt.Sprintf("%s cannot be reached; check the URL and the web UI's outbound HTTPS access", c.host),
			Detail:  transportDetail(err),
		}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return &Error{Kind: KindUnreachable, Message: fmt.Sprintf("the answer of %s broke off; try again", c.host), Detail: err.Error()}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || len(bytes.TrimSpace(raw)) == 0 {
			return nil
		}
		if err := json.Unmarshal(raw, out); err != nil {
			return &Error{Kind: KindOther, Message: fmt.Sprintf("%s sent an answer the web UI cannot read", c.host), Status: resp.StatusCode, Detail: err.Error()}
		}
		return nil
	}
	return c.translate(resp.StatusCode, resp.Header, providerMessage(raw))
}

// translate turns an error response into an *Error (FP11-F-09).
func (c *apiClient) translate(status int, h http.Header, msg string) *Error {
	detail := fmt.Sprintf("HTTP %d: %s", status, msg)
	if c.classify != nil {
		if e := c.classify(status, h, msg); e != nil {
			e.Status, e.Detail = status, detail
			return e
		}
	}
	e := &Error{Status: status, Detail: detail}
	switch {
	case status == http.StatusUnauthorized:
		e.Kind, e.Message = KindUnauthorized, fmt.Sprintf("%s rejected the token: it is invalid or expired; enter a new token", c.host)
	case status == http.StatusTooManyRequests:
		e.Kind, e.Message, e.RetryAfter = KindRateLimited, fmt.Sprintf("%s limits the number of requests; try again later", c.host), retryAfter(h)
	case status == http.StatusForbidden:
		e.Kind, e.Message = KindForbidden, fmt.Sprintf("%s refused the request: the token lacks a permission", c.host)
	case status == http.StatusNotFound:
		e.Kind, e.Message = KindNotFound, "not found"
	case status == http.StatusConflict:
		e.Kind, e.Message = KindConflict, "the repository changed in the meantime; reload and try again"
	case status == http.StatusUnprocessableEntity || status == http.StatusBadRequest:
		e.Kind, e.Message = KindInvalid, fmt.Sprintf("%s refused the request: %s", c.host, msg)
	case status >= 500:
		e.Kind, e.Message = KindOther, fmt.Sprintf("%s has a problem (HTTP %d); try again later", c.host, status)
	default:
		e.Kind, e.Message = KindOther, fmt.Sprintf("%s answered with HTTP %d", c.host, status)
	}
	return e
}

// maxMessageLength bounds the text of a provider in an error, in characters.
const maxMessageLength = 300

// providerMessage extracts the message of a JSON error body (both providers use "message"). Other
// bodies are not shown: the address may belong to something else than a Git provider.
func providerMessage(raw []byte) string {
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Message == "" {
		return "no message"
	}
	if r := []rune(body.Message); len(r) > maxMessageLength {
		return string(r[:maxMessageLength]) + "…"
	}
	return body.Message
}

// retryAfter reads Retry-After in seconds, or the reset time of GitHub's rate limit.
func retryAfter(h http.Header) time.Duration {
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if reset, err := strconv.ParseInt(h.Get("X-Ratelimit-Reset"), 10, 64); err == nil {
		if d := time.Until(time.Unix(reset, 0)); d > 0 {
			return d.Round(time.Second)
		}
	}
	return 0
}

// transportDetail describes a transport error without the request URL's query.
func transportDetail(err error) string {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err.Error()
	}
	return err.Error()
}

// withMessage replaces the message of an *Error of the given kind, keeping the rest.
func withMessage(err error, kind Kind, msg string) error {
	var e *Error
	if errors.As(err, &e) && e.Kind == kind {
		c := *e
		c.Message = msg
		return &c
	}
	return err
}
