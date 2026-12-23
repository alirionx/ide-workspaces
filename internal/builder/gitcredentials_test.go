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
	"bytes"
	"crypto/subtle"
	"encoding/pem"
	"net/http"
	"net/http/cgi" //nolint:gosec // G504: a local test server; Go is far past 1.6.3
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alirionx/ide-workspaces/internal/gitcred"
)

// gitServer serves the bare repositories of root over HTTPS through git http-backend and accepts
// only the given username and token, as a private repository on a Git host does.
func gitServer(t *testing.T, gitPath, root, username, token string) *httptest.Server {
	t.Helper()
	backend := &cgi.Handler{
		Path: gitPath,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + username},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(username)) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestGitCredentialHelper_FP13_F_08 clones from and pushes to a private repository with the
// credentials as the operator renders them and the helper the builder configures: both work with
// the right token and fail without it or with a wrong one, and the helper never writes the file.
func TestGitCredentialHelper_FP13_F_08(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "repos")
	home := filepath.Join(dir, "home")
	for _, d := range []string{root, home} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	// git runs git with an isolated configuration: no system or user files, no prompts, the
	// test server's certificate, and the helper of the workspace pods pointing at credFile.
	srvCA := filepath.Join(dir, "ca.pem")
	credFile := filepath.Join(dir, "credentials")
	git := func(wd string, args ...string) (string, error) {
		cmd := exec.Command(gitPath, args...) //nolint:gosec // the test's own git commands
		cmd.Dir = wd
		cmd.Env = []string{
			"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1",
			"GIT_TERMINAL_PROMPT=0", "GIT_SSL_CAINFO=" + srvCA,
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.org",
			"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.org",
		}
		for _, e := range gitCredentialEnv() {
			value := strings.Replace(*e.Value, GitCredentialFile, credFile, 1)
			cmd.Env = append(cmd.Env, *e.Name+"="+value)
		}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	mustGit := func(wd string, args ...string) {
		t.Helper()
		if out, err := git(wd, args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	// A bare repository with one commit, which accepts pushes over HTTP.
	bare := filepath.Join(root, "private.git")
	mustGit(dir, "init", "--quiet", "--bare", "--initial-branch=main", bare)
	mustGit(bare, "config", "http.receivepack", "true")
	seed := filepath.Join(dir, "seed")
	mustGit(dir, "init", "--quiet", "--initial-branch=main", seed)
	mustGit(seed, "commit", "--quiet", "--allow-empty", "-m", "initial")
	mustGit(seed, "push", "--quiet", bare, "main")

	srv := gitServer(t, gitPath, root, "alice", "s3cr:t/token")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(srvCA, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(srv.URL, "https://")
	repoURL := (&url.URL{Scheme: "https", Host: host, Path: "/private.git"}).String()

	writeCreds := func(entries ...gitcred.Entry) []byte {
		t.Helper()
		data := gitcred.Store(entries)
		_ = os.Chmod(credFile, 0o600)
		if err := os.WriteFile(credFile, data, 0o600); err != nil {
			t.Fatal(err)
		}
		// Read-only, as the Secret volume is: a write attempt of the helper would fail.
		if err := os.Chmod(credFile, 0o400); err != nil {
			t.Fatal(err)
		}
		return data
	}

	t.Run("no credentials", func(t *testing.T) {
		if out, err := git(dir, "clone", "--quiet", repoURL, filepath.Join(dir, "none")); err == nil {
			t.Fatalf("clone without credentials succeeded:\n%s", out)
		}
	})

	t.Run("credentials of another host", func(t *testing.T) {
		writeCreds(gitcred.Entry{Host: "github.com", Username: "alice", Token: "s3cr:t/token"}) //nolint:gosec // G101: a test fixture
		if out, err := git(dir, "clone", "--quiet", repoURL, filepath.Join(dir, "other")); err == nil {
			t.Fatalf("clone with another host's credentials succeeded:\n%s", out)
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		data := writeCreds(gitcred.Entry{Host: host, Username: "alice", Token: "wrong"})
		if out, err := git(dir, "clone", "--quiet", repoURL, filepath.Join(dir, "wrong")); err == nil {
			t.Fatalf("clone with a wrong token succeeded:\n%s", out)
		}
		// Git asks the helper to erase rejected credentials; the file stays as it was.
		if got, _ := os.ReadFile(credFile); !bytes.Equal(got, data) { //nolint:gosec // the test's file
			t.Errorf("the helper changed the file to %q", got)
		}
	})

	t.Run("clone and push", func(t *testing.T) {
		data := writeCreds(
			gitcred.Entry{Host: "github.com", Username: "bob", Token: "other"},
			gitcred.Entry{Host: host, Username: "alice", Token: "s3cr:t/token"}, //nolint:gosec // G101: a test fixture
		)
		work := filepath.Join(dir, "work")
		mustGit(dir, "clone", "--quiet", repoURL, work)
		mustGit(work, "commit", "--quiet", "--allow-empty", "-m", "from the workspace")
		mustGit(work, "push", "--quiet", "origin", "main")
		out, err := git(bare, "log", "--format=%s", "-1", "main")
		if err != nil || strings.TrimSpace(out) != "from the workspace" {
			t.Errorf("the push did not arrive: %v %q", err, out)
		}
		// Git asks the helper to store approved credentials; the file stays as it was.
		if got, _ := os.ReadFile(credFile); !bytes.Equal(got, data) { //nolint:gosec // the test's file
			t.Errorf("the helper changed the file to %q", got)
		}
	})
}
