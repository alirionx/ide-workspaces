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

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/platform"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
)

// LimitsValues are limits as the API shows them; a missing field is unlimited (FP9-F-01).
type LimitsValues struct {
	Workspaces *int32 `json:"workspaces,omitempty"`
	CPU        string `json:"cpu,omitempty"`
	Memory     string `json:"memory,omitempty"`
	Storage    string `json:"storage,omitempty"`
}

func limitsValues(l idev1alpha1.UserLimits) LimitsValues {
	text := func(q *resource.Quantity) string {
		if q == nil {
			return ""
		}
		return q.String()
	}
	return LimitsValues{Workspaces: l.Workspaces, CPU: text(l.CPU), Memory: text(l.Memory), Storage: text(l.Storage)}
}

// UsedValues is what a user uses of the limits: all workspaces, CPU and memory of the running ones,
// and the storage of all home volumes.
type UsedValues struct {
	Workspaces int32  `json:"workspaces"`
	CPU        string `json:"cpu"`
	Memory     string `json:"memory"`
	Storage    string `json:"storage"`
}

func usedValues(u limits.Usage) UsedValues {
	return UsedValues{Workspaces: u.Workspaces, CPU: u.CPU.String(), Memory: u.Memory.String(), Storage: u.Storage.String()}
}

// LimitsResponse answers GET /api/me/limits (FP9-F-12).
type LimitsResponse struct {
	Limits LimitsValues `json:"limits"`
	Used   UsedValues   `json:"used"`
	// RetainedStorage is the part of the used storage in retained volumes.
	RetainedStorage string `json:"retainedStorage"`
}

// limits returns the owner's limits and use.
func (a *Workspaces) limits(w http.ResponseWriter, r *http.Request) {
	user := owner(r)
	what := "reading the limits of " + user
	l, err := a.store.UserLimits(r.Context(), user)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	used, err := a.store.Usage(r.Context(), user)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, LimitsResponse{
		Limits: limitsValues(l), Used: usedValues(used), RetainedStorage: used.Retained.String(),
	})
}

// limitError refuses a write that exceeds the owner's limits with 409 and its own code (FP9-F-09).
type limitError struct{ msg string }

func (e limitError) Error() string { return e.msg }

// checkUserLimits refuses a workspace that would exceed the limits of its owner (FP9-F-09). before
// is nil for a new workspace; restart asks for a new pod without another change. Stopping and
// changes that touch no limit always pass (FP9-F-10).
func (a *Workspaces) checkUserLimits(ctx context.Context, before, after *idev1alpha1.Workspace, restart bool) error {
	var kinds []limits.Kind
	if before == nil {
		kinds = []limits.Kind{limits.Workspaces, limits.CPU, limits.Memory, limits.Storage}
	} else {
		if after.Spec.Running && (restart || !before.Spec.Running || newPod(&before.Spec, &after.Spec)) {
			kinds = append(kinds, limits.CPU, limits.Memory)
		}
		if after.Spec.Storage.Cmp(before.Spec.Storage) > 0 {
			kinds = append(kinds, limits.Storage)
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	l, err := a.store.UserLimits(ctx, after.Spec.Owner)
	if err != nil || limits.None(l) {
		return err
	}
	workspaces, err := a.store.ListWorkspaces(ctx, after.Spec.Owner)
	if err != nil {
		return err
	}
	var volumes []corev1.PersistentVolumeClaim
	if l.Storage != nil {
		if volumes, err = a.store.HomeVolumes(ctx, after.Spec.Owner); err != nil {
			return err
		}
	}
	others := make([]idev1alpha1.Workspace, 0, len(workspaces)+1)
	for i := range workspaces {
		if workspaces[i].Name != after.Name {
			others = append(others, workspaces[i])
		}
	}
	without := limits.Use(others, volumes)
	if exceeded := limits.Check(l, without, limits.Use(append(others, *after), volumes), kinds...); len(exceeded) > 0 {
		return limitError{msg: limits.Message(exceeded)}
	}
	return nil
}

// newPod reports whether a change of the spec replaces the pod of a running workspace. Fields that
// never reach the pod are left out; an unknown new field counts as one that does.
func newPod(before, after *idev1alpha1.WorkspaceSpec) bool {
	x, y := before.DeepCopy(), after.DeepCopy()
	for _, s := range []*idev1alpha1.WorkspaceSpec{x, y} {
		s.Template, s.Storage, s.IdleTimeoutMinutes, s.BackupSchedule = "", resource.Quantity{}, nil, nil
	}
	return !equality.Semantic.DeepEqual(x, y)
}

// jsonNull is the JSON value that resets a field.
const jsonNull = "null"

// optional is a field of a PATCH body: left out, null, or a value.
type optional json.RawMessage

func (o *optional) UnmarshalJSON(b []byte) error {
	*o = append((*o)[:0], b...)
	return nil
}

// MarshalJSON writes the value back; an empty field is left out through omitempty.
func (o optional) MarshalJSON() ([]byte, error) { return json.RawMessage(o).MarshalJSON() }

// decode reads the value into v and reports whether there is one; null gives false.
func (o optional) decode(v any) (bool, error) {
	if string(o) == jsonNull {
		return false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(o))
	dec.DisallowUnknownFields()
	return true, dec.Decode(v)
}

// limits reads limits of a request, nil for null (FP9-F-01).
func (o optional) limits() (*idev1alpha1.UserLimits, error) {
	l := &idev1alpha1.UserLimits{}
	ok, err := o.decode(l)
	if err != nil {
		return nil, errors.New(`limits need "workspaces" as a number and "cpu", "memory" and "storage" as quantities, e.g. "8", "16Gi"`)
	}
	if !ok {
		return nil, nil
	}
	return l, platform.CheckLimits(*l)
}

// jsonText is the text of a value in the audit log; values of settings hold no secrets.
func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
