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

// Package httpx holds the JSON helpers shared by the web UI's HTTP handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/alirionx/ide-workspaces/internal/limits"
)

// maxBodyBytes bounds every JSON request body.
const maxBodyBytes = 64 << 10

// ErrorResponse is the body of every API error. Code is a stable, machine-readable reason the SPA
// can act on (e.g. "password_change_required"); Error is the message for people (NF-10).
type ErrorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	// Details holds the original Kubernetes error behind a translated message; the SPA shows it
	// on demand.
	Details string `json:"details,omitempty"`
}

// Stable error codes.
const (
	CodeUnauthenticated        = "unauthenticated"
	CodeForbidden              = "forbidden"
	CodeCSRF                   = "csrf"
	CodePasswordChangeRequired = "password_change_required"
	CodeRateLimited            = "rate_limited"
	CodeInvalid                = "invalid"
	CodeConflict               = "conflict"
	CodeNotFound               = "not_found"
	CodeInternal               = "internal"
	// CodeLimitExceeded marks a change that exceeds the limits of the owner (FP9-F-09).
	CodeLimitExceeded = "limit_exceeded"
	// CodeUpstream marks a failure of a Git provider or registry the web UI called (FP11-F-09).
	CodeUpstream = "upstream"
)

// WriteJSON writes body as JSON with the status.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// WriteError writes an ErrorResponse.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	WriteJSON(w, status, ErrorResponse{Error: msg, Code: code})
}

// DecodeJSON reads a JSON request body into v; unknown fields and bodies over 64 KiB are errors.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return fmt.Errorf("the request body is too large")
		}
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}

// WriteKubeError translates an error of the Kubernetes API into a message for people, keeping the
// original as details (NF-10). what describes the failed action, e.g. "creating the user alice".
// Unexpected errors are logged and answered with 500.
func WriteKubeError(w http.ResponseWriter, log *slog.Logger, what string, err error) {
	resp := ErrorResponse{Details: err.Error()}
	status := http.StatusInternalServerError
	limit, quota := limits.FromQuota(err.Error())
	switch {
	case apierrors.IsNotFound(err):
		status, resp.Code, resp.Error = http.StatusNotFound, CodeNotFound, what+" failed: it does not exist (anymore)"
	case apierrors.IsAlreadyExists(err):
		status, resp.Code, resp.Error = http.StatusConflict, CodeConflict, what+" failed: the name is taken"
	case apierrors.IsConflict(err):
		status, resp.Code, resp.Error = http.StatusConflict, CodeConflict,
			what+" failed: someone else changed it meanwhile; reload and try again"
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		status, resp.Code, resp.Error = http.StatusBadRequest, CodeInvalid, what+" failed: "+invalidCauses(err)
	case apierrors.IsForbidden(err) && quota:
		// Two requests passed the check at the same time (FP9-F-11).
		status, resp.Code, resp.Error = http.StatusConflict, CodeLimitExceeded, limit
	case apierrors.IsForbidden(err):
		log.Error("The web UI lacks a permission", "action", what, "error", err)
		resp.Code, resp.Error = CodeInternal, what+" failed: the web UI lacks a permission; check its RBAC"
	default:
		log.Error("Kubernetes API error", "action", what, "error", err)
		resp.Code, resp.Error = CodeInternal, what+" failed; try again"
	}
	WriteJSON(w, status, resp)
}

// invalidCauses lists the validation messages of an Invalid error, e.g. from the CRD's CEL rules.
func invalidCauses(err error) string {
	var status apierrors.APIStatus
	if !errors.As(err, &status) || status.Status().Details == nil || len(status.Status().Details.Causes) == 0 {
		return "the values are not valid"
	}
	msgs := make([]string, 0, len(status.Status().Details.Causes))
	for _, c := range status.Status().Details.Causes {
		if c.Field != "" {
			msgs = append(msgs, c.Field+": "+c.Message)
		} else {
			msgs = append(msgs, c.Message)
		}
	}
	return strings.Join(msgs, "; ")
}
