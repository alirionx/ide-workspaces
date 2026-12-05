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

package httpx

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func TestWriteKubeError_NF_10(t *testing.T) {
	gr := schema.GroupResource{Group: "ide.appscape.xyz", Resource: "workspaceusers"}
	invalid := apierrors.NewInvalid(schema.GroupKind{Group: gr.Group, Kind: "WorkspaceUser"}, "alice", field.ErrorList{
		field.Invalid(field.NewPath("spec", "email"), "x", "must be an email address"),
	})
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{name: "not found", err: apierrors.NewNotFound(gr, "alice"), wantStatus: http.StatusNotFound, wantCode: CodeNotFound,
			wantMsg: "does not exist"},
		{name: "already exists", err: apierrors.NewAlreadyExists(gr, "alice"), wantStatus: http.StatusConflict,
			wantCode: CodeConflict, wantMsg: "name is taken"},
		{name: "conflict", err: apierrors.NewConflict(gr, "alice", errors.New("modified")), wantStatus: http.StatusConflict,
			wantCode: CodeConflict, wantMsg: "reload"},
		{name: "invalid", err: invalid, wantStatus: http.StatusBadRequest, wantCode: CodeInvalid,
			wantMsg: "spec.email: Invalid value: \"x\": must be an email address"},
		{name: "forbidden", err: apierrors.NewForbidden(gr, "alice", errors.New("rbac")), wantStatus: http.StatusInternalServerError,
			wantCode: CodeInternal, wantMsg: "lacks a permission"},
		{name: "other", err: errors.New("connection refused"), wantStatus: http.StatusInternalServerError, wantCode: CodeInternal,
			wantMsg: "try again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteKubeError(rec, slog.New(slog.DiscardHandler), "creating the user alice", tt.err)
			var got ErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tt.wantStatus || got.Code != tt.wantCode || !strings.Contains(got.Error, tt.wantMsg) ||
				!strings.HasPrefix(got.Error, "creating the user alice failed") || got.Details != tt.err.Error() {
				t.Errorf("= %d %+v", rec.Code, got)
			}
		})
	}
}
