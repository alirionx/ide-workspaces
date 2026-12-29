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

package naming

import (
	"errors"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"
)

const base = "ide-workspace.example.org"

func TestValidateUsername_FP1_F_03(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"simple", "alice", true},
		{"with digits", "alice42", true},
		{"minimum length", "ab", true},
		{"maximum length", strings.Repeat("a", MaxUsernameLength), true},
		{"too short", "a", false},
		{"too long", strings.Repeat("a", MaxUsernameLength+1), false},
		{"empty", "", false},
		{"leading digit", "1alice", false},
		{"dash", "alice-b", false},
		{"dot", "alice.b", false},
		{"underscore", "alice_b", false},
		{"upper case", "Alice", false},
		{"non-ASCII", "jörg", false},
		{"reserved app", "app", false},
		{"reserved auth", "auth", false},
		{"initial admin may exist", "admin", true},
		{"reserved api", "api", false},
		{"reserved system", "system", false},
		{"reserved www", "www", false},
		{"reserved prefix is fine", "admins", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateUsername(tt.input)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidateUsername(%q) = %v, want valid=%v", tt.input, err, tt.valid)
			}
			if err != nil && !errors.Is(err, ErrInvalidName) {
				t.Fatalf("error %v does not wrap ErrInvalidName", err)
			}
		})
	}
}

func TestValidateWorkspaceName_FP1_F_03(t *testing.T) {
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"simple", "backend", true},
		{"single letter", "b", true},
		{"dashes and digits", "my-api-2", true},
		{"maximum length", strings.Repeat("a", MaxWorkspaceNameLength), true},
		{"too long", strings.Repeat("a", MaxWorkspaceNameLength+1), false},
		{"empty", "", false},
		{"leading digit", "2api", false},
		{"leading dash", "-api", false},
		{"trailing dash", "api-", false},
		{"upper case", "Api", false},
		{"dot", "my.api", false},
		{"underscore", "my_api", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateWorkspaceName(tt.input)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidateWorkspaceName(%q) = %v, want valid=%v", tt.input, err, tt.valid)
			}
		})
	}
}

func TestValidateTemplateName_FP8_F_07(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"simple", "base", true},
		{"leading digit", "2go", true},
		{"dashes", "python-3-12", true},
		{"maximum length", strings.Repeat("a", 63), true},
		{"too long", strings.Repeat("a", 64), false},
		{"empty", "", false},
		{"leading dash", "-base", false},
		{"trailing dash", "base-", false},
		{"upper case", "Base", false},
		{"dot", "python.3", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateTemplateName(tt.input); (err == nil) != tt.valid {
				t.Fatalf("ValidateTemplateName(%q) = %v, want valid=%v", tt.input, err, tt.valid)
			}
		})
	}
}

func TestValidateImageRepositoryName_FP11_F_01(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		valid bool
	}{
		{"simple", "devboxes", true},
		{"dashes", "team-a-images", true},
		{"maximum length", "a" + strings.Repeat("b", 39), true},
		{"too long", "a" + strings.Repeat("b", 40), false},
		{"leading digit", "2images", false},
		{"trailing dash", "images-", false},
		{"upper case", "Images", false},
		{"empty", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateImageRepositoryName(tt.input); (err == nil) != tt.valid {
				t.Fatalf("ValidateImageRepositoryName(%q) = %v, want valid=%v", tt.input, err, tt.valid)
			}
		})
	}
}

func TestProposeUsername_FP4_F_04(t *testing.T) {
	tests := []struct {
		email string
		want  string
	}{
		{"First.Last@x.org", "firstlast"},
		{"alice@example.org", "alice"},
		{"alice.smith+ide@example.org", "alicesmithide"},
		{"Jörg.Müller@example.de", "joergmueller"},
		{"straße@example.de", "strasse"},
		{"José.Núñez@example.es", "josenunez"},
		{"42.alice@example.org", "alice"},
		{"alice42@example.org", "alice42"},
		{"a@example.org", "auser"},
		{"admin@example.org", "adminuser"},
		{"www@example.org", "wwwuser"},
		{"123@example.org", "user"},
		{"@example.org", "user"},
		{"", "user"},
		{"no-at-sign", "noatsign"},
		{"averyveryverylongfirstname.lastname@example.org", "averyveryverylongfir"},
	}
	for _, tt := range tests {
		t.Run(tt.email, func(t *testing.T) {
			got := ProposeUsername(tt.email)
			if got != tt.want {
				t.Fatalf("ProposeUsername(%q) = %q, want %q", tt.email, got, tt.want)
			}
			if err := ValidateUsername(got); err != nil {
				t.Fatalf("proposal %q is invalid: %v", got, err)
			}
		})
	}
}

