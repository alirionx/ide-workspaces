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

package limits

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
)

func q(s string) *resource.Quantity { return new(resource.MustParse(s)) }

func workspace(name string, running bool, cpu, memory, storage string) idev1alpha1.Workspace {
	return idev1alpha1.Workspace{Name: name, Spec: idev1alpha1.WorkspaceSpec{
		Running: running, Storage: *q(storage),
		Resources: idev1alpha1.WorkspaceResources{CPU: *q(cpu), Memory: *q(memory)},
	}}
}

func volume(workspace, size string, retained bool) corev1.PersistentVolumeClaim {
	v := corev1.PersistentVolumeClaim{Name: naming.HomePVCName(workspace)}
	v.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: *q(size)}
	if retained {
		v.Labels = map[string]string{naming.LabelRetained: "true"}
	}
	return v
}

func TestFor_FP9_F_02(t *testing.T) {
	def := idev1alpha1.UserLimits{Workspaces: new(int32(2)), CPU: q("4")}
	if got := For(&idev1alpha1.WorkspaceUser{}, def); *got.Workspaces != 2 || got.CPU.String() != "4" {
		t.Errorf("without own limits = %+v, want the default", got)
	}
	user := &idev1alpha1.WorkspaceUser{}
	user.Spec.Limits = &idev1alpha1.UserLimits{Workspaces: new(int32(9))}
	if got := For(user, def); *got.Workspaces != 9 || got.CPU != nil {
		t.Errorf("own limits = %+v, want them as a whole", got)
	}
	user.Spec.Limits = &idev1alpha1.UserLimits{}
	if !None(For(user, def)) || None(def) {
		t.Error("an empty block has to lift all limits")
	}
}

func TestUse_FP9_F_08(t *testing.T) {
	docker := workspace("docker", true, "1", "2Gi", "10Gi")
	docker.Spec.Docker = &idev1alpha1.DockerSpec{CPU: *q("2"), Memory: *q("4Gi")}
	u := Use([]idev1alpha1.Workspace{
		docker,
		workspace("stopped", false, "4", "8Gi", "20Gi"),
		workspace("new", true, "500m", "512Mi", "5Gi"),    // no volume yet
		workspace("adopts", true, "500m", "512Mi", "5Gi"), // takes over a retained volume
	}, []corev1.PersistentVolumeClaim{
		volume("docker", "10Gi", false), volume("stopped", "20Gi", false),
		volume("adopts", "7Gi", true), volume("gone", "30Gi", true),
	})
	if u.Workspaces != 4 || u.CPU.String() != "4" || u.Memory.String() != "7Gi" ||
		u.Storage.String() != "72Gi" || u.Retained.String() != "30Gi" {
		t.Errorf("use = %d workspaces, cpu %s, memory %s, storage %s, retained %s", u.Workspaces,
			u.CPU.String(), u.Memory.String(), u.Storage.String(), u.Retained.String())
	}
}

func TestCheck_FP9_F_09(t *testing.T) {
	l := idev1alpha1.UserLimits{Workspaces: new(int32(2)), CPU: q("4"), Memory: q("8Gi"), Storage: q("50Gi")}
	before := Usage{Workspaces: 2, CPU: *q("3"), Memory: *q("4Gi"), Storage: *q("40Gi"), Retained: *q("30Gi")}
	after := Usage{Workspaces: 3, CPU: *q("5"), Memory: *q("8Gi"), Storage: *q("60Gi"), Retained: *q("30Gi")}
	got := Check(l, before, after, Workspaces, CPU, Memory, Storage)
	if len(got) != 3 || got[0].Kind != Workspaces || got[1].Kind != CPU || got[2].Kind != Storage {
		t.Fatalf("Check = %+v, want workspaces, cpu and storage; exactly at the limit is fine", got)
	}
	msg := Message(got)
	for _, want := range []string{"limit of 2 workspaces", "CPU limit is 4, running workspaces use 3, and 2 more is needed",
		"storage limit is 50Gi, home volumes use 40Gi (30Gi of it retained volumes), and 20Gi more", "stop another workspace"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	// Nobody can stop another workspace while none runs.
	if msg := Message([]Exceeded{{Kind: Memory, Limit: "4Gi", Used: "0", Needed: "6Gi"}}); !strings.Contains(msg, "needed; choose less. ") {
		t.Errorf("message without running workspaces = %q", msg)
	}
	if got := Check(idev1alpha1.UserLimits{}, before, after, Workspaces, CPU, Memory, Storage); len(got) != 0 {
		t.Errorf("without limits = %+v", got)
	}
	if got := Check(l, before, after, Memory); len(got) != 0 {
		t.Errorf("only the kinds asked for = %+v", got)
	}
}

func TestFromQuota_FP9_F_07(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{in: `pods "ws-two-5dcd8496c-bfn7h" is forbidden: exceeded quota: workspace-running, requested: requests.cpu=300m, ` +
			`used: requests.cpu=300m, limited: requests.cpu=500m`,
			want: "the CPU limit is 500m, running workspaces use 300m, and 300m more is needed; stop another workspace"},
		{in: `workspaces.ide.appscape.xyz "three" is forbidden: exceeded quota: workspace-limits, requested: ` +
			`count/workspaces.ide.appscape.xyz=1, used: count/workspaces.ide.appscape.xyz=2, limited: count/workspaces.ide.appscape.xyz=2`,
			want: "the limit of 2 workspaces is reached"},
		{in: `persistentvolumeclaims "x" is forbidden: exceeded quota: workspace-limits, requested: requests.storage=20Gi, ` +
			`used: requests.storage=40Gi, limited: requests.storage=50Gi`, want: "the storage limit is 50Gi, home volumes use 40Gi"},
		{in: `exceeded quota: workspace-running, requested: requests.cpu=1,requests.memory=2Gi, used: requests.cpu=4,requests.memory=8Gi, ` +
			`limited: requests.cpu=4,requests.memory=8Gi`, want: "the memory limit is 8Gi, running workspaces use 8Gi"},
		{in: `pods "x" is forbidden: exceeded quota: other, requested: pods=1, used: pods=9, limited: pods=9`},
		{in: `pods "x" is forbidden: violates PodSecurity "restricted:latest"`},
		{in: ""},
	} {
		got, ok := FromQuota(tt.in)
		if ok != (tt.want != "") || !strings.Contains(got, tt.want) {
			t.Errorf("FromQuota(%q) = %q, %v, want %q", tt.in, got, ok, tt.want)
		}
	}
}
