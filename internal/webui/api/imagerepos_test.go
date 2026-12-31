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

package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/gitprovider"
	"github.com/alirionx/ide-workspaces/internal/webui/imagedef"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

const (
	testPasswordNS = "ide-passwords"
	testPullNS     = "ide-pull-secrets"
	testBaseImage  = "ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0"
	githubURL      = "https://github.com/acme/images"
	giteaURL       = "https://git.example.test/team/images"
	// Fixtures: the fake provider accepts repo-good-token, the fake registry pull-good-token.
	goodToken = "repo-good-token" //nolint:gosec // a test fixture, not a credential
	pullToken = "pull-good-token"
	regToken  = "registry-push-token"
)

// imageEnv is the image management API with the user and workspace APIs, users root (admin), mia
// (image maintainer) and alice (user), and a fake provider and registry.
type imageEnv struct {
	*env
	git *fakeGit
	reg *fakeRegistry
	vsx *fakeExtensions
	api *ImageRepos
}

func newImageEnv(t *testing.T, provider idev1alpha1.GitProvider) *imageEnv {
	t.Helper()
	objs := []client.Object{
		user("root", idev1alpha1.RoleAdmin), user("mia", idev1alpha1.RoleImageMaintainer), user("alice", idev1alpha1.RoleUser),
		template("base", baseImage, [3]string{"1", "2Gi", "10Gi"}, [3]string{"4", "8Gi", "50Gi"}),
	}
	scheme, err := k8s.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&idev1alpha1.WorkspaceUser{}, &idev1alpha1.Workspace{}).
		WithIndex(&idev1alpha1.WorkspaceUser{}, k8s.OIDCIdentityIndex, k8s.IndexOIDCIdentity).Build()
	store := &k8s.Store{Client: c, SystemNamespace: testSystemNS, PasswordNamespace: testPasswordNS, PullSecretNamespace: testPullNS}
	codec, err := auth.NewCodec([]byte(strings.Repeat("k", auth.MasterKeyLength)))
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	svc, err := auth.NewService(auth.Config{BaseDomain: testBase}, store, codec, log)
	if err != nil {
		t.Fatal(err)
	}
	e := &imageEnv{env: &env{t: t, store: store, codec: codec, mux: http.NewServeMux(), logs: logs},
		git: newFakeGit(provider), reg: &fakeRegistry{digests: map[string]string{}}, vsx: &fakeExtensions{}}
	e.api = NewImageRepos(store, svc, testBaseImage, log)
	e.api.newProvider = e.git.factory
	e.api.digests = e.reg
	e.api.WithExtensions(e.vsx)
	e.api.Register(e.mux)
	NewUsers(store, svc, log).Register(e.mux)
	NewWorkspaces(store, svc, NewHub(), testBase, log).Register(e.mux)
	return e
}

func githubLink(name string) RepoRequest {
	return RepoRequest{Name: name, Provider: "github", URL: githubURL, Token: new(goodToken)}
}

func giteaLink(name string) RepoRequest {
	return RepoRequest{Name: name, Provider: "gitea", URL: giteaURL, Token: new(goodToken),
		RegistryUser: new("ci-bot"), RegistryToken: new(regToken)}
}

// mustLink links a repository as root and fails the test otherwise.
func (e *imageEnv) mustLink(req RepoRequest) RepoResponse {
	e.t.Helper()
	rec := e.do("root", http.MethodPost, "/api/image-repos", req)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("link: %d %s", rec.Code, rec.Body)
	}
	return decodeBody[RepoResponse](e.t, rec)
}

func (e *imageEnv) secret(ns, name string) *corev1.Secret {
	e.t.Helper()
	s := &corev1.Secret{}
	if err := e.store.Client.Get(e.t.Context(), client.ObjectKey{Namespace: ns, Name: name}, s); err != nil {
		return nil
	}
	return s
}

// errorOf decodes an error response.
func errorOf(t *testing.T, body string) map[string]string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("error body %q: %v", body, err)
	}
	return m
}