func TestNamespace_FP1_F_03(t *testing.T) {
	if got := Namespace("alice"); got != "ws-alice" {
		t.Fatalf("Namespace = %q", got)
	}
	tests := []struct {
		ns   string
		user string
		ok   bool
	}{
		{"ws-alice", "alice", true},
		{"alice", "", false},
		{"ws-", "", false},
		{"ws-admin", "admin", true},
		{"ws-www", "", false},
		{"ws-al-ice", "", false},
		{"kube-system", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.ns, func(t *testing.T) {
			user, ok := UsernameFromNamespace(tt.ns)
			if user != tt.user || ok != tt.ok {
				t.Fatalf("UsernameFromNamespace(%q) = %q, %v; want %q, %v", tt.ns, user, ok, tt.user, tt.ok)
			}
		})
	}
}

func TestHosts_FP1_F_03(t *testing.T) {
	if got := HostID("alice", "backend"); got != "alice-backend" {
		t.Fatalf("HostID = %q", got)
	}
	if got := AppHost(base); got != "app."+base {
		t.Fatalf("AppHost = %q", got)
	}
	if got := WorkspaceHost("alice", "my-api", base); got != "alice-my-api."+base {
		t.Fatalf("WorkspaceHost = %q", got)
	}
	if got := WorkspaceURL("alice", "backend", base); got != "https://alice-backend."+base {
		t.Fatalf("WorkspaceURL = %q", got)
	}
	longest := HostID(strings.Repeat("a", MaxUsernameLength), strings.Repeat("b", MaxWorkspaceNameLength))
	if len(longest) != MaxHostIDLength || MaxHostIDLength+len("65535-") > 63 {
		t.Fatalf("longest host ID has %d characters, limit %d", len(longest), MaxHostIDLength)
	}
}

func TestParseWorkspaceHost_FP4_F_16(t *testing.T) {
	tests := []struct {
		name      string
		host      string
		user      string
		workspace string
		ok        bool
	}{
		{"workspace host", "alice-backend." + base, "alice", "backend", true},
		{"dashes in workspace name", "alice-my-api-2." + base, "alice", "my-api-2", true},
		{"upper case", "Alice-Backend." + strings.ToUpper(base), "alice", "backend", true},
		{"with port", "alice-backend." + base + ":443", "alice", "backend", true},
		{"app host", "app." + base, "", "", false},
		{"base domain itself", base, "", "", false},
		{"two levels", "x.alice-backend." + base, "", "", false},
		{"foreign domain", "alice-backend.evil.example", "", "", false},
		{"suffix without dot", "alice-backend" + base, "", "", false},
		{"base domain as label suffix", "alice-backend.x" + base, "", "", false},
		{"no dash", "alice." + base, "", "", false},
		{"initial admin", "admin-backend." + base, "admin", "backend", true},
		{"reserved user", "www-backend." + base, "", "", false},
		{"invalid workspace", "alice-backend-." + base, "", "", false},
		{"empty", "", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user, ws, ok := ParseWorkspaceHost(tt.host, base)
			if user != tt.user || ws != tt.workspace || ok != tt.ok {
				t.Fatalf("ParseWorkspaceHost(%q) = %q, %q, %v; want %q, %q, %v",
					tt.host, user, ws, ok, tt.user, tt.workspace, tt.ok)
			}
		})
	}
	if _, _, ok := ParseWorkspaceHost("alice-backend.", ""); ok {
		t.Fatal("empty base domain must not match")
	}
}

