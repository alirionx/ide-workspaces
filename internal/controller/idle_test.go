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
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/idle"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// testIdleInterval is the time between two checks of the test operator, in real time.
const testIdleInterval = 100 * time.Millisecond

// idleClock is the time of the test operator's idle controller; every test uses its own pod
// address, but all share the clock, so they do not run in parallel.
var idleClock = &fakeClock{t: fixedNow}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeActivity answers in place of code-server, by the pod's address.
type fakeActivity struct {
	mu     sync.Mutex
	answer map[string]func() (time.Time, error)
	calls  map[string]int
}

var idleActivity = &fakeActivity{answer: map[string]func() (time.Time, error){}, calls: map[string]int{}}

func (f *fakeActivity) LastUse(_ context.Context, podIP string) (time.Time, error) {
	f.mu.Lock()
	f.calls[podIP]++
	answer := f.answer[podIP]
	f.mu.Unlock()
	if answer == nil {
		return time.Time{}, errors.New("no answer")
	}
	return answer()
}

func (f *fakeActivity) set(podIP string, answer func() (time.Time, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer[podIP] = answer
}

func (f *fakeActivity) count(podIP string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[podIP]
}

func usedAt(t time.Time) func() (time.Time, error) {
	return func() (time.Time, error) { return t, nil }
}

// inUse is an open tab: code-server reports the current time.
func inUse() (time.Time, error) { return idleClock.now(), nil }

// idleWorkspace is a running workspace with a pod; envtest has no kubelet, so the test writes the
// status of pod and Deployment.
type idleWorkspace struct {
	t  *testing.T
	ws *idev1alpha1.Workspace
	ip string
}

func newIdleWorkspace(t *testing.T, user, ip string, timeout *int32, tmpl *idev1alpha1.WorkspaceTemplate) *idleWorkspace {
	t.Helper()
	createUser(t, user)
	template := "none"
	if tmpl != nil {
		create(t, tmpl)
		template = tmpl.Name
	}
	w := &idleWorkspace{t: t, ip: ip, ws: newWorkspace(user, "dev", template)}
	w.ws.Spec.IdleTimeoutMinutes = timeout
	create(t, w.ws)
	w.run()
	return w
}

// run writes a running pod and a ready Deployment, and waits for the phase Running.
func (w *idleWorkspace) run() {
	w.t.Helper()
	ctx := context.Background()
	pod := &corev1.Pod{
		GenerateName: "ws-dev-", Namespace: w.ws.Namespace,
		Labels: naming.WorkspaceLabels(w.ws.Spec.Owner, w.ws.Name),
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: builder.ContainerName, Image: "devbox:test",
			Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}},
			SecurityContext: &corev1.SecurityContext{
				AllowPrivilegeEscalation: new(false), RunAsNonRoot: new(true), RunAsUser: new(int64(1000)),
				Capabilities:   &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
		}}},
	}
	create(w.t, pod)
	pod.Status = corev1.PodStatus{
		Phase: corev1.PodRunning, PodIP: w.ip, PodIPs: []corev1.PodIP{{IP: w.ip}},
		ContainerStatuses: []corev1.ContainerStatus{{
			Name: builder.ContainerName, Ready: true, Image: "devbox:test", ImageID: "x",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Time{Time: idleClock.now()}}},
		}},
	}
	if err := k8s.Status().Update(ctx, pod); err != nil {
		w.t.Fatal(err)
	}
	markDeploymentReady(w.t, w.ws, 1)
	w.waitFor("phase Running", func(ws *idev1alpha1.Workspace) error {
		if ws.Status.Phase != idev1alpha1.PhaseRunning {
			return fmt.Errorf("phase is %s", ws.Status.Phase)
		}
		return nil
	})
}

func (w *idleWorkspace) waitFor(what string, check func(*idev1alpha1.Workspace) error) {
	w.t.Helper()
	eventually(w.t, what, func() error {
		if err := get(w.ws, w.ws.Namespace, w.ws.Name); err != nil {
			return err
		}
		return check(w.ws)
	})
}

// waitStopped waits until the operator stopped the workspace and said so.
func (w *idleWorkspace) waitStopped(timeout int32) {
	w.t.Helper()
	w.waitFor("idle stop", func(ws *idev1alpha1.Workspace) error {
		if idle := ws.Status.Idle; ws.Spec.Running || idle == nil || idle.StoppedAt == nil || idle.TimeoutMinutes != timeout {
			return fmt.Errorf("running %v, idle %+v", ws.Spec.Running, idle)
		}
		return nil
	})
}