func TestImageRoutesAccess_FP11_F_01(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/image-repos"},
		{http.MethodPost, "/api/image-repos"},
		{http.MethodGet, "/api/image-repos/devboxes"},
		{http.MethodPatch, "/api/image-repos/devboxes"},
		{http.MethodDelete, "/api/image-repos/devboxes"},
		{http.MethodGet, "/api/image-repos/devboxes/images"},
		{http.MethodPost, "/api/image-repos/devboxes/images"},
		{http.MethodGet, "/api/image-repos/devboxes/images/python"},
		{http.MethodPut, "/api/image-repos/devboxes/images/python"},
		{http.MethodDelete, "/api/image-repos/devboxes/images/python"},
		{http.MethodGet, "/api/image-repos/devboxes/images/python/builds"},
		{http.MethodPost, "/api/image-repos/devboxes/images/python/builds"},
		{http.MethodGet, "/api/image-repos/devboxes/images/python/digest?version=1.0.0"},
		{http.MethodGet, "/api/extensions?q=yaml"},
		{http.MethodGet, "/api/extensions/redhat.vscode-yaml"},
		{http.MethodGet, "/api/image-tools"},
	}
	for _, rt := range routes {
		t.Run("user "+rt.method+" "+rt.path, func(t *testing.T) {
			if rec := e.do("alice", rt.method, rt.path, map[string]any{}); rec.Code != http.StatusForbidden {
				t.Fatalf("alice: %d %s", rec.Code, rec.Body)
			}
			if rec := e.do("", rt.method, rt.path, map[string]any{}); rec.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous: %d", rec.Code)
			}
		})
	}
	// An image maintainer manages images, but not users, workspaces or templates (FP11-F-01).
	for _, tt := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/image-repos", http.StatusOK},
		{http.MethodGet, "/api/image-repos/devboxes/images", http.StatusOK},
		{http.MethodGet, "/api/users", http.StatusForbidden},
		{http.MethodGet, "/api/admin/workspaces", http.StatusForbidden},
		{http.MethodGet, "/api/admin/templates", http.StatusForbidden},
		{http.MethodPatch, "/api/admin/templates/base", http.StatusForbidden},
	} {
		if rec := e.do("mia", tt.method, tt.path, map[string]any{}); rec.Code != tt.want {
			t.Errorf("mia %s %s: %d, want %d: %s", tt.method, tt.path, rec.Code, tt.want, rec.Body)
		}
	}
}

func TestLinkValidation_FP11_F_02(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	with := func(base RepoRequest, change func(*RepoRequest)) RepoRequest {
		change(&base)
		return base
	}
	gh := githubLink("devboxes")
	for _, tt := range []struct {
		name string
		body RepoRequest
		want int
		msg  string
	}{
		{"bad name", with(gh, func(r *RepoRequest) { r.Name = "Dev" }), 422, "image repository name"},
		{"bad provider", with(gh, func(r *RepoRequest) { r.Provider = "gitlab" }), 422, `"github" or "gitea"`},
		{"http url", with(gh, func(r *RepoRequest) { r.URL = "http://github.com/acme/images" }), 422, "https://<host>/<owner>/<repository>"},
		{"git suffix", with(gh, func(r *RepoRequest) { r.URL = githubURL + ".git" }), 422, "without .git"},
		{"github elsewhere", with(gh, func(r *RepoRequest) { r.URL = "https://git.example.test/acme/images" }), 422, "on https://github.com/"},
		{"no token", with(gh, func(r *RepoRequest) { r.Token = nil }), 422, "token is required"},
		{"empty token", with(gh, func(r *RepoRequest) { r.Token = new(" ") }), 422, "token must have"},
		{"bad branch", with(gh, func(r *RepoRequest) { r.Branch = new("a..b") }), 422, "plain branch name"},
		{"github with registry token", with(gh, func(r *RepoRequest) { r.RegistryUser, r.RegistryToken = new("x"), new("y") }), 422, "GITHUB_TOKEN"},
		{"pull user without token", with(gh, func(r *RepoRequest) { r.PullUser = new("bot") }), 422, "together"},
		{"gitea without registry token", with(giteaLink("x"), func(r *RepoRequest) { r.RegistryToken = nil }), 422, "registry user and token"},
		{"unknown branch", with(gh, func(r *RepoRequest) { r.Branch = new("dev") }), 404, "branch dev does not exist"},
		{"wrong token", with(gh, func(r *RepoRequest) { r.Token = new("wrong") }), 422, "invalid or expired"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.do("root", http.MethodPost, "/api/image-repos", tt.body)
			if rec.Code != tt.want || !strings.Contains(errorOf(t, rec.Body.String())["error"], tt.msg) {
				t.Fatalf("status = %d, want %d with %q: %s", rec.Code, tt.want, tt.msg, rec.Body)
			}
		})
	}
	if repos, _ := e.store.ListImageRepositories(t.Context()); len(repos) != 0 || len(e.git.commits) != 0 {
		t.Errorf("refused links left %d repositories and %d commits", len(repos), len(e.git.commits))
	}
}

