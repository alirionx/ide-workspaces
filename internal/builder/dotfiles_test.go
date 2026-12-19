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

package builder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The dotfiles script of the init container runs here with /bin/sh against local repositories, as
// the container runs it against a cloned one (FP12-F-07, FP12-F-10): install scripts, links with
// backups, a failing and a hanging install script, a failed clone, and no second run.

// dotfilesRepo creates a Git repository with the given files; a file name ending in "*" is
// executable.
func dotfilesRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		mode := os.FileMode(0o644)
		if base, ok := strings.CutSuffix(name, "*"); ok {
			name, mode = base, 0o755
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "--all"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "-m", "dotfiles"},
	} {
		//nolint:gosec // G204: fixed git arguments and a directory of t.TempDir
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// runDotfiles runs the script with the repository in home and returns its output; the script must
// always exit 0.
func runDotfiles(t *testing.T, home, repo string, env ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", dotfilesScript)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"DOTFILES_REPO=" + repo,
		"GIT_TERMINAL_PROMPT=0",
	}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the script failed: %v\n%s", err, out)
	}
	return string(out)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: files the test wrote into t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func requireTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "timeout"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func TestDotfilesInstallScript_FP12_F_07(t *testing.T) {
	requireTools(t)
	home := t.TempDir()
	// install.sh comes before setup.sh; without the executable bit it runs with bash, in the
	// repository, without input.
	repo := dotfilesRepo(t, map[string]string{
		"install.sh": "pwd > \"$HOME/installed\"; read -r line || echo no-input >> \"$HOME/installed\"\n",
		"setup.sh":   "touch \"$HOME/setup-ran\"\n",
	})
	out := runDotfiles(t, home, repo)
	if !strings.Contains(out, "running install.sh") || !strings.Contains(out, "install.sh finished") {
		t.Errorf("output:\n%s", out)
	}
	if got := readFile(t, filepath.Join(home, "installed")); got != filepath.Join(home, ".dotfiles")+"\nno-input\n" {
		t.Errorf("install.sh wrote %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, "setup-ran")); err == nil {
		t.Error("setup.sh ran after install.sh")
	}
	if log := readFile(t, filepath.Join(home, ".dotfiles.log")); !strings.Contains(log, "install.sh finished") {
		t.Errorf("log:\n%s", log)
	}

	// The next start leaves everything as it is.
	if err := os.Remove(filepath.Join(home, "installed")); err != nil {
		t.Fatal(err)
	}
	if out := runDotfiles(t, home, repo); !strings.Contains(out, "applied before") {
		t.Errorf("second run:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, "installed")); err == nil {
		t.Error("install.sh ran again at the next start")
	}
}

func TestDotfilesLinksWithBackup_FP12_F_07(t *testing.T) {
	requireTools(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := dotfilesRepo(t, map[string]string{
		".bashrc":            "new",
		".config/git/ignore": "*.log",
		"README.md":          "not a dotfile",
	})
	out := runDotfiles(t, home, repo)
	if !strings.Contains(out, "no install script found") {
		t.Errorf("output:\n%s", out)
	}
	if got := readFile(t, filepath.Join(home, ".bashrc")); got != "new" {
		t.Errorf(".bashrc = %q, want the linked file", got)
	}
	if got := readFile(t, filepath.Join(home, ".dotfiles-backup", ".bashrc")); got != "old" {
		t.Errorf("backup = %q", got)
	}
	if target, err := os.Readlink(filepath.Join(home, ".config")); err != nil || target != filepath.Join(home, ".dotfiles", ".config") {
		t.Errorf(".config links to %q (%v)", target, err)
	}
	for _, name := range []string{"README.md", ".git"} {
		if _, err := os.Lstat(filepath.Join(home, name)); err == nil {
			t.Errorf("%s was linked", name)
		}
	}
}

func TestDotfilesFailingAndHangingScripts_FP12_F_10(t *testing.T) {
	requireTools(t)
	for _, tc := range []struct {
		name, script, want string
	}{
		{"failing", "echo broken; exit 3\n", "failed or timed out (exit code 3)"},
		// timeout(1) exits with 124 when the time limit ends the script.
		{"hanging", "sleep 600\n", "failed or timed out (exit code 124)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			repo := dotfilesRepo(t, map[string]string{"install*": tc.script})
			start := time.Now()
			out := runDotfiles(t, home, repo, "DOTFILES_TIMEOUT=2")
			if !strings.Contains(out, tc.want) || !strings.Contains(out, "starts anyway") {
				t.Errorf("output:\n%s", out)
			}
			if d := time.Since(start); d > 20*time.Second {
				t.Errorf("the script took %s despite the time limit", d)
			}
		})
	}
}

func TestDotfilesFailedClone_FP12_F_07(t *testing.T) {
	requireTools(t)
	home := t.TempDir()
	out := runDotfiles(t, home, filepath.Join(t.TempDir(), "missing"))
	if !strings.Contains(out, "tries again at the next start") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".dotfiles")); err == nil {
		t.Error("a failed clone left ~/.dotfiles behind, so the next start would not try again")
	}
}
