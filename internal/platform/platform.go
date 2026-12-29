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

// Package platform holds the settings of the platform that admins can change in the UI: the Helm
// values, which operator and web UI get as flags, overridden by the PlatformSettings (FP-9,
// ADR-0027).
package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
)

// Bounds of the CRDs.
const (
	MaxBlockedCIDRs = 100
	MaxWorkspaces   = 1000
)

// minSize is the smallest memory or storage that makes sense; less is a forgotten unit.
var minSize = resource.MustParse("1Mi")

// CheckSize refuses an amount of memory or storage below 1Mi: "10" means 10 bytes to Kubernetes, but
// 10Gi to people (FP9-F-01).
func CheckSize(name string, q resource.Quantity) error {
	if q.Cmp(minSize) < 0 {
		return fmt.Errorf("%s %s is too small: a number without a unit means bytes; add a unit, e.g. 16Gi", name, q.String())
	}
	return nil
}

// DefaultBlockedCIDRs are the ranges workspaces must not reach by default (FP3-F-06): private
// ranges (RFC 1918, which usually hold pod, service and node networks), carrier-grade NAT,
// loopback, link-local (cloud metadata at 169.254.169.254) and their IPv6 counterparts.
const DefaultBlockedCIDRs = "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,127.0.0.0/8,169.254.0.0/16," +
	"fc00::/7,fe80::/10,::1/128"

// Values are the settings: the Helm values, or what applies after With.
type Values struct {
	// UserLimits is the default of users without own limits.
	UserLimits idev1alpha1.UserLimits
	// BlockedCIDRs are the networks workspaces must not reach.
	BlockedCIDRs []netip.Prefix
	// ContainerDefaults are the resources of containers without their own.
	ContainerDefaults idev1alpha1.ContainerDefaults
}

// Flags are the Helm values as the chart passes them to both binaries.
type Flags struct {
	UserLimits, BlockedCIDRs, DefaultCPU, DefaultMemory string
}

// FlagSet is the part of flag.FlagSet that Bind needs.
type FlagSet interface {
	StringVar(p *string, name, value, usage string)
}

// Bind registers the flags.
func (f *Flags) Bind(fs FlagSet) {
	fs.StringVar(&f.UserLimits, "user-limits", "",
		`Default limits per user as JSON, e.g. {"workspaces":5,"cpu":"8","memory":"16Gi","storage":"100Gi"}; `+
			"a missing field is unlimited, empty limits nothing (FP9-F-02).")
	fs.StringVar(&f.BlockedCIDRs, "egress-blocked-cidrs", DefaultBlockedCIDRs,
		"Comma-separated IPv4 and IPv6 ranges workspaces must not reach (private ranges, pod and service "+
			"networks, metadata addresses); the API server's addresses are always blocked.")
	fs.StringVar(&f.DefaultCPU, "limitrange-default-cpu", "500m",
		"Default CPU request and limit of containers without resources in user namespaces (LimitRange).")
	fs.StringVar(&f.DefaultMemory, "limitrange-default-memory", "512Mi",
		"Default memory request and limit of containers without resources in user namespaces (LimitRange).")
}

// Values parses the flags.
func (f Flags) Values() (Values, error) {
	var v Values
	var err error
	if v.UserLimits, err = parseLimits(f.UserLimits); err != nil {
		return Values{}, fmt.Errorf("--user-limits: %w", err)
	}
	if v.BlockedCIDRs, err = ParseCIDRs(strings.Split(f.BlockedCIDRs, ",")); err != nil {
		return Values{}, fmt.Errorf("--egress-blocked-cidrs: %w", err)
	}
	if v.ContainerDefaults, err = ParseContainerDefaults(f.DefaultCPU, f.DefaultMemory); err != nil {
		return Values{}, fmt.Errorf("--limitrange-default-cpu and --limitrange-default-memory: %w", err)
	}
	return v, nil
}

// With returns the values that apply: each block of the settings replaces its Helm value as a
// whole (FP9-F-18). ps is nil without PlatformSettings.
func (v Values) With(ps *idev1alpha1.PlatformSettings) (Values, error) {
	if ps == nil {
		return v, nil
	}
	if l := ps.Spec.UserLimits; l != nil {
		v.UserLimits = *l.DeepCopy()
	}
	if e := ps.Spec.Egress; e != nil {
		cidrs, err := ParseCIDRs(e.BlockedCIDRs)
		if err != nil {
			return Values{}, fmt.Errorf("spec.egress.blockedCIDRs: %w", err)
		}
		v.BlockedCIDRs = cidrs
	}
	if d := ps.Spec.ContainerDefaults; d != nil {
		v.ContainerDefaults = *d.DeepCopy()
	}
	return v, nil
}

// ParseCIDRs parses IPv4 and IPv6 ranges, ignores empty entries, and returns them in canonical form
// without duplicates, in the given order.
func ParseCIDRs(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is not an IP range, e.g. 10.0.0.0/8", s)
		}
		if p.Bits() == 0 {
			// A NetworkPolicy exception cannot hold a whole address family; it would be dropped
			// silently and leave the range open (FP6-F-05).
			return nil, fmt.Errorf("%s covers a whole address family, which a NetworkPolicy exception "+
				"cannot block; list narrower ranges", p)
		}
		if p = p.Masked(); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// CIDRStrings returns the text form of ranges, never nil.
func CIDRStrings(prefixes []netip.Prefix) []string {
	out := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		out = append(out, p.String())
	}
	return out
}

func parseLimits(s string) (idev1alpha1.UserLimits, error) {
	var l idev1alpha1.UserLimits
	if strings.TrimSpace(s) == "" {
		return l, nil
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return l, err
	}
	return l, CheckLimits(l)
}

// CheckLimits checks limits against the bounds of the CRDs, for messages people understand.
func CheckLimits(l idev1alpha1.UserLimits) error {
	if n := l.Workspaces; n != nil && (*n < 0 || *n > MaxWorkspaces) {
		return fmt.Errorf("the number of workspaces must be 0 to %d", MaxWorkspaces)
	}
	for name, q := range map[string]*resource.Quantity{"cpu": l.CPU, "memory": l.Memory, "storage": l.Storage} {
		if q != nil && q.Sign() <= 0 {
			return fmt.Errorf("%s must be greater than 0; leave it empty for no limit", name)
		}
	}
	if l.Memory != nil {
		if err := CheckSize("memory", *l.Memory); err != nil {
			return err
		}
	}
	if l.Storage != nil {
		return CheckSize("storage", *l.Storage)
	}
	return nil
}

// ParseContainerDefaults parses the resources of containers without their own; both are required.
func ParseContainerDefaults(cpu, memory string) (d idev1alpha1.ContainerDefaults, err error) {
	if d.CPU, err = positive(cpu); err != nil {
		return d, fmt.Errorf("cpu %q: %w", cpu, err)
	}
	if d.Memory, err = positive(memory); err != nil {
		return d, fmt.Errorf("memory %q: %w", memory, err)
	}
	return d, CheckSize("memory", d.Memory)
}

func positive(s string) (resource.Quantity, error) {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return q, err
	}
	if q.Sign() <= 0 {
		return q, errors.New("must be greater than 0")
	}
	return q, nil
}