// waitCounting waits until the operator counts with this timeout.
func (w *idleWorkspace) waitCounting(timeout int32) {
	w.t.Helper()
	w.waitFor("status.idle", func(ws *idev1alpha1.Workspace) error {
		if idle := ws.Status.Idle; idle == nil || idle.TimeoutMinutes != timeout || idle.StoppedAt != nil {
			return fmt.Errorf("idle is %+v", idle)
		}
		return nil
	})
}

// staysRunning waits for two more checks, which see the current clock, and expects no stop.
func (w *idleWorkspace) staysRunning(why string) {
	w.t.Helper()
	before := idleActivity.count(w.ip)
	eventually(w.t, "two more checks", func() error {
		if n := idleActivity.count(w.ip) - before; n < 3 {
			return fmt.Errorf("%d checks", n)
		}
		return nil
	})
	if err := get(w.ws, w.ws.Namespace, w.ws.Name); err != nil {
		w.t.Fatal(err)
	}
	if !w.ws.Spec.Running {
		w.t.Fatalf("%s: the workspace was stopped, idle %+v", why, w.ws.Status.Idle)
	}
}

func (w *idleWorkspace) update(change func(*idev1alpha1.Workspace)) {
	w.t.Helper()
	eventually(w.t, "update", func() error {
		if err := get(w.ws, w.ws.Namespace, w.ws.Name); err != nil {
			return err
		}
		change(w.ws)
		return k8s.Update(context.Background(), w.ws)
	})
}

// TestIdleStop_FP7_F_06 follows a workspace from an open tab to the stop and the next start.
func TestIdleStop_FP7_F_06(t *testing.T) {
	requireEnvtest(t)
	idleActivity.set("10.9.0.1", inUse)
	w := newIdleWorkspace(t, "idlestop", "10.9.0.1", ptr.To[int32](60), nil)
	w.waitCounting(60)

	idleClock.advance(3 * time.Hour)
	w.staysRunning("an open tab")
	w.waitFor("a moved lastActivity", func(ws *idev1alpha1.Workspace) error {
		if !ws.Status.Idle.LastActivity.Time.Equal(idleClock.now()) {
			return fmt.Errorf("lastActivity is %v, now %v", ws.Status.Idle.LastActivity, idleClock.now())
		}
		return nil
	})

	closed := idleClock.now()
	idleActivity.set("10.9.0.1", usedAt(closed))
	idleClock.advance(time.Hour)
	w.staysRunning("60 minutes since the last heartbeat, but less since the tab was closed")
	idleClock.advance(time.Minute)
	w.waitStopped(60)
	if got := w.ws.Status.Idle; !got.LastActivity.Time.Equal(closed) || !got.StoppedAt.Time.Equal(idleClock.now()) {
		t.Errorf("idle = %+v, want the last use %v and the stop %v", got, closed, idleClock.now())
	}
	w.waitFor("phase Stopping or Stopped", func(ws *idev1alpha1.Workspace) error {
		if ws.Status.Phase == idev1alpha1.PhaseRunning {
			return fmt.Errorf("phase is %s", ws.Status.Phase)
		}
		return nil
	})
	consistently(t, "stoppedAt stays", func() error {
		if err := get(w.ws, w.ws.Namespace, w.ws.Name); err != nil {
			return err
		}
		if w.ws.Status.Idle == nil || w.ws.Status.Idle.StoppedAt == nil {
			return fmt.Errorf("idle is %+v", w.ws.Status.Idle)
		}
		return nil
	})

	// The next start removes stoppedAt and counts anew, although the last use is long ago.
	idleClock.advance(24 * time.Hour)
	w.update(func(ws *idev1alpha1.Workspace) { ws.Spec.Running = true })
	w.waitCounting(60)
	w.run()
	w.staysRunning("right after a start")

	// A stop by hand leaves nothing behind.
	w.update(func(ws *idev1alpha1.Workspace) { ws.Spec.Running = false })
	w.waitFor("no status.idle", func(ws *idev1alpha1.Workspace) error {
		if ws.Status.Idle != nil {
			return fmt.Errorf("idle is %+v", ws.Status.Idle)
		}
		return nil
	})
}

// TestIdleNeverVisited_FP7_F_05: a workspace nobody opens after its start counts from the start.
func TestIdleNeverVisited_FP7_F_05(t *testing.T) {
	requireEnvtest(t)
	idleActivity.set("10.9.0.2", usedAt(time.Time{}))
	w := newIdleWorkspace(t, "idlenever", "10.9.0.2", ptr.To[int32](30), nil)
	w.waitCounting(30)
	idleClock.advance(30 * time.Minute)
	w.staysRunning("30 of 30 minutes since the start")
	idleClock.advance(time.Minute)
	w.waitStopped(30)
}