func TestLinkProviderErrors_FP11_F_09(t *testing.T) {
	for _, tt := range []struct {
		name       string
		err        *gitprovider.Error
		want       int
		code, msg  string
		retryAfter string
	}{
		{"missing permission", &gitprovider.Error{Kind: gitprovider.KindForbidden, Permission: "Actions (read)",
			Message: "the token lacks the repository permission Actions (read)", Detail: "HTTP 403: Resource not accessible"}, 422, "invalid", "Actions (read)", ""},
		{"expired token", &gitprovider.Error{Kind: gitprovider.KindUnauthorized, Message: "GitHub rejected the token"}, 422, "invalid", "rejected the token", ""},
		{"rate limit", &gitprovider.Error{Kind: gitprovider.KindRateLimited, Message: "GitHub limits the number of requests", RetryAfter: 42 * time.Second}, 429, "rate_limited", "limits", "42"},
		{"unreachable", &gitprovider.Error{Kind: gitprovider.KindUnreachable, Message: "git.example.test cannot be reached", Detail: "dial tcp: no such host"}, 502, "upstream", "cannot be reached", ""},
		{"unknown repository", &gitprovider.Error{Kind: gitprovider.KindNotFound, Message: "acme/images does not exist on github.com"}, 404, "not_found", "does not exist", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newImageEnv(t, idev1alpha1.ProviderGitHub)
			e.git.checkErr = tt.err
			rec := e.do("root", http.MethodPost, "/api/image-repos", githubLink("devboxes"))
			body := errorOf(t, rec.Body.String())
			if rec.Code != tt.want || body["code"] != tt.code || !strings.Contains(body["error"], tt.msg) || body["details"] != tt.err.Detail {
				t.Fatalf("got %d %v, want %d %s %q", rec.Code, body, tt.want, tt.code, tt.msg)
			}
			if rec.Header().Get("Retry-After") != tt.retryAfter {
				t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
			}
		})
	}
}

func TestLinkDryRun_FP11_F_02(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	req := githubLink("devboxes")
	req.DryRun = true
	rec := e.do("mia", http.MethodPost, "/api/image-repos", req)
	resp := decodeBody[RepoResponse](t, rec)
	if rec.Code != http.StatusOK || resp.Access == nil || !resp.Access.OK || resp.Registry != "ghcr.io/acme" {
		t.Fatalf("dry run: %d %s", rec.Code, rec.Body)
	}
	if repos, _ := e.store.ListImageRepositories(t.Context()); len(repos) != 0 || len(e.git.commits) != 0 {
		t.Error("a dry run changed something")
	}
}

// linkGitHub links an empty GitHub repository with pull credentials as root.
func linkGitHub(t *testing.T) (*imageEnv, RepoResponse) {
	t.Helper()
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.git.empty = true
	req := githubLink("devboxes")
	req.PullUser, req.PullToken = new("pull-bot"), new(pullToken)
	return e, e.mustLink(req)
}

