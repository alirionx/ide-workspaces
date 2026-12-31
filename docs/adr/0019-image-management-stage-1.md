# ADR-0019: Image management, stage 1

- Status: accepted; stage 2 (FP-15) dropped, see ADR-0029
- Date: 2026-12-09
- Pack: FP-11
- Refines: the concept draft's image management and its decisions of 2026-12-04; hard rule 2
  (CLAUDE.md); requirements section 4 "State storage" and "RBAC"; NF-13

## Context

The concept draft describes image management as one large phase: linking GitHub (App or PAT) and
Gitea repositories, a bootstrapped build workflow, own components with an `install.sh` editor, a
searchable public feature catalog, an image composer, an impact view, webhooks for build results,
and "use in template". The platform must never build images itself, and templates pin digests.

Checking the providers' documentation (2026-12-09, `versions.yaml`) showed:

- GHCR accepts only a personal access token (classic) for pulls and pushes; fine-grained tokens
  do not work there. A package published from a workflow is private by default, and its
  visibility can be changed only in GitHub's web UI.
- A workflow's `GITHUB_TOKEN` with `packages: write` pushes to `ghcr.io/<owner>` and links the
  package to the repository.
- Gitea's job token cannot push to the package registry, so the workflow needs a token as a
  repository secret, which Gitea's API accepts in plain text. Whether Gitea reads
  `.github/workflows` as a fallback is not documented.
- GitHub's REST API is called with `X-GitHub-Api-Version: 2026-03-10`, a supported version whose
  workflow dispatch answers 200 with the run's ID and URL; a fine-grained token without a needed
  permission gets 403 with `X-Accepted-GitHub-Permissions`, which the web UI turns into the
  permission's name. Dispatching a workflow needs
  Actions write, listing runs Actions read, writing files Contents write (and, for files under
  `.github/workflows/`, the Workflows permission).
- Webhooks need an address the provider can reach, which a kind cluster or a cluster behind a
  firewall does not have.

## Decision

**Two stages.** FP-11 (stage 1) links repositories, bootstraps the workflow, edits images built
from the base image and Dev Container Features, shows builds, rebuilds, resolves digests, uses
images in templates and supports private registries. Own components, the catalog search, the
impact view, webhooks and the GitHub App follow in FP-15.

**Providers.** GitHub with a fine-grained PAT (repository permissions Contents, Workflows and
Actions read and write, Metadata read) and Gitea with an access token (`write:repository`), behind
one Go interface in the web UI: read and commit a file, check permissions, dispatch the workflow,
list workflow runs, set a repository secret (Gitea only). The workflow lives in
`.github/workflows/` or `.gitea/workflows/`, depending on the provider.

**Registry.** Images go to the provider's registry of the repository owner, derived from the URL:
`ghcr.io/<owner>`, pushed with `GITHUB_TOKEN`, or `<Gitea host>/<owner>`, pushed with a registry
token that the web UI stores as the repository secrets `IDE_REGISTRY_USER` and
`IDE_REGISTRY_TOKEN`. Other registries need no code of their own later, only push secrets.

**One file per image.** An image is `images/<name>/devcontainer.json`; version and description sit
in `customizations.ide-workspaces`. Every save is therefore one commit through the contents API of
either provider, guarded by the blob SHA against concurrent changes, and must raise the semantic
version, so `<name>:<version>` is never rebuilt with other content. The workflow also tags
`sha-<commit>`.

**No status in the cluster.** `ImageRepository` holds only the link: provider, URL, branch and
the references to its Secrets; it has no status subresource, because no controller reconciles it. Image definitions, build runs and digests are read live from the
provider and the registry, with a short in-memory cache per replica. NF-13 (watches instead of
polling) covers Kubernetes state; build status is external and is polled by the SPA only while a
build runs.

**Credentials.**

- The repository token lives in `imagerepo-<name>-token` in the password namespace (ADR-0014),
  where the web UI already writes Secrets and the operator has no access.
- Pull credentials live as a `kubernetes.io/dockerconfigjson` Secret `imagerepo-<name>-pull` in a
  new namespace, `<release>-pull-secrets`, written by the web UI and read by the operator. The
  operator copies the Secret as `ws-pull-<name>` into each user namespace that has a workspace
  whose template references the repository (`spec.imageRepository`), sets `imagePullSecrets`, and
  deletes copies that are no longer used.
