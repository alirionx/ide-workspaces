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

// Package limits holds what operator and web UI share about the limits per user (FP-9, ADR-0026):
// which limits apply, what a user uses, and how a refusal reads.
package limits

import (
	"fmt"
	"regexp"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// CountWorkspaces is the ResourceQuota key for the number of workspaces.
const CountWorkspaces corev1.ResourceName = "count/workspaces.ide.appscape.xyz"

// For returns the limits that apply to a user: the own ones as a whole, otherwise the default
// (FP9-F-02). user is nil while the user is missing.
func For(user *idev1alpha1.WorkspaceUser, def idev1alpha1.UserLimits) idev1alpha1.UserLimits {
	if user != nil && user.Spec.Limits != nil {
		return *user.Spec.Limits.DeepCopy()
	}
	return *def.DeepCopy()
}

// None reports whether nothing is limited.
func None(l idev1alpha1.UserLimits) bool {
	return l == (idev1alpha1.UserLimits{})
}

// Usage is what a user uses of the limits.
type Usage struct {
	// Workspaces counts all workspaces, also stopped ones.
	Workspaces int32
	// CPU and Memory are the totals of the running workspaces.
	CPU, Memory resource.Quantity
	// Storage is the total of all home volumes, Retained the part of retained ones.
	Storage, Retained resource.Quantity
}

// WorkspaceResources returns the CPU and memory of a workspace's pod: its own and those of the
// Docker sidecar. A test compares it with the pod of the builder (FP9-F-08).
func WorkspaceResources(spec *idev1alpha1.WorkspaceSpec) (cpu, memory resource.Quantity) {
	cpu, memory = spec.Resources.CPU.DeepCopy(), spec.Resources.Memory.DeepCopy()
	if spec.Docker != nil {
		cpu.Add(spec.Docker.CPU)
		memory.Add(spec.Docker.Memory)
	}
	return cpu, memory
}

// Use adds up a user's workspaces and home volumes. A workspace without a volume counts with the
// size it asks for, and a retained volume that a workspace takes over counts once.
func Use(workspaces []idev1alpha1.Workspace, volumes []corev1.PersistentVolumeClaim) Usage {
	var u Usage
	sizes := map[string]resource.Quantity{}
	kept := map[string]bool{}
	for i := range volumes {
		v := &volumes[i]
		sizes[v.Name] = v.Spec.Resources.Requests[corev1.ResourceStorage]
		kept[v.Name] = v.Labels[naming.LabelRetained] == "true"
	}
	for i := range workspaces {
		ws := &workspaces[i]
		u.Workspaces++
		if ws.Spec.Running && ws.DeletionTimestamp == nil {
			cpu, memory := WorkspaceResources(&ws.Spec)
			u.CPU.Add(cpu)
			u.Memory.Add(memory)
		}
		name := naming.HomePVCName(ws.Name)
		if size, ok := sizes[name]; !ok || size.Cmp(ws.Spec.Storage) < 0 {
			sizes[name] = ws.Spec.Storage
		}
		kept[name] = false
	}
	for name, size := range sizes {
		u.Storage.Add(size)
		if kept[name] {
			u.Retained.Add(size)
		}
	}
	return u
}

// Kind is one of the limits.
type Kind string

// The limits.
const (
	Workspaces Kind = "workspaces"
	CPU        Kind = "cpu"
	Memory     Kind = "memory"
	Storage    Kind = "storage"
)

// Exceeded is one limit that a change would exceed.
type Exceeded struct {
	Kind Kind
	// Limit, Used and Needed are the limit, what is in use besides the change, and what the
	// change needs.
	Limit, Used, Needed string
	// Retained is the part of the used storage in retained volumes, empty for none.
	Retained string
}

// Check returns the limits among kinds that after exceeds. before is the use without the workspace
// in question, so the difference is what the workspace needs.
func Check(l idev1alpha1.UserLimits, before, after Usage, kinds ...Kind) []Exceeded {
	var out []Exceeded
	quantity := func(kind Kind, limit *resource.Quantity, b, a resource.Quantity, retained string) {
		if limit == nil || a.Cmp(*limit) <= 0 {
			return
		}
		need := a.DeepCopy()
		need.Sub(b)
		out = append(out, Exceeded{Kind: kind, Limit: limit.String(), Used: b.String(), Needed: need.String(), Retained: retained})
	}
	for _, kind := range kinds {
		switch kind {
		case Workspaces:
			if l.Workspaces != nil && after.Workspaces > *l.Workspaces {
				out = append(out, Exceeded{Kind: kind, Limit: fmt.Sprint(*l.Workspaces),
					Used: fmt.Sprint(before.Workspaces), Needed: fmt.Sprint(after.Workspaces - before.Workspaces)})
			}
		case CPU:
			quantity(kind, l.CPU, before.CPU, after.CPU, "")
		case Memory:
			quantity(kind, l.Memory, before.Memory, after.Memory, "")
		case Storage:
			retained := ""
			if !before.Retained.IsZero() {
				retained = before.Retained.String()
			}
			quantity(kind, l.Storage, before.Storage, after.Storage, retained)
		}
	}
	return out
}

// Message explains the exceeded limits and what helps, for users and admins alike.
func Message(exceeded []Exceeded) string {
	msgs := make([]string, 0, len(exceeded))
	running, others := false, false
	for _, e := range exceeded {
		switch e.Kind {
		case Workspaces:
			msgs = append(msgs, fmt.Sprintf("the limit of %s workspaces is reached; delete a workspace first", e.Limit))
		case CPU, Memory:
			name := "CPU"
			if e.Kind == Memory {
				name = "memory"
			}
			msgs = append(msgs, fmt.Sprintf("the %s limit is %s, running workspaces use %s, and %s more is needed",
				name, e.Limit, e.Used, e.Needed))
			running = true
			others = others || e.Used != "0"
		case Storage:
			m := fmt.Sprintf("the storage limit is %s, home volumes use %s", e.Limit, e.Used)
			if e.Retained != "" {
				m += fmt.Sprintf(" (%s of it retained volumes)", e.Retained)
			}
			msgs = append(msgs, m+fmt.Sprintf(", and %s more is needed; delete a retained volume or a workspace with its data first", e.Needed))
		}
	}
	text := strings.Join(msgs, "; ")
	switch {
	case others:
		text += "; stop another workspace or choose less"
	case running:
		text += "; choose less"
	}
	return text + ". An admin can raise the limit"
}

var quotaRE = regexp.MustCompile(`exceeded quota: [^,]+, requested: (.+), used: (.+), limited: ([^:]+)$`)

// FromQuota translates Kubernetes' refusal of an object ("exceeded quota: …") into the same words;
// false when message is no such refusal or names other resources.
func FromQuota(message string) (string, bool) {
	m := quotaRE.FindStringSubmatch(strings.TrimSpace(message))
	if m == nil {
		return "", false
	}
	needed, used := quotaValues(m[1]), quotaValues(m[2])
	var out []Exceeded
	for _, r := range []struct {
		name corev1.ResourceName
		kind Kind
	}{
		{CountWorkspaces, Workspaces}, {corev1.ResourceRequestsCPU, CPU},
		{corev1.ResourceRequestsMemory, Memory}, {corev1.ResourceRequestsStorage, Storage},
	} {
		if limit, ok := quotaValues(m[3])[string(r.name)]; ok {
			out = append(out, Exceeded{Kind: r.kind, Limit: limit, Used: used[string(r.name)], Needed: needed[string(r.name)]})
		}
	}
	if len(out) == 0 {
		return "", false
	}
	return Message(out), true
}

// quotaValues parses "requests.cpu=2,requests.memory=4Gi".
func quotaValues(list string) map[string]string {
	out := map[string]string{}
	for item := range strings.SplitSeq(list, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(item), "="); ok {
			out[k] = v
		}
	}
	return out
}