// TestIdleTemplate_FP7_F_03: without a setting nothing stops, a new maximum applies at once and
// counts from then on, and a lower one overrides the workspace's own timeout.
func TestIdleTemplate_FP7_F_03(t *testing.T) {
	requireEnvtest(t)
	idleActivity.set("10.9.0.3", usedAt(idleClock.now()))
	tmpl := newTemplate("idle-template", "devbox:test")
	w := newIdleWorkspace(t, "idletmpl", "10.9.0.3", nil, tmpl)
	idleClock.advance(30 * 24 * time.Hour)
	consistently(t, "no idle shutdown without a setting", func() error {
		if err := get(w.ws, w.ws.Namespace, w.ws.Name); err != nil {
			return err
		}
		if !w.ws.Spec.Running || w.ws.Status.Idle != nil || idleActivity.count("10.9.0.3") > 0 {
			return fmt.Errorf("running %v, idle %+v, %d checks", w.ws.Spec.Running, w.ws.Status.Idle, idleActivity.count("10.9.0.3"))
		}
		return nil
	})

	limit := func(minutes int32) {
		t.Helper()
		if err := get(tmpl, "", tmpl.Name); err != nil {
			t.Fatal(err)
		}
		tmpl.Spec.IdleTimeout = &idev1alpha1.IdleTimeoutSpec{DefaultMinutes: 10, MaxMinutes: &minutes}
		if err := k8s.Update(context.Background(), tmpl); err != nil {
			t.Fatal(err)
		}
	}
	limit(480)
	w.waitCounting(480)
	w.staysRunning("the count starts with the first check")
	generation := w.ws.Generation
	w.update(func(ws *idev1alpha1.Workspace) { ws.Spec.IdleTimeoutMinutes = ptr.To[int32](120) })
	w.waitCounting(120)
	limit(60)
	w.waitCounting(60)
	if w.ws.Generation != generation+1 || *w.ws.Spec.IdleTimeoutMinutes != 120 {
		t.Errorf("the operator changed the spec: generation %d, timeout %v", w.ws.Generation, *w.ws.Spec.IdleTimeoutMinutes)
	}
	idleClock.advance(time.Hour + idle.HeartbeatInterval)
	w.waitStopped(60)
}

// TestIdleUnknown_FP7_F_07: a workspace that does not answer keeps running, and the status says so
// until it answers again.
func TestIdleUnknown_FP7_F_07(t *testing.T) {
	requireEnvtest(t)
	idleActivity.set("10.9.0.4", inUse)
	w := newIdleWorkspace(t, "idleunknown", "10.9.0.4", ptr.To[int32](60), nil)
	w.waitCounting(60)
	idleActivity.set("10.9.0.4", func() (time.Time, error) { return time.Time{}, errors.New("i/o timeout") })
	idleClock.advance(48 * time.Hour)
	w.waitFor("message", func(ws *idev1alpha1.Workspace) error {
		if ws.Status.Idle.Message == "" {
			return errors.New("no message")
		}
		return nil
	})
	w.staysRunning("unknown use")
	idleActivity.set("10.9.0.4", inUse)
	w.waitFor("no message", func(ws *idev1alpha1.Workspace) error {
		if ws.Status.Idle.Message != "" {
			return errors.New(ws.Status.Idle.Message)
		}
		return nil
	})
	w.staysRunning("used again")
}

// TestIdleConcurrentChange_FP7_F_06: a change between the check and the stop wins. The user raises
// the timeout while the operator reads the last use.
func TestIdleConcurrentChange_FP7_F_06(t *testing.T) {
	requireEnvtest(t)
	idleActivity.set("10.9.0.5", inUse)
	w := newIdleWorkspace(t, "idlerace", "10.9.0.5", ptr.To[int32](60), nil)
	w.waitCounting(60)
	opened := idleClock.now()
	var once sync.Once
	idleActivity.set("10.9.0.5", func() (time.Time, error) {
		if idleClock.now().Sub(opened) >= time.Hour {
			once.Do(func() {
				ws := &idev1alpha1.Workspace{}
				if err := get(ws, w.ws.Namespace, w.ws.Name); err != nil {
					t.Error(err)
				}
				orig := ws.DeepCopy()
				ws.Spec.IdleTimeoutMinutes = ptr.To[int32](600)
				if err := k8s.Patch(context.Background(), ws, client.MergeFrom(orig)); err != nil {
					t.Error(err)
				}
			})
		}
		return opened, nil
	})
	idleClock.advance(2 * time.Hour)
	w.waitCounting(600)
	w.staysRunning("changed during the check")
}