func TestPortHosts_FP10_F_01(t *testing.T) {
	for _, tt := range []struct{ got, want string }{
		{PortHost(8000, "alice", "backend", base), "8000-alice-backend." + base},
		{PortURLTemplate("alice", "backend", base), "https://{port}-alice-backend." + base},
		{PortProxyDomain("alice", "backend", base), "{{port}}-alice-backend." + base},
		{WildcardHost(base), "*." + base},
	} {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
}

func TestParsePortHost_FP10_F_01(t *testing.T) {
	// Envoy matches the pattern against the whole header.
	pattern := regexp.MustCompile("^(?:" + PortHostPattern("alice", "backend", base) + ")$")
	tests := []struct {
		name      string
		host      string
		port      int
		workspace string
		routed    bool // by the route of alice's workspace backend
	}{
		{name: "port host", host: "8000-alice-backend." + base, port: 8000, workspace: "backend", routed: true},
		{name: "smallest port", host: "1-alice-backend." + base, port: 1, workspace: "backend", routed: true},
		{name: "largest port", host: "65535-alice-backend." + base, port: 65535, workspace: "backend", routed: true},
		{name: "another workspace", host: "8000-alice-backend-2." + base, port: 8000, workspace: "backend-2"},
		{name: "workspace named like a port", host: "8000-alice-p3000." + base, port: 8000, workspace: "p3000"},
		{name: "upper case", host: "8000-Alice-Backend." + strings.ToUpper(base), port: 8000, workspace: "backend"},
		// These reach the access check, which refuses them.
		{name: "above 65535", host: "65536-alice-backend." + base, routed: true},
		{name: "code-server itself", host: "8080-alice-backend." + base, routed: true},
		{name: "port 0", host: "0-alice-backend." + base},
		{name: "leading zero", host: "08000-alice-backend." + base},
		{name: "six digits", host: "100000-alice-backend." + base},
		{name: "workspace host", host: "alice-backend." + base},
		{name: "two ports", host: "80-8000-alice-backend." + base},
		{name: "prefix", host: "x8000-alice-backend." + base},
		{name: "sign", host: "+8000-alice-backend." + base},
		{name: "no workspace", host: "8000-alice." + base},
		{name: "reserved user", host: "8000-www-backend." + base},
		{name: "two levels", host: "x.8000-alice-backend." + base},
		{name: "foreign domain", host: "8000-alice-backend.evil.example"},
		{name: "dots are no wildcards", host: "8000-alice-backend." + strings.Replace(base, ".", "x", 1)},
		{name: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port, user, ws, ok := ParsePortHost(tt.host, base)
			wantUser := ""
			if tt.port != 0 {
				wantUser = "alice"
			}
			if port != tt.port || user != wantUser || ws != tt.workspace || ok != (tt.port != 0) {
				t.Errorf("ParsePortHost(%q) = %d, %q, %q, %v", tt.host, port, user, ws, ok)
			}
			if got := pattern.MatchString(tt.host); got != tt.routed {
				t.Errorf("pattern matches %q = %v, want %v", tt.host, got, tt.routed)
			}
			if ok {
				_, _, canonical, ok := ParseAccessHost(tt.host, base)
				if want := strings.ToLower(tt.host); !ok || canonical != want {
					t.Errorf("ParseAccessHost(%q) = %q, %v, want %q", tt.host, canonical, ok, want)
				}
				if _, _, ok := ParseWorkspaceHost(tt.host, base); ok {
					t.Errorf("%q is a workspace host as well", tt.host)
				}
			}
		})
	}
}

