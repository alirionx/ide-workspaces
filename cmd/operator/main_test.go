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
	"testing"

	"github.com/alirionx/ide-workspaces/internal/builder"
)

func TestParseCIDRs_FP3_F_06(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{in: defaultBlockedCIDRs, want: 9},
		{in: " 10.0.0.0/8 , ,fd00::/8 ", want: 2},
		{in: "", want: 0},
		{in: "10.0.0.0", wantErr: true},
		{in: "10.0.0.0/8,not-a-cidr", wantErr: true},
		{in: "0.0.0.0/0", wantErr: true},
		{in: "10.0.0.0/8,::/0", wantErr: true},
	}
	for _, tt := range tests {
		got, err := parseCIDRs(tt.in)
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