- Users never read Secrets in their namespace: they get no cluster credentials, and workspace pods
  mount no ServiceAccount token (hard rule 7).
- Tokens are never returned by the API, logged or shown; the UI only reports whether one is set.

**Roles.** A new role `image-maintainer` manages image repositories and images. Admins may do the
same, and they alone pin images in templates.

**Details of the implementation.**

- The workflow builds with the Dev Containers CLI (`build --config images/<name>/devcontainer.json
  --image-name … --push`), which needs BuildKit, so it sets up buildx first. It never builds a
  version that is already in the registry, also not on a manual run: the rebuild button repeats a
  failed build, and a changed image needs a new version. The action versions are pinned in
  `versions.yaml`. buildx uses the `docker` driver: the Docker daemon builds and pushes, so the
  registry CAs configured for it (`/etc/docker/certs.d`) apply, also those of a self-hosted Gitea
  with a private CA; a BuildKit container of the default driver would not trust them.
- The web UI trusts extra CAs for the Git providers and registries of image repositories
  (`imageManagement.caSecret`, flag `--image-ca-file`), for a self-hosted Gitea with a private CA.
- A build belongs to an image if it ran on a push of a commit that changed `images/<name>/`, or
  if it is a manual run titled `Rebuild <name>` (the workflow's `run-name`).
- The registry token of a Gitea workflow is set as a repository secret and not kept in the
  cluster; rotating it means entering it again.
- The token and pull Secrets carry an owner reference to their `ImageRepository`, so they go with
  it even if the web UI does not delete them.
- Errors of the providers and registries keep their kind: a 401 or 403 of a provider is answered
  with 422, because it concerns the stored token and not the session; rate limits with 429 and
  `Retry-After`; unreachable hosts with 502.
- Workflow runs are cached for five seconds per replica, so that polling a running build does not
  use up the provider's rate limit.
- A workspace's Deployment references the copy `ws-pull-<name>` exactly when its template names a
  repository with `pullSecretRef`; whether the Secret exists does not matter, so a Secret that is
  missing for a moment restarts nothing, and rotated credentials reach the copy without a
  restart. Setting or removing a repository's pull credentials changes the pod template and so
  restarts the running workspaces of its templates, like a changed template environment. While a
  template is missing, the Deployment keeps its references, like its environment (FP2-F-06).
- The copy holds only `.dockerconfigjson` and has no owner reference, because the workspaces of a
  namespace share it. The workspace reconciler applies it before the Deployment; the user
  reconciler keeps it in step with its source and deletes it once neither a Deployment of the
  namespace references it nor a workspace's template names its repository.

### Requests to providers and registries (2026-12-31)

An image maintainer names the hosts that the web UI contacts. From the security review of 0.2.0:

- Redirects are followed only to the same host over HTTPS, at most five. A server on the Internet
  can therefore not send the web UI to a metadata address or a service of the cluster.
- The token service of a registry must be on the registry's own host, as with ghcr.io and Gitea; pull
  credentials go nowhere else.
- Bodies that are no JSON message of a provider are not shown, and links only if they are HTTP(S).
- Private addresses named directly stay possible, because a self-hosted Gitea often has one. Such a
  host must answer over HTTPS with a certificate the web UI trusts. Installations without one can
  restrict the web UI's outgoing traffic with a NetworkPolicy of their own.

## Consequences

- Hard rule 2 grows by `ImageRepository` and the token and pull Secrets; the operator reads the
  pull-secret namespace and manages `ws-pull-*` Secrets in user namespaces. RBAC cannot narrow
  Secrets by name, so the right is cluster-wide like its other child resources (ADR-0015); the
  operator could already start pods that mount any Secret, so this adds no real power. Its cache
  holds only the pull-secret namespace and Secrets labelled as managed by the operator.
- The web UI needs outbound HTTPS to the providers and registries.
- A pull credential for GHCR is a classic PAT, which can read every package its owner can read.
  The install guide recommends a dedicated machine user.
- The GitHub workflow's packages stay private unless an admin makes them public in GitHub; with a
  pull credential that does not matter.
- Build results appear after the next poll, not instantly; webhooks can shorten that in FP-15.
