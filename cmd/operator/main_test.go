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

package main

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/cache"

	"github.com/alirionx/ide-workspaces/internal/builder"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/platform"
)

func TestParseCIDRs_FP3_F_06(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{in: platform.DefaultBlockedCIDRs, want: 9},
		{in: " 10.0.0.0/8 , ,fd00::/8 ", want: 2},
		{in: "", want: 0},
		{in: "10.0.0.0", wantErr: true},
		{in: "10.0.0.0/8,not-a-cidr", wantErr: true},
		{in: "0.0.0.0/0", wantErr: true},
		{in: "10.0.0.0/8,::/0", wantErr: true},
	}
	for _, tt := range tests {
		got, err := platform.ParseCIDRs(strings.Split(tt.in, ","))
		if (err != nil) != tt.wantErr {
			t.Errorf("parseCIDRs(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if len(got) != tt.want {
			t.Errorf("parseCIDRs(%q) = %v, want %d ranges", tt.in, got, tt.want)
		}
	}
}

func TestValidateGateway_FP3_F_01(t *testing.T) {
	valid := builder.GatewayOptions{BaseDomain: "ide.example.org", Name: "ide-workspaces", Namespace: "ide-system"}
	tests := []struct {
		name    string
		modify  func(*builder.GatewayOptions)
		wantErr bool
	}{
		{name: "valid", modify: func(*builder.GatewayOptions) {}},
		{name: "no base domain", modify: func(g *builder.GatewayOptions) { g.BaseDomain = "" }, wantErr: true},
		{name: "invalid base domain", wantErr: true,
			modify: func(g *builder.GatewayOptions) { g.BaseDomain = "Ide_Example" }},
		{name: "no gateway namespace", modify: func(g *builder.GatewayOptions) { g.Namespace = "" }, wantErr: true},
		{name: "no gateway name", modify: func(g *builder.GatewayOptions) { g.Name = "" }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := valid
			tt.modify(&gw)
			if err := validateGateway(gw); (err != nil) != tt.wantErr {
				t.Errorf("validateGateway(%+v) error = %v, wantErr %v", gw, err, tt.wantErr)
			}
		})
	}
}

// TestSecretCache_FP11_F_07 caches every Secret of the pull-secret and Git credential namespaces
// (FP13-F-05) and elsewhere only the operator's copies.
func TestSecretCache_FP11_F_07(t *testing.T) {
	secretsOf := func(pullNamespace, gitNamespace string) cache.ByObject {
		for obj, byObject := range managedOnly(pullNamespace, gitNamespace) {
			if _, ok := obj.(*corev1.Secret); ok {
				return byObject
			}
		}
		t.Fatal("no cache settings for Secrets")
		return cache.ByObject{}
	}
	copied := labels.Set{naming.LabelManagedBy: naming.ManagedByOperator, naming.LabelImageRepository: "r"}
	foreign := labels.Set{"app": "other"}

	secrets := secretsOf("ide-pull-secrets", "ide-git-credentials")
	all := secrets.Namespaces[cache.AllNamespaces].LabelSelector
	if all == nil || !all.Matches(copied) || all.Matches(foreign) {
		t.Errorf("other namespaces: selector %v must match only the operator's Secrets", all)
	}
	for _, ns := range []string{"ide-pull-secrets", "ide-git-credentials"} {
		if c, ok := secrets.Namespaces[ns]; !ok || c.LabelSelector != nil {
			t.Errorf("namespace %s: %+v, want every Secret", ns, c)
		}
	}
	if n := len(secretsOf("", "").Namespaces); n != 1 {
		t.Errorf("without both namespaces only the operator's Secrets are cached: %v", secretsOf("", "").Namespaces)
	}
}

// TestBackupFlags_FP14_F_13 checks the settings of the backup Jobs.
func TestBackupFlags_FP14_F_13(t *testing.T) {
	valid := backupFlags{
		image: "restic:1", resources: `{"requests":{"cpu":"100m"},"limits":{"memory":"1Gi"}}`, timeout: time.Hour,
		retention: builder.BackupRetention{Daily: 7}, allowedCIDRs: "10.9.0.0/16",
	}
	tests := []struct {
		name    string
		modify  func(*backupFlags)
		wantErr bool
	}{
		{"valid", func(*backupFlags) {}, false},
		{"no private servers", func(f *backupFlags) { f.allowedCIDRs = "" }, false},
		{"resources", func(f *backupFlags) { f.resources = `{"request":{}}` }, true},
		{"quantity", func(f *backupFlags) { f.resources = `{"limits":{"cpu":"x"}}` }, true},
		{"timeout", func(f *backupFlags) { f.timeout = time.Second }, true},
		{"keeps nothing", func(f *backupFlags) { f.retention = builder.BackupRetention{} }, true},
		{"negative", func(f *backupFlags) { f.retention.Weekly = -1 }, true},
		{"whole internet", func(f *backupFlags) { f.allowedCIDRs = "0.0.0.0/0" }, true},
	}
	for _, tt := range tests {
		f := valid
		tt.modify(&f)
		got, err := f.options()
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: %v, wantErr %v", tt.name, err, tt.wantErr)
		}
		if tt.name == "valid" && (len(got.AllowedCIDRs) != 1 || got.Resources.Limits.Memory().String() != "1Gi") {
			t.Errorf("options %+v", got)
		}
	}
}

func TestParseOperatorPods_FP7_F_09(t *testing.T) {
	tests := []struct {
		name, namespace, labels string
		want                    int
		wantErr                 bool
	}{
		{name: "none"},
		{name: "both", namespace: "ide-system",
			labels: "app.kubernetes.io/name=ide-workspaces,app.kubernetes.io/component=operator", want: 2},
		{name: "no labels", namespace: "ide-system", wantErr: true},
		{name: "no namespace", labels: "a=b", wantErr: true},
		{name: "invalid labels", namespace: "ide-system", labels: "a in (b)", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOperatorPods(tt.namespace, tt.labels)
			if (err != nil) != tt.wantErr || len(got.Labels) != tt.want {
				t.Errorf("parseOperatorPods = %+v, %v", got, err)
			}
		})
	}
}