func TestLinkGitHub_FP11_F_02_F_03(t *testing.T) {
	e, resp := linkGitHub(t)
	if resp.Registry != "ghcr.io/acme" || resp.WorkflowPath != ".github/workflows/ide-images.yaml" || resp.Branch != "main" ||
		!resp.PullCredentials || !resp.Access.Empty {
		t.Fatalf("response = %+v", resp)
	}
	if bootstrapSummary(resp.Bootstrap) != ".github/workflows/ide-images.yaml created, images/README.md created" {
		t.Errorf("bootstrap = %+v", resp.Bootstrap)
	}
	wf, ok := e.git.file("main", ".github/workflows/ide-images.yaml")
	if !ok || !strings.Contains(string(wf), "REGISTRY: ghcr.io/acme") {
		t.Fatalf("workflow = %s", wf)
	}
	if !strings.Contains(e.git.messages[0], "by root") {
		t.Errorf("commit message %q does not name the user", e.git.messages[0])
	}
	repo, err := e.store.GetImageRepository(t.Context(), "devboxes")
	if err != nil || repo.Spec.TokenSecretRef.Name != "imagerepo-devboxes-token" || repo.Spec.PullSecretRef.Name != "imagerepo-devboxes-pull" {
		t.Fatalf("resource = %+v, %v", repo, err)
	}
}

func TestLinkStoresSecrets_FP11_F_02_F_07(t *testing.T) {
	e, _ := linkGitHub(t)
	token := e.secret(testPasswordNS, "imagerepo-devboxes-token")
	if token == nil || string(token.Data["token"]) != goodToken || token.Labels[naming.LabelImageRepository] != "devboxes" {
		t.Fatalf("token secret = %+v", token)
	}
	if len(token.OwnerReferences) != 1 || token.OwnerReferences[0].Kind != "ImageRepository" {
		t.Errorf("owners = %+v", token.OwnerReferences)
	}
	pull := e.secret(testPullNS, "imagerepo-devboxes-pull")
	if pull == nil || pull.Type != corev1.SecretTypeDockerConfigJson ||
		!strings.Contains(string(pull.Data[corev1.DockerConfigJsonKey]), `"ghcr.io":{"username":"pull-bot"`) {
		t.Fatalf("pull secret = %+v", pull)
	}
}

func TestBootstrapOnce_FP11_F_03(t *testing.T) {
	e, _ := linkGitHub(t)
	// Linking the same repository under another name finds the files current.
	again := e.mustLink(githubLink("devboxes-2"))
	if bootstrapSummary(again.Bootstrap) != ".github/workflows/ide-images.yaml unchanged, images/README.md unchanged" {
		t.Errorf("second bootstrap = %+v", again.Bootstrap)
	}
	// An outdated workflow is restored.
	e.git.put(".github/workflows/ide-images.yaml", "name: edited by hand\n")
	third := e.mustLink(githubLink("devboxes-3"))
	if third.Bootstrap[0].Action != actionUpdated {
		t.Errorf("third bootstrap = %+v", third.Bootstrap)
	}
	if rec := e.do("root", http.MethodPost, "/api/image-repos", githubLink("devboxes")); rec.Code != http.StatusConflict {
		t.Errorf("relink: %d %s", rec.Code, rec.Body)
	}
}

func TestLinkGitea_FP11_F_03(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitea)
	resp := e.mustLink(giteaLink("team"))
	if resp.Registry != "git.example.test/team" || resp.WorkflowPath != ".gitea/workflows/ide-images.yaml" {
		t.Fatalf("response = %+v", resp)
	}
	if e.git.secrets[imagedef.SecretRegistryUser] != "ci-bot" || e.git.secrets[imagedef.SecretRegistryToken] != regToken {
		t.Errorf("secrets = %v", e.git.secrets)
	}
}

func TestFailedBootstrapLinksNothing_FP11_F_03(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.git.putErr = &gitprovider.Error{Kind: gitprovider.KindForbidden, Permission: "Workflows (read and write)",
		Message: "the token lacks the repository permission Workflows (read and write)"}
	rec := e.do("root", http.MethodPost, "/api/image-repos", githubLink("devboxes"))
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Workflows (read and write)") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, err := e.store.GetImageRepository(t.Context(), "devboxes"); err == nil {
		t.Error("the repository was linked")
	}
}

const devboxesPath = "/api/image-repos/devboxes"

