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

package controller

import (
	"context"
	"fmt"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
)

func dockerSpec(cpu string) *idev1alpha1.DockerSpec {
	return &idev1alpha1.DockerSpec{CPU: resource.MustParse(cpu), Memory: resource.MustParse("2Gi")}
}

// waitEnforce waits until the namespace enforces the Pod Security level.
func waitEnforce(t *testing.T, namespace, level string) {
	t.Helper()
	eventually(t, "namespace enforces "+level, func() error {
		ns := &corev1.Namespace{}
		if err := get(ns, "", namespace); err != nil {
			return err
		}
		if got := builder.PodSecurityEnforced(ns.Labels); got != level {
			return fmt.Errorf("enforce = %q", got)
		}
		for _, mode := range []string{"warn", "audit"} {
			if got := ns.Labels["pod-security.kubernetes.io/"+mode]; got != builder.PodSecurityRestricted {
				return fmt.Errorf("%s = %q, want restricted", mode, got)
			}
		}
		return nil
	})
}

// dockerSidecar returns the Docker sidecar of the workspace's Deployment, or nil.
func dockerSidecar(d *appsv1.Deployment) *corev1.Container {
	for i := range d.Spec.Template.Spec.InitContainers {
		if d.Spec.Template.Spec.InitContainers[i].Name == builder.DockerContainerName {
			return &d.Spec.Template.Spec.InitContainers[i]
		}
	}
	return nil
}

// TestDockerNamespace_FP12_F_03 covers the dynamic Pod Security level: the namespace enforces
// privileged while a workspace of the user has Docker, restricted again once none has, and the
// Deployment carries the sidecar only with Docker (FP12-F-03, ADR-0020).
func TestDockerNamespace_FP12_F_03(t *testing.T) {
	requireEnvtest(t)
	createUser(t, "docky")
	waitEnforce(t, "ws-docky", builder.PodSecurityRestricted)

	tmpl := newTemplate("docky-tmpl", "img:1")
	tmpl.Spec.Docker = dockerSpec("2")
	create(t, tmpl)
	ws := newWorkspace("docky", "containers", "docky-tmpl")
	ws.Spec.Docker = dockerSpec("2")
	create(t, ws)

	waitEnforce(t, "ws-docky", builder.PodSecurityPrivileged)
	var d *appsv1.Deployment
	eventually(t, "Deployment with the Docker sidecar", func() error {
		var err error
		if d, err = deploymentOf(ws); err != nil {
			return err
		}
		if dockerSidecar(d) == nil {
			return fmt.Errorf("no sidecar in %v", d.Spec.Template.Spec.InitContainers)
		}
		return nil
	})
	if got := dockerSidecar(d).Image; got != testDockerImage {
		t.Errorf("sidecar image = %q, want %q", got, testDockerImage)
	}
	if hu := d.Spec.Template.Spec.HostUsers; hu == nil || *hu {
		t.Errorf("hostUsers = %v, want false", hu)
	}
	getWorkspace(t, ws)
	if ws.Status.UpdateAvailable {
		t.Error("updateAvailable is true although template and workspace match")
	}

	// The template's Docker settings change: the workspace keeps its own until it is updated.
	update(t, tmpl, func() { tmpl.Spec.Docker = dockerSpec("3") })
	eventually(t, "updateAvailable", func() error {
		if err := get(ws, ws.Namespace, ws.Name); err != nil {
			return err
		}
		if !ws.Status.UpdateAvailable {
			return fmt.Errorf("updateAvailable is false")
		}
		return nil
	})

	// Without Docker the namespace goes back to restricted and the sidecar is gone.
	update(t, ws, func() { ws.Spec.Docker = nil })
	waitEnforce(t, "ws-docky", builder.PodSecurityRestricted)
	eventually(t, "Deployment without the sidecar", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		if dockerSidecar(d) != nil || d.Spec.Template.Spec.HostUsers != nil {
			return fmt.Errorf("sidecar or hostUsers still set")
		}
		return nil
	})
}

// TestPodCreationFailed_FP12_F_03 shows a refused pod, e.g. by Pod Security admission, as a
// failed workspace with the ReplicaSet's message (ADR-0018).
func TestPodCreationFailed_FP12_F_03(t *testing.T) {
	requireEnvtest(t)
	createUser(t, "refused")
	ws := newWorkspace("refused", "plain", "none")
	create(t, ws)
	waitReplicas(t, ws, 1)
	const message = `pods "plain-abc" is forbidden: violates PodSecurity "restricted:latest"`
	eventually(t, "Deployment status", func() error {
		d, err := deploymentOf(ws)
		if err != nil {
			return err
		}
		d.Status = appsv1.DeploymentStatus{
			ObservedGeneration: d.Generation,
			Conditions: []appsv1.DeploymentCondition{{
				Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue,
				Reason: "FailedCreate", Message: message,
			}},
		}
		return k8s.Status().Update(context.Background(), d)
	})
	waitCondition(t, ws, idev1alpha1.ConditionPodReady, metav1.ConditionFalse, idev1alpha1.ReasonPodCreationFailed)
	waitPhase(t, ws, idev1alpha1.PhaseFailed)
	if c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionPodReady); !strings.Contains(c.Message, "PodSecurity") {
		t.Errorf("PodReady message %q lacks the ReplicaSet's message", c.Message)
	}
}

