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
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func waiting(name, reason, message string) corev1.ContainerStatus {
	return corev1.ContainerStatus{
		Name: name, Image: "ubuntu:resolute",
		State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}},
	}
}

func crashed(name string, terminated corev1.ContainerStateTerminated) corev1.ContainerStatus {
	s := waiting(name, "CrashLoopBackOff", "back-off 10s restarting failed container")
	s.LastTerminationState.Terminated = &terminated
	return s
}

// TestPodFailure_FP2_F_09 covers which container states fail a workspace at once (ADR-0018).
func TestPodFailure_FP2_F_09(t *testing.T) {
	startError := corev1.ContainerStateTerminated{
		ExitCode: 128, Reason: "StartError",
		Message: `exec: "code-server": executable file not found in $PATH`,
	}
	tests := []struct {
		name       string
		pod        corev1.Pod
		reason     string // empty: no failure
		inMessage  []string
		notMessage string
	}{
		{name: "no pods yet"},
		{
			name: "creating the container",
			pod:  corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{waiting("ide", "ContainerCreating", "")}}},
		},
		{
			name: "a first pull error may pass",
			pod:  corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{waiting("ide", "ErrImagePull", "rpc error")}}},
		},
		{
			name: "running",
			pod: corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name: "ide", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}}}},
		},
		{
			name:      "image without code-server",
			pod:       corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{crashed("ide", startError)}}},
			reason:    idev1alpha1.ReasonContainerFailing,
			inMessage: []string{"container ide keeps failing", "code-server", "devbox-base"},
		},
		{
			name: "exit code without message",
			pod: corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				crashed("ide", corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}),
			}}},
			reason:    idev1alpha1.ReasonContainerFailing,
			inMessage: []string{"exited with code 1 (Error)"},
		},
		{
			name: "init container without the image hint",
			pod: corev1.Pod{Status: corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{
				crashed("git-clone", corev1.ContainerStateTerminated{ExitCode: 2, Reason: "Error"}),
			}}},
			reason:     idev1alpha1.ReasonContainerFailing,
			inMessage:  []string{"container git-clone keeps failing"},
			notMessage: "devbox-base",
		},
		{
			name: "pull back-off",
			pod: corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				waiting("ide", "ImagePullBackOff", `Back-off pulling image "ubuntu:resolute": not found`),
			}}},
			reason:    idev1alpha1.ReasonImagePullFailed,
			inMessage: []string{"image ubuntu:resolute cannot be pulled", "not found"},
		},
		{
			name:      "invalid reference",
			pod:       corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{waiting("ide", "InvalidImageName", "")}}},
			reason:    idev1alpha1.ReasonImagePullFailed,
			inMessage: []string{"InvalidImageName"},
		},
		{
			name: "configuration error",
			pod: corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				waiting("ide", "CreateContainerConfigError", "secret not found"),
			}}},
			reason:    idev1alpha1.ReasonContainerFailing,
			inMessage: []string{"cannot be created", "secret not found"},
		},
		{
			name: "a pod being replaced is ignored",
			pod: corev1.Pod{
				DeletionTimestamp: &metav1.Time{},
				Status:            corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{crashed("ide", startError)}},
			},
		},
		{
			name: "long messages are cut",
			pod: corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				waiting("ide", "ImagePullBackOff", strings.Repeat("x", 1000)),
			}}},
			reason:     idev1alpha1.ReasonImagePullFailed,
			inMessage:  []string{"…"},
			notMessage: strings.Repeat("x", maxDetail+1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var pods []corev1.Pod
			if tt.name != "no pods yet" {
				pods = []corev1.Pod{tt.pod}
			}
			f := podFailure(pods)
			if tt.reason == "" {
				if f != nil {
					t.Fatalf("failure %+v, want none", *f)
				}
				return
			}
			if f == nil {
				t.Fatalf("no failure, want %s", tt.reason)
			}
			if f.reason != tt.reason {
				t.Errorf("reason %s, want %s", f.reason, tt.reason)
			}
			for _, want := range tt.inMessage {
				if !strings.Contains(f.message, want) {
					t.Errorf("message %q lacks %q", f.message, want)
				}
			}
			if tt.notMessage != "" && strings.Contains(f.message, tt.notMessage) {
				t.Errorf("message %q contains %q", f.message, tt.notMessage)
			}
		})
	}
}