func TestRepositoryToken_FP11_F_02(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	got := decodeBody[RepoResponse](t, e.do("mia", http.MethodGet, devboxesPath, nil))
	if got.Access == nil || !got.Access.OK || got.PullCredentials {
		t.Fatalf("get = %+v", got)
	}
	list := decodeBody[[]RepoResponse](t, e.do("mia", http.MethodGet, "/api/image-repos", nil))
	if len(list) != 1 || list[0].Name != "devboxes" {
		t.Fatalf("list = %+v", list)
	}

	// A stored token that stopped working shows in the access check.
	e.git.token = "rotated-at-the-provider"
	got = decodeBody[RepoResponse](t, e.do("mia", http.MethodGet, devboxesPath, nil))
	if got.Access.OK || !strings.Contains(got.Access.Error, "rejected the token") {
		t.Fatalf("access = %+v", got.Access)
	}
	if rec := e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{Token: new("wrong")}); rec.Code != 422 {
		t.Fatalf("a wrong new token: %d %s", rec.Code, rec.Body)
	}
	if rec := e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{Token: new("rotated-at-the-provider")}); rec.Code != http.StatusOK {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body)
	}
	if s := e.secret(testPasswordNS, "imagerepo-devboxes-token"); string(s.Data["token"]) != "rotated-at-the-provider" {
		t.Errorf("token not rotated")
	}
	if rec := e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{URL: "https://github.com/acme/other"}); rec.Code != 422 {
		t.Errorf("url change: %d", rec.Code)
	}
	if l := auditLines(t, e.env); l[len(l)-1]["msg"] != "Image repository changed" || l[len(l)-1]["tokenRotated"] != true {
		t.Errorf("audit = %v", l[len(l)-1])
	}
}