// TestDockerReady_FP12_F_03 covers the gate before the Deployment of a workspace with Docker.
func TestDockerReady_FP12_F_03(t *testing.T) {
	privileged := map[string]string{"pod-security.kubernetes.io/enforce": builder.PodSecurityPrivileged}
	restricted := map[string]string{"pod-security.kubernetes.io/enforce": builder.PodSecurityRestricted}
	tests := []struct {
		name       string
		docker     *idev1alpha1.DockerSpec
		image      string
		tun        corev1.ResourceName
		labels     map[string]string
		want       bool
		wantPhase  idev1alpha1.WorkspacePhase
		wantReason string
	}{
		{name: "without Docker", image: "", labels: restricted, want: true},
		{name: "ready", docker: dockerSpec("1"), image: "dockerd:1", tun: testTunResource, labels: privileged, want: true},
		{name: "no sidecar image", docker: dockerSpec("1"), tun: testTunResource, labels: privileged,
			wantPhase: idev1alpha1.PhaseFailed, wantReason: idev1alpha1.ReasonDockerUnavailable},
		{name: "no tun resource", docker: dockerSpec("1"), image: "dockerd:1", labels: privileged,
			wantPhase: idev1alpha1.PhaseFailed, wantReason: idev1alpha1.ReasonDockerUnavailable},
		{name: "namespace still restricted", docker: dockerSpec("1"), image: "dockerd:1", tun: testTunResource, labels: restricted,
			wantPhase: idev1alpha1.PhasePending, wantReason: idev1alpha1.ReasonWaitingForPodSecurity},
		{name: "namespace without label", docker: dockerSpec("1"), image: "dockerd:1", tun: testTunResource,
			wantPhase: idev1alpha1.PhasePending, wantReason: idev1alpha1.ReasonWaitingForPodSecurity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &WorkspaceReconciler{DockerImage: tt.image, TunResource: tt.tun, Recorder: events.NewFakeRecorder(10)}
			ws := newWorkspace("alice", "w", "t")
			ws.Spec.Docker = tt.docker
			ns := &corev1.Namespace{Name: "ws-alice", Labels: tt.labels}
			if got := r.dockerReady(ws, ns); got != tt.want {
				t.Fatalf("dockerReady = %v, want %v", got, tt.want)
			}
			if tt.want {
				return
			}
			if ws.Status.Phase != tt.wantPhase {
				t.Errorf("phase = %q, want %q", ws.Status.Phase, tt.wantPhase)
			}
			c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionPodReady)
			if c == nil || c.Reason != tt.wantReason {
				t.Errorf("PodReady = %+v, want reason %s", c, tt.wantReason)
			}
		})
	}
}

// TestUnschedulable_FP12_F_03 shows the scheduler's message while no node can take the pod, and
// points to the device plugin when the /dev/net/tun resource is missing (ADR-0020).
func TestUnschedulable_FP12_F_03(t *testing.T) {
	pending := func(message string) []corev1.Pod {
		return []corev1.Pod{{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse,
			Reason: corev1.PodReasonUnschedulable, Message: message,
		}}}}}
	}
	noTun := "0/2 nodes are available: 2 Insufficient devic.es/tun."
	tests := []struct {
		name      string
		docker    bool
		pods      []corev1.Pod
		inMessage []string
		noMessage string
	}{
		{name: "scheduled", docker: true, pods: []corev1.Pod{{}},
			inMessage: []string{"the workspace is starting"}, noMessage: "waiting for a node"},
		{name: "too little CPU", pods: pending("0/2 nodes are available: 2 Insufficient cpu."),
			inMessage: []string{"waiting for a node", "Insufficient cpu"}, noMessage: "device plugin"},
		{name: "no tun device", docker: true, pods: pending(noTun),
			inMessage: []string{"waiting for a node", "Insufficient devic.es/tun", "device plugin", "tunDevicePlugin.enabled"}},
		{name: "tun named without Docker", pods: pending(noTun),
			inMessage: []string{"waiting for a node"}, noMessage: "device plugin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &WorkspaceReconciler{TunResource: testTunResource}
			ws := newWorkspace("alice", "w", "t")
			if tt.docker {
				ws.Spec.Docker = dockerSpec("1")
			}
			deploy := &appsv1.Deployment{Status: appsv1.DeploymentStatus{ObservedGeneration: 1}}
			r.deriveStatus(ws, 1, deploy, tt.pods)
			if ws.Status.Phase != idev1alpha1.PhaseStarting {
				t.Errorf("phase = %q, want %q", ws.Status.Phase, idev1alpha1.PhaseStarting)
			}
			c := meta.FindStatusCondition(ws.Status.Conditions, idev1alpha1.ConditionPodReady)
			if c == nil || c.Reason != idev1alpha1.ReasonPodStarting {
				t.Fatalf("PodReady = %+v, want reason %s", c, idev1alpha1.ReasonPodStarting)
			}
			for _, want := range tt.inMessage {
				if !strings.Contains(c.Message, want) {
					t.Errorf("message %q lacks %q", c.Message, want)
				}
			}
			if tt.noMessage != "" && strings.Contains(c.Message, tt.noMessage) {
				t.Errorf("message %q contains %q", c.Message, tt.noMessage)
			}
		})
	}
}
