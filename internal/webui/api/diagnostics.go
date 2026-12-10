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
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/httpx"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const kindWorkspace = "Workspace"

// Limits of the diagnostics (FP5-F-08).
const (
	maxEvents     = 50
	logTailLines  = 100
	logLimitBytes = 64 << 10
)

// EventResponse is a Kubernetes event of a workspace's resources.
type EventResponse struct {
	Type     string    `json:"type"`
	Reason   string    `json:"reason"`
	Message  string    `json:"message"`
	Object   string    `json:"object"`
	Count    int32     `json:"count"`
	LastSeen time.Time `json:"lastSeen"`
}

// LogResponse holds the last lines of a container's log, or why there are none.
type LogResponse struct {
	Pod       string `json:"pod"`
	Container string `json:"container"`
	Init      bool   `json:"init"`
	Log       string `json:"log"`
	Error     string `json:"error,omitempty"`
}

// DiagnosticsResponse is the answer of GET /api/workspaces/{name}/diagnostics (FP5-F-08).
type DiagnosticsResponse struct {
	Events []EventResponse `json:"events"`
	Logs   []LogResponse   `json:"logs"`
}

// eventMatcher picks the events of one workspace from the events of its namespace: the workspace,
// its home volume, its Deployment and that Deployment's ReplicaSets and pods. Kubernetes names
// these <deployment>-<hash> and <deployment>-<hash>-<suffix>, with a hash of 5 to 10 characters
// without dashes, so the patterns of "backend" do not match the resources of "backend-2".
type eventMatcher struct {
	workspace, pvc, deployment string
	replicaSet, pod            *regexp.Regexp
}

func newEventMatcher(workspace string) eventMatcher {
	deployment := naming.DeploymentName(workspace)
	return eventMatcher{
		workspace: workspace, pvc: naming.HomePVCName(workspace), deployment: deployment,
		replicaSet: regexp.MustCompile("^" + regexp.QuoteMeta(deployment) + "-[a-z0-9]{5,10}$"),
		pod:        regexp.MustCompile("^" + regexp.QuoteMeta(deployment) + "-[a-z0-9]{5,10}-[a-z0-9]{5}$"),
	}
}

func (m eventMatcher) matches(ref corev1.ObjectReference) bool {
	switch ref.Kind {
	case kindWorkspace:
		return ref.Name == m.workspace
	case "PersistentVolumeClaim":
		return ref.Name == m.pvc
	case "Deployment":
		return ref.Name == m.deployment
	case "ReplicaSet":
		return m.replicaSet.MatchString(ref.Name)
	case "Pod":
		return m.pod.MatchString(ref.Name)
	}
	return false
}

// lastSeen returns the latest time of an event; which fields are set depends on its reporter.
func lastSeen(e *corev1.Event) time.Time {
	t := e.CreationTimestamp.Time
	for _, c := range []time.Time{e.FirstTimestamp.Time, e.LastTimestamp.Time, e.EventTime.Time} {
		if c.After(t) {
			t = c
		}
	}
	if e.Series != nil && e.Series.LastObservedTime.After(t) {
		t = e.Series.LastObservedTime.Time
	}
	return t.UTC()
}