func TestChildResourceNames_FP1_F_03(t *testing.T) {
	tests := []struct {
		got, want string
	}{
		{DeploymentName("backend"), "ws-backend"},
		{ServiceName("backend"), "ws-backend"},
		{HTTPRouteName("backend"), "ws-backend"},
		{PortsRouteName("backend"), "ports-backend"},
		{HomePVCName("backend"), "ws-backend-home"},
		{PasswordSecretName("alice"), "user-alice-password"},
		{ImageRepoTokenSecretName("devboxes"), "imagerepo-devboxes-token"},
		{ImageRepoPullSecretName("devboxes"), "imagerepo-devboxes-pull"},
		{PullSecretCopyName("devboxes"), "ws-pull-devboxes"},
		{GitCredentialSecretName("alice"), "user-alice-git"},
		{GitCredentialCopyName, "ws-git-credentials"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
}

func TestRepoFromPullSecretCopy_FP11_F_07(t *testing.T) {
	tests := []struct {
		name, repo string
		ok         bool
	}{
		{"ws-pull-devboxes", "devboxes", true},
		{PullSecretCopyName("a1-b"), "a1-b", true},
		{"ws-pull-", "", false},
		{"ws-pull-Bad", "", false},
		{"ws-backend", "", false},
		{"imagerepo-devboxes-pull", "", false},
	}
	for _, tt := range tests {
		repo, ok := RepoFromPullSecretCopy(tt.name)
		if repo != tt.repo || ok != tt.ok {
			t.Errorf("RepoFromPullSecretCopy(%q) = %q, %v; want %q, %v", tt.name, repo, ok, tt.repo, tt.ok)
		}
	}
}

func TestLabels_FP1_F_03(t *testing.T) {
	want := map[string]string{
		"app.kubernetes.io/managed-by": "ide-operator",
		"ide.appscape.xyz/user":        "alice",
		"ide.appscape.xyz/workspace":   "backend",
	}
	if got := WorkspaceLabels("alice", "backend"); !maps.Equal(got, want) {
		t.Fatalf("WorkspaceLabels = %v, want %v", got, want)
	}
	if got := UserLabels("alice"); len(got) != 2 || got[LabelWorkspace] != "" {
		t.Fatalf("UserLabels = %v", got)
	}
}

// TestValidateNewUsername_ADR_0012: the name of the initial admin is not available to anyone else.
func TestValidateNewUsername_ADR_0012(t *testing.T) {
	for _, tt := range []struct {
		input string
		valid bool
	}{{"alice", true}, {"admins", true}, {"admin", false}, {"app", false}, {"a", false}} {
		err := ValidateNewUsername(tt.input)
		if (err == nil) != tt.valid {
			t.Errorf("ValidateNewUsername(%q) = %v, want valid=%v", tt.input, err, tt.valid)
		}
		if err != nil && !errors.Is(err, ErrInvalidName) {
			t.Errorf("error %v does not wrap ErrInvalidName", err)
		}
	}
}

func TestReservedUsernames(t *testing.T) {
	got := ReservedUsernames()
	got[0] = "changed"
	if IsReservedUsername("changed") {
		t.Fatal("ReservedUsernames must return a copy")
	}
}

func TestUsernameFromGitCredentialSecret_FP13_F_05(t *testing.T) {
	tests := []struct {
		name, user string
		ok         bool
	}{
		{"user-alice-git", "alice", true},
		{GitCredentialSecretName("bob2"), "bob2", true},
		{"user-alice-password", "", false},
		{"user--git", "", false},
		{"user-Alice-git", "", false},
		{"user-a-b-git", "", false},
		{"ws-git-credentials", "", false},
	}
	for _, tt := range tests {
		user, ok := UsernameFromGitCredentialSecret(tt.name)
		if user != tt.user || ok != tt.ok {
			t.Errorf("UsernameFromGitCredentialSecret(%q) = %q, %v; want %q, %v", tt.name, user, ok, tt.user, tt.ok)
		}
	}
}

func TestBackupNames_FP14_F_05(t *testing.T) {
	at := time.Date(2026, 12, 27, 3, 4, 5, 0, time.FixedZone("x", 3600))
	workspace := strings.Repeat("a", MaxWorkspaceNameLength)
	backup := BackupName(workspace, BackupTimeSuffix(at))
	for _, tt := range []struct{ got, want string }{
		{BackupName("web", BackupTimeSuffix(at)), "web-261227020405"},
		{BackupName("web", BackupSnapshotSuffix("506c7576aabbccdd")), "web-506c7576aabb"},
		{BackupJobName("web-261227020405"), "ws-backup-web-261227020405"},
		{ForgetJobName("web-261227020405"), "ws-forget-web-261227020405"},
		{RestoreJobName("web"), "ws-restore-web"},
		{BackupCredentialSecretName("alice"), "user-alice-backup"},
	} {
		if tt.got != tt.want {
			t.Errorf("got %q, want %q", tt.got, tt.want)
		}
	}
	// The Job controller puts the Job's name into a label.
	for _, name := range []string{BackupJobName(backup), ForgetJobName(backup), RestoreJobName(workspace)} {
		if len(name) > 63 {
			t.Errorf("%s has %d characters", name, len(name))
		}
	}
	if user, ok := UsernameFromBackupCredentialSecret("user-alice-backup"); !ok || user != "alice" {
		t.Errorf("got %q, %v", user, ok)
	}
	for _, name := range []string{"user-alice-git", "user--backup", "ws-backup-credentials", "user-Alice-backup"} {
		if _, ok := UsernameFromBackupCredentialSecret(name); ok {
			t.Errorf("%s was accepted", name)
		}
	}
}