func TestRepositoryPullCredentials_FP11_F_07(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	rec := e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{PullUser: new("bot"), PullToken: new(pullToken)})
	if rec.Code != http.StatusOK || !decodeBody[RepoResponse](t, rec).PullCredentials || e.secret(testPullNS, "imagerepo-devboxes-pull") == nil {
		t.Fatalf("set pull credentials: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{RemovePullCredentials: true})
	if rec.Code != http.StatusOK || e.secret(testPullNS, "imagerepo-devboxes-pull") != nil {
		t.Fatalf("remove pull credentials: %d %s", rec.Code, rec.Body)
	}
	if repo, _ := e.store.GetImageRepository(t.Context(), "devboxes"); repo.Spec.PullSecretRef != nil {
		t.Error("pullSecretRef kept")
	}
}

func TestRepositoryBranch_FP11_F_03(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	e.git.branches = append(e.git.branches, "images")
	e.git.files["images"] = map[string][]byte{}
	rec := e.do("mia", http.MethodPatch, devboxesPath, RepoRequest{Branch: new("images")})
	if rec.Code != http.StatusOK || len(decodeBody[RepoResponse](t, rec).Bootstrap) != 2 {
		t.Fatalf("branch: %d %s", rec.Code, rec.Body)
	}
	if wf, ok := e.git.file("images", ".github/workflows/ide-images.yaml"); !ok || !strings.Contains(string(wf), `branches: ["images"]`) {
		t.Errorf("workflow on the new branch = %s", wf)
	}
	if repo, _ := e.store.GetImageRepository(t.Context(), "devboxes"); repo.Spec.Branch != "images" {
		t.Errorf("branch = %s", repo.Spec.Branch)
	}
}

func TestUnlink_FP11_F_08(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	base, _ := e.store.GetTemplate(t.Context(), "base")
	base.Spec.ImageRepository = "devboxes"
	if err := e.store.UpdateTemplate(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("mia", http.MethodDelete, devboxesPath, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "base") {
		t.Fatalf("unlink in use: %d %s", rec.Code, rec.Body)
	}
	base.Spec.ImageRepository = ""
	if err := e.store.UpdateTemplate(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("mia", http.MethodDelete, devboxesPath, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
	}
	if e.secret(testPasswordNS, "imagerepo-devboxes-token") != nil {
		t.Error("the token Secret is left")
	}
	if _, ok := e.git.file("main", ".github/workflows/ide-images.yaml"); !ok {
		t.Error("unlinking changed the Git repository")
	}
	if rec := e.do("mia", http.MethodGet, devboxesPath, nil); rec.Code != http.StatusNotFound {
		t.Errorf("after unlink: %d", rec.Code)
	}
	lines := auditLines(t, e.env)
	msgs := make([]string, 0, len(lines))
	for _, l := range lines {
		msgs = append(msgs, l["msg"].(string))
		if l["user"] != "root" && l["user"] != "mia" || l["imageRepository"] != "devboxes" {
			t.Errorf("audit line %v", l)
		}
	}
	if strings.Join(msgs, "|") != "Image repository linked|Image repository unlinked" {
		t.Errorf("audit = %v", msgs)
	}
}

// TestNoSecretsInResponsesOrLogs_FP11_F_10 checks NF-01 across a link, a change and an error.
func TestNoSecretsInResponsesOrLogs_FP11_F_10(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitea)
	req := giteaLink("team")
	req.PullUser, req.PullToken = new("bot"), new(pullToken)
	bodies := make([]string, 0, 5)
	bodies = append(bodies, e.do("root", http.MethodPost, "/api/image-repos", req).Body.String())
	bodies = append(bodies, e.do("root", http.MethodGet, "/api/image-repos/team", nil).Body.String())
	bodies = append(bodies, e.do("root", http.MethodGet, "/api/image-repos", nil).Body.String())
	bodies = append(bodies, e.do("root", http.MethodPatch, "/api/image-repos/team",
		RepoRequest{Token: new(goodToken), RegistryUser: new("ci"), RegistryToken: new(regToken)}).Body.String())
	bodies = append(bodies, e.do("root", http.MethodPatch, "/api/image-repos/team", RepoRequest{Token: new("wrong-secret-token")}).Body.String())
	for _, s := range append(bodies, e.logs.String()) {
		for _, secret := range []string{goodToken, pullToken, regToken, "wrong-secret-token", "cHVsbC1ib3Q"} {
			if strings.Contains(s, secret) {
				t.Errorf("%q appears in %s", secret, s)
			}
		}
	}
}

func TestUseInTemplate_FP11_F_06(t *testing.T) {
	e := newImageEnv(t, idev1alpha1.ProviderGitHub)
	e.mustLink(githubLink("devboxes"))
	pinned := "ghcr.io/acme/python:1.0.0@sha256:" + strings.Repeat("b", 64)

	if rec := e.do("mia", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{Image: &pinned, ImageRepository: new("devboxes")}); rec.Code != http.StatusForbidden {
		t.Fatalf("image maintainer: %d", rec.Code)
	}
	rec := e.do("root", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{Image: &pinned, ImageRepository: new("nothing")})
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "image repository nothing does not exist") {
		t.Fatalf("unknown repository: %d %s", rec.Code, rec.Body)
	}
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{Image: &pinned, ImageRepository: new("devboxes")})
	got := decodeBody[AdminTemplateResponse](t, rec)
	if rec.Code != http.StatusOK || got.Image != pinned || got.ImageRepository != "devboxes" {
		t.Fatalf("use in template: %d %s", rec.Code, rec.Body)
	}
	if repo := decodeBody[RepoResponse](t, e.do("root", http.MethodGet, "/api/image-repos/devboxes", nil)); len(repo.Templates) != 1 || repo.Templates[0] != "base" {
		t.Errorf("templates of the repository = %v", repo.Templates)
	}
	// Other changes keep the link; "" removes it.
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{Deprecated: new(false)})
	if decodeBody[AdminTemplateResponse](t, rec).ImageRepository != "devboxes" {
		t.Error("an unrelated change dropped the link")
	}
	rec = e.do("root", http.MethodPatch, "/api/admin/templates/base", TemplateRequest{ImageRepository: new("")})
	if decodeBody[AdminTemplateResponse](t, rec).ImageRepository != "" {
		t.Error("the link was not removed")
	}
	lines := auditLines(t, e.env)
	if l := lines[1]; l["msg"] != "Template changed" || l["image"] != pinned || l["imageRepository"] != "devboxes" {
		t.Errorf("audit = %v", l)
	}
}
