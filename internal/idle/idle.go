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

// Package idle holds what operator and web UI share about the idle shutdown (FP-7, ADR-0025): the
// timeout that applies to a workspace, and how to ask code-server when it was last used.
package idle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// Bounds of a timeout in minutes, as in the CRDs (FP7-F-01).
const (
	MinMinutes = 5
	MaxMinutes = 7 * 24 * 60
)

// Timeout returns the timeout in minutes that applies to a workspace, 0 for none: the smaller of
// the workspace's own and the maximum of its template (FP7-F-03). tmpl is nil while the template
// is missing.
func Timeout(ws *idev1alpha1.Workspace, tmpl *idev1alpha1.WorkspaceTemplate) int32 {
	var own int32
	if ws.Spec.IdleTimeoutMinutes != nil {
		own = *ws.Spec.IdleTimeoutMinutes
	}
	limit := Maximum(tmpl)
	if own == 0 || (limit > 0 && limit < own) {
		return limit
	}
	return own
}

// Maximum returns the longest timeout a template allows, 0 for no maximum.
func Maximum(tmpl *idev1alpha1.WorkspaceTemplate) int32 {
	if tmpl == nil || tmpl.Spec.IdleTimeout == nil || tmpl.Spec.IdleTimeout.MaxMinutes == nil {
		return 0
	}
	return *tmpl.Spec.IdleTimeout.MaxMinutes
}

// HeartbeatInterval is how often code-server renews its last use while a connection is open: the
// real last use is up to this much later than the one it reports.
const HeartbeatInterval = time.Minute

const (
	healthPath   = "/healthz"
	probeTimeout = 3 * time.Second
	maxAnswer    = 4 << 10
)

// Prober asks the code-server of a workspace when it was last used (FP7-F-04). The answer comes
// from a pod the user controls, so it is read with care: no redirects, no proxy, a short timeout
// and a small size limit. Every request has a connection of its own that is closed again, because
// code-server counts any open connection as use.
type Prober struct {
	client *http.Client
	port   int
}

// NewProber returns a Prober for code-server's port.
func NewProber() *Prober {
	return newProber(naming.CodeServerPort)
}

func newProber(port int) *Prober {
	return &Prober{port: port, client: &http.Client{
		Timeout:       probeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxResponseHeaderBytes: maxAnswer},
	}}
}

// LastUse returns when the workspace at a pod's address was last used; the zero time means not yet
// since code-server started.
func (p *Prober) LastUse(ctx context.Context, podIP string) (time.Time, error) {
	if _, err := netip.ParseAddr(podIP); err != nil {
		return time.Time{}, fmt.Errorf("the pod's address %q is invalid", podIP)
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(podIP, strconv.Itoa(p.port)), Path: healthPath}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return time.Time{}, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
			return time.Time{}, fmt.Errorf("code-server did not answer within %s", p.client.Timeout)
		}
		// Without the URL, which only adds noise for the reader of the status.
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		return time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("code-server answered with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return time.Time{}, err
	}
	if len(body) > maxAnswer {
		return time.Time{}, errors.New("the answer of code-server is too long")
	}
	var answer struct {
		// Milliseconds since 1970, 0 before the first use.
		LastHeartbeat *int64 `json:"lastHeartbeat"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.LastHeartbeat == nil || *answer.LastHeartbeat < 0 {
		return time.Time{}, errors.New("the answer of code-server does not contain its last use")
	}
	if *answer.LastHeartbeat == 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(*answer.LastHeartbeat), nil
}
