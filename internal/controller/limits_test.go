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
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/limits"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

// waitQuota waits for a value of a quota; "" expects no such value or quota.
func waitQuota(t *testing.T, ns, name string, key corev1.ResourceName, want string) {
	t.Helper()
	eventually(t, fmt.Sprintf("%s of quota %s", key, name), func() error {
		quota := &corev1.ResourceQuota{}
		err := get(quota, ns, name)
		if want == "" && apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		got, ok := quota.Spec.Hard[key]
		if ok != (want != "") || (ok && got.Cmp(resource.MustParse(want)) != 0) {
			return fmt.Errorf("hard is %v", quota.Spec.Hard)
		}
		return nil
	})
}

func changeUser(t *testing.T, name string, l *idev1alpha1.UserLimits) {
	t.Helper()
	eventually(t, "changing the limits of "+name, func() error {
		user := &idev1alpha1.WorkspaceUser{}
		if err := get(user, "", name); err != nil {
			return err
		}
		user.Spec.Limits = l
		return k8s.Update(context.Background(), user)
	})
}

// TestQuotas_FP9_F_04: no quota without a limit, then own limits, changed, partly removed and
// removed ones, and a quota changed by hand.
func TestQuotas_FP9_F_04(t *testing.T) {
	requireEnvtest(t)
	const ns = "ws-quotauser"
	createUser(t, "quotauser")
	eventually(t, "the namespace", func() error { return get(&corev1.LimitRange{}, ns, naming.LimitRangeName) })
	for _, name := range []string{naming.LimitsQuotaName, naming.RunningQuotaName} {
		if err := get(&corev1.ResourceQuota{}, ns, name); !apierrors.IsNotFound(err) {
			t.Errorf("quota %s without a limit: %v", name, err)
		}
	}

	changeUser(t, "quotauser", &idev1alpha1.UserLimits{Workspaces: new(int32(2)), CPU: new(resource.MustParse("4")),
		Storage: new(resource.MustParse("50Gi"))})
	waitQuota(t, ns, naming.LimitsQuotaName, limits.CountWorkspaces, "2")
	waitQuota(t, ns, naming.LimitsQuotaName, corev1.ResourceRequestsStorage, "50Gi")
	waitQuota(t, ns, naming.RunningQuotaName, corev1.ResourceRequestsCPU, "4")
	waitQuota(t, ns, naming.RunningQuotaName, corev1.ResourceRequestsMemory, "")

	// Changed by hand: repaired.
	quota := &corev1.ResourceQuota{}
	if err := get(quota, ns, naming.RunningQuotaName); err != nil {
		t.Fatal(err)
	}
	quota.Spec.Hard[corev1.ResourceRequestsCPU] = resource.MustParse("400")
	if err := k8s.Update(context.Background(), quota); err != nil {
		t.Fatal(err)
	}
	waitQuota(t, ns, naming.RunningQuotaName, corev1.ResourceRequestsCPU, "4")

	changeUser(t, "quotauser", &idev1alpha1.UserLimits{Workspaces: new(int32(0))})
	waitQuota(t, ns, naming.LimitsQuotaName, limits.CountWorkspaces, "0")
	waitQuota(t, ns, naming.LimitsQuotaName, corev1.ResourceRequestsStorage, "")
	eventually(t, "the quota of running workspaces to go", func() error {
		if err := get(&corev1.ResourceQuota{}, ns, naming.RunningQuotaName); !apierrors.IsNotFound(err) {
			return fmt.Errorf("it exists: %w", err)
		}
		return nil
	})
	changeUser(t, "quotauser", nil)
	eventually(t, "the last quota to go", func() error {
		if err := get(&corev1.ResourceQuota{}, ns, naming.LimitsQuotaName); !apierrors.IsNotFound(err) {
			return fmt.Errorf("it exists: %w", err)
		}
		return nil
	})
}