func (a *Workspaces) diagnostics(w http.ResponseWriter, r *http.Request) {
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	what := "reading the diagnostics of " + ws.Name
	events, err := a.store.NamespaceEvents(r.Context(), ws.Spec.Owner)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	m := newEventMatcher(ws.Name)
	resp := DiagnosticsResponse{Events: []EventResponse{}, Logs: []LogResponse{}}
	for i := range events {
		e := &events[i]
		if !m.matches(e.InvolvedObject) {
			continue
		}
		count := e.Count
		if e.Series != nil {
			count = e.Series.Count
		}
		resp.Events = append(resp.Events, EventResponse{
			Type: e.Type, Reason: e.Reason, Message: e.Message, Count: max(count, 1),
			Object: e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name, LastSeen: lastSeen(e),
		})
	}
	slices.SortFunc(resp.Events, func(x, y EventResponse) int { return y.LastSeen.Compare(x.LastSeen) })
	resp.Events = resp.Events[:min(len(resp.Events), maxEvents)]

	pods, err := a.store.WorkspacePods(r.Context(), ws.Spec.Owner, ws.Name)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	if len(pods) > 0 {
		// The newest pod: after a restart or an update the old one may still be terminating.
		pod := slices.MaxFunc(pods, func(x, y corev1.Pod) int {
			return x.CreationTimestamp.Compare(y.CreationTimestamp.Time)
		})
		resp.Logs = a.podLogs(r, &pod)
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// podLogs reads the last lines of the init containers (first clone, dotfiles, the Docker sidecar,
// FP12-F-06) and of code-server. A container that has not started has no log; the error says why,
// e.g. a failing image pull.
func (a *Workspaces) podLogs(r *http.Request, pod *corev1.Pod) []LogResponse {
	logs := make([]LogResponse, 0, len(pod.Spec.InitContainers)+len(pod.Spec.Containers))
	read := func(name string, init bool) {
		l := LogResponse{Pod: pod.Name, Container: name, Init: init}
		text, err := a.store.ContainerLog(r.Context(), pod, name, logTailLines, logLimitBytes)
		if err != nil {
			l.Error = err.Error()
		}
		l.Log = text
		logs = append(logs, l)
	}
	for _, c := range pod.Spec.InitContainers {
		read(c.Name, true)
	}
	for _, c := range pod.Spec.Containers {
		read(c.Name, false)
	}
	return logs
}

// YAMLDocument is one resource of the YAML view (FP5-F-11).
type YAMLDocument struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	YAML string `json:"yaml"`
}

// yaml returns the workspace, its home volume and its pods as YAML (FP5-F-11). Deployment,
// Service and HTTPRoute are left out: the web UI has no rights on them (ADR-0013).
func (a *Workspaces) yaml(w http.ResponseWriter, r *http.Request) {
	ws, ok := a.target(w, r)
	if !ok {
		return
	}
	what := "reading the resources of " + ws.Name
	wsYAML, err := manifestYAML(ws, true)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	docs := []YAMLDocument{{Kind: kindWorkspace, Name: ws.Name, YAML: wsYAML}}

	pvc, err := a.store.HomeVolume(r.Context(), ws.Spec.Owner, ws.Name)
	switch {
	case err == nil:
		pvc.APIVersion, pvc.Kind = "v1", "PersistentVolumeClaim"
		doc, err := objectYAML(pvc)
		if err != nil {
			httpx.WriteKubeError(w, a.log, what, err)
			return
		}
		docs = append(docs, YAMLDocument{Kind: pvc.Kind, Name: pvc.Name, YAML: doc})
	case !errors.Is(err, k8s.ErrNotFound):
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}

	pods, err := a.store.WorkspacePods(r.Context(), ws.Spec.Owner, ws.Name)
	if err != nil {
		httpx.WriteKubeError(w, a.log, what, err)
		return
	}
	for i := range pods {
		pod := &pods[i]
		pod.APIVersion, pod.Kind = "v1", "Pod"
		doc, err := objectYAML(pod)
		if err != nil {
			httpx.WriteKubeError(w, a.log, what, err)
			return
		}
		docs = append(docs, YAMLDocument{Kind: pod.Kind, Name: pod.Name, YAML: doc})
	}
	httpx.WriteJSON(w, http.StatusOK, docs)
}

// objectYAML renders an object without its managed fields, which only add noise.
func objectYAML(obj client.Object) (string, error) {
	obj.SetManagedFields(nil)
	data, err := yaml.Marshal(obj)
	return string(data), err
}

// manifestYAML renders a workspace. full renders the whole object with its status, otherwise only
// what a user changes, for previews and diffs (NF-09).
func manifestYAML(ws *idev1alpha1.Workspace, full bool) (string, error) {
	if full {
		c := ws.DeepCopy()
		c.APIVersion, c.Kind = idev1alpha1.GroupVersion.String(), kindWorkspace
		return objectYAML(c)
	}
	m := map[string]any{
		"apiVersion": idev1alpha1.GroupVersion.String(),
		"kind":       kindWorkspace,
		"metadata":   previewMetadata(ws),
		"spec":       ws.Spec,
	}
	data, err := yaml.Marshal(m)
	return string(data), err
}

func previewMetadata(ws *idev1alpha1.Workspace) map[string]any {
	md := map[string]any{"name": ws.Name, "namespace": ws.Namespace}
	if len(ws.Annotations) > 0 {
		md["annotations"] = ws.Annotations
	}
	return md
}
