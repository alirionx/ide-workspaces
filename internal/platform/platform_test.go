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

package platform

import (
	"flag"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

func parse(t *testing.T, args ...string) (Values, error) {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var f Flags
	f.Bind(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return f.Values()
}

func TestFlags_FP9_F_02(t *testing.T) {
	v, err := parse(t)
	if err != nil || v.UserLimits != (idev1alpha1.UserLimits{}) || len(v.BlockedCIDRs) != 9 || v.ContainerDefaults.CPU.String() != "500m" {
		t.Fatalf("defaults = %+v, %v", v, err)
	}
	// The chart passes unset values as null.
	v, err = parse(t, `--user-limits={"workspaces":3,"cpu":"8","memory":null,"storage":"100Gi"}`)
	if err != nil || *v.UserLimits.Workspaces != 3 || v.UserLimits.CPU.String() != "8" || v.UserLimits.Memory != nil {
		t.Fatalf("limits = %+v, %v", v.UserLimits, err)
	}
	for _, bad := range []string{`--user-limits={"cpus":"8"}`, `--user-limits={"cpu":"0"}`, `--user-limits={"workspaces":-1}`,
		`--user-limits={"memory":"10"}`, `--user-limits={"storage":24}`, "--limitrange-default-memory=512",
		"--user-limits=8", "--egress-blocked-cidrs=0.0.0.0/0", "--limitrange-default-cpu=0", "--limitrange-default-memory=x"} {
		if _, err := parse(t, bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestWith_FP9_F_18(t *testing.T) {
	helm, err := parse(t, `--user-limits={"workspaces":3,"cpu":"8"}`, "--egress-blocked-cidrs=10.0.0.0/8,fc00::/7")
	if err != nil {
		t.Fatal(err)
	}
	with := func(spec idev1alpha1.PlatformSettingsSpec) Values {
		t.Helper()
		v, err := helm.With(&idev1alpha1.PlatformSettings{Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v, err := helm.With(nil); err != nil || *v.UserLimits.Workspaces != 3 || len(v.BlockedCIDRs) != 2 {
		t.Errorf("without settings = %+v, %v", v, err)
	}
	v := with(idev1alpha1.PlatformSettingsSpec{UserLimits: &idev1alpha1.UserLimits{Workspaces: new(int32(9))}})
	if *v.UserLimits.Workspaces != 9 || v.UserLimits.CPU != nil || len(v.BlockedCIDRs) != 2 {
		t.Errorf("own limits = %+v, want the block as a whole and the rest from Helm", v)
	}
	v = with(idev1alpha1.PlatformSettingsSpec{Egress: &idev1alpha1.EgressSettings{BlockedCIDRs: []string{"192.0.2.0/24"}}})
	if !slices.Equal(CIDRStrings(v.BlockedCIDRs), []string{"192.0.2.0/24"}) {
		t.Errorf("own networks = %v", v.BlockedCIDRs)
	}
	if v = with(idev1alpha1.PlatformSettingsSpec{Egress: &idev1alpha1.EgressSettings{}}); len(v.BlockedCIDRs) != 0 {
		t.Errorf("an emptied list = %v", v.BlockedCIDRs)
	}
	v = with(idev1alpha1.PlatformSettingsSpec{ContainerDefaults: &idev1alpha1.ContainerDefaults{
		CPU: resource.MustParse("1"), Memory: resource.MustParse("1Gi")}})
	if v.ContainerDefaults.CPU.String() != "1" || v.ContainerDefaults.Memory.String() != "1Gi" {
		t.Errorf("own container defaults = %+v", v.ContainerDefaults)
	}
	if _, err := helm.With(&idev1alpha1.PlatformSettings{Spec: idev1alpha1.PlatformSettingsSpec{
		Egress: &idev1alpha1.EgressSettings{BlockedCIDRs: []string{"nonsense"}}}}); err == nil {
		t.Error("an invalid range was accepted")
	}
}

func TestParseCIDRs_FP9_F_20(t *testing.T) {
	got, err := ParseCIDRs([]string{"10.1.2.3/8", " fc00::1/7 ", "10.0.0.0/8", ""})
	if err != nil || !slices.Equal(CIDRStrings(got), []string{"10.0.0.0/8", "fc00::/7"}) {
		t.Errorf("ParseCIDRs = %v, %v, want canonical ranges without duplicates", got, err)
	}
	for _, bad := range []string{"10.0.0.0", "::/0", "0.0.0.0/0", "::ffff:10.0.0.0/104", "x"} {
		if _, err := ParseCIDRs([]string{bad}); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestFlagsNumbers_FP9_F_02(t *testing.T) {
	// Helm writes unquoted values as numbers.
	v, err := parse(t, `--user-limits={"cpu":8,"workspaces":0}`)
	if err != nil || v.UserLimits.CPU.String() != "8" || *v.UserLimits.Workspaces != 0 {
		t.Errorf("limits = %+v, %v", v.UserLimits, err)
	}
}