// TestPlatformSettings_FP9_F_19: settings that are created, changed, reset and deleted reach every
// user without own limits, the NetworkPolicy and the LimitRange.
func TestPlatformSettings_FP9_F_19(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	createUser(t, "setdefault")
	createUser(t, "setown")
	changeUser(t, "setown", &idev1alpha1.UserLimits{Workspaces: new(int32(7))})
	waitQuota(t, "ws-setown", naming.LimitsQuotaName, limits.CountWorkspaces, "7")

	blocked := func(want ...string) {
		t.Helper()
		eventually(t, "blocked networks "+strings.Join(want, ", "), func() error {
			policy := &networkingv1.NetworkPolicy{}
			if err := get(policy, "ws-setdefault", naming.NetworkPolicyName); err != nil {
				return err
			}
			got := map[string]bool{}
			for _, rule := range policy.Spec.Egress {
				for _, to := range rule.To {
					if to.IPBlock != nil {
						for _, e := range to.IPBlock.Except {
							got[e] = true
						}
					}
				}
			}
			for _, w := range want {
				if blocked, plain := strings.CutPrefix(w, "!"); got[blocked] == plain {
					return fmt.Errorf("except is %v", got)
				}
			}
			return nil
		})
	}
	defaults := func(cpu string) {
		t.Helper()
		eventually(t, "container defaults "+cpu, func() error {
			lr := &corev1.LimitRange{}
			if err := get(lr, "ws-setdefault", naming.LimitRangeName); err != nil {
				return err
			}
			if got := lr.Spec.Limits[0].Default[corev1.ResourceCPU]; got.Cmp(resource.MustParse(cpu)) != 0 {
				return fmt.Errorf("default is %s", got.String())
			}
			return nil
		})
	}
	blocked("10.0.0.0/8", "fc00::/7")
	defaults("500m")

	ps := &idev1alpha1.PlatformSettings{Name: idev1alpha1.PlatformSettingsName, Spec: idev1alpha1.PlatformSettingsSpec{
		UserLimits: &idev1alpha1.UserLimits{Workspaces: new(int32(3))},
		Egress:     &idev1alpha1.EgressSettings{BlockedCIDRs: []string{"192.0.2.0/24"}},
		ContainerDefaults: &idev1alpha1.ContainerDefaults{
			CPU: resource.MustParse("250m"), Memory: resource.MustParse("256Mi")},
	}}
	create(t, ps)
	t.Cleanup(func() { _ = k8s.Delete(ctx, ps) })
	waitQuota(t, "ws-setdefault", naming.LimitsQuotaName, limits.CountWorkspaces, "3")
	waitQuota(t, "ws-setown", naming.LimitsQuotaName, limits.CountWorkspaces, "7")
	blocked("192.0.2.0/24", "!10.0.0.0/8", "!fc00::/7")
	defaults("250m")

	ps.Spec.UserLimits, ps.Spec.Egress = nil, &idev1alpha1.EgressSettings{}
	if err := k8s.Update(ctx, ps); err != nil {
		t.Fatal(err)
	}
	waitQuota(t, "ws-setdefault", naming.LimitsQuotaName, limits.CountWorkspaces, "")
	blocked("!192.0.2.0/24", "!10.0.0.0/8")

	if err := k8s.Delete(ctx, ps); err != nil {
		t.Fatal(err)
	}
	blocked("10.0.0.0/8", "fc00::/7")
	defaults("500m")
}

// TestLimitExceeded_FP9_F_07: a pod and a home volume that a quota refuses are explained in plain
// words. envtest runs no quota and no ReplicaSet controller, so the test writes their status.
func TestLimitExceeded_FP9_F_07(t *testing.T) {
	requireEnvtest(t)
	ctx := context.Background()
	const ns = "ws-overlimit"
	createUser(t, "overlimit")
	condition := func(ws *idev1alpha1.Workspace, kind, want string) {
		t.Helper()
		eventually(t, kind+" LimitExceeded", func() error {
			if err := get(ws, ns, ws.Name); err != nil {
				return err
			}
			c := meta.FindStatusCondition(ws.Status.Conditions, kind)
			if c == nil || c.Status != metav1.ConditionFalse || c.Reason != idev1alpha1.ReasonLimitExceeded || !strings.Contains(c.Message, want) {
				return fmt.Errorf("condition is %+v", c)
			}
			if ws.Status.Phase != idev1alpha1.PhaseFailed {
				return errors.New("phase is " + string(ws.Status.Phase))
			}
			return nil
		})
	}

	pod := newWorkspace("overlimit", "pod", "none")
	create(t, pod)
	deploy := &appsv1.Deployment{}
	eventually(t, "the Deployment", func() error { return get(deploy, ns, naming.DeploymentName("pod")) })
	deploy.Status.ObservedGeneration = deploy.Generation
	deploy.Status.Conditions = []appsv1.DeploymentCondition{{
		Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Reason: "FailedCreate",
		Message: `pods "ws-pod-1" is forbidden: exceeded quota: workspace-running, requested: requests.cpu=1, used: requests.cpu=4, limited: requests.cpu=4`,
	}}
	if err := k8s.Status().Update(ctx, deploy); err != nil {
		t.Fatal(err)
	}
	condition(pod, idev1alpha1.ConditionPodReady, "the CPU limit is 4")

	changeUser(t, "overlimit", &idev1alpha1.UserLimits{Storage: new(resource.MustParse("1Gi"))})
	waitQuota(t, ns, naming.LimitsQuotaName, corev1.ResourceRequestsStorage, "1Gi")
	quota := &corev1.ResourceQuota{}
	if err := get(quota, ns, naming.LimitsQuotaName); err != nil {
		t.Fatal(err)
	}
	quota.Status = corev1.ResourceQuotaStatus{Hard: quota.Spec.Hard,
		Used: corev1.ResourceList{corev1.ResourceRequestsStorage: resource.MustParse("1Gi")}}
	if err := k8s.Status().Update(ctx, quota); err != nil {
		t.Fatal(err)
	}
	disk := newWorkspace("overlimit", "disk", "none")
	create(t, disk)
	condition(disk, idev1alpha1.ConditionVolumeReady, "the storage limit is 1Gi")
	if err := get(&appsv1.Deployment{}, ns, naming.DeploymentName("disk")); !apierrors.IsNotFound(err) {
		t.Errorf("a Deployment without a home volume: %v", err)
	}
}
