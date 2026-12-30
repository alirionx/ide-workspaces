# ide-workspaces

Lightweight, self-hosted browser-based development environments on Kubernetes: one `Workspace`
custom resource is one code-server with a terminal and its own persistent home, reachable at its
own HTTPS subdomain. A web UI manages users and workspaces. Kubernetes resources only, no database.

> Status: release 0.1.0 is out; `main` adds the administration of all workspaces and of the
> templates in the UI (FP-8), and image management with builds in GitHub or Gitea CI (FP-11). See [docs/requirements.md](docs/requirements.md) for the
> specification and the feature packs, and [docs/adr/](docs/adr/README.md) for decisions.

## Documentation

| Document | For |
| --- | --- |
| [docs/install.md](docs/install.md) | Installing on a cluster, or trying it on kind |
| [docs/architecture.md](docs/architecture.md) | Components, ownership and the main flows |
| [docs/auth.md](docs/auth.md) | Sign-in and workspace access in detail |
| [docs/security-review-0.1.0.md](docs/security-review-0.1.0.md) | Security review of release 0.1.0 and accepted risks |
| [docs/maintenance.md](docs/maintenance.md) | Keeping dependencies current, before every release |

## Repository layout

| Path | Content |
| --- | --- |
| `cmd/operator`, `cmd/webui` | The two binaries |
| `internal/` | Reconcilers, builders, naming, web UI server |
| `web/` | Vue 3 + Vuetify single-page app, embedded into the web UI binary |
| `charts/ide-workspaces` | Helm chart |
| `hack/` | Local cluster, version lookup, secret scan |
| `versions.yaml` | Every pinned version outside `go.mod`, `web/package.json` and the Dockerfiles |

## Development

Prerequisites: Go (version in `go.mod`), Node 26 with pnpm (version in `web/package.json`),
Docker, kind ≥ v0.33, kubectl, Helm.

```bash
make lint test                 # all linters and unit tests
make kind-up                   # local cluster with Envoy Gateway and cert-manager
make kind-deploy               # build the images and install the chart into kind
export KUBECONFIG=$PWD/.kube/kind-ide-workspaces.kubeconfig
```

For the SPA with hot reload run `make run-webui` and, in a second terminal, `cd web && pnpm dev`
(http://localhost:5173).

`make dex-up` adds Dex as an OIDC provider with test users; `make dex-provider` does so without
switching the web UI, to set it up on the Settings page. `make gitea-up` starts a local Gitea
with Actions and a runner next to kind, with the private test repository `acme/images` at
https://gitea.127.0.0.1.nip.io:3443 and its tokens in the Secret `gitea-test` of the system
namespace, for trying the **Images** page; `make gitea-down` removes it.
`make s3-up` starts a local S3 server for trying **Backups**: endpoint, bucket and keys are in the
Secret `s3-test` of the system namespace; `make s3-down` removes it with the backups in it.
`KIND_BACKUP_CIDRS=192.168.1.5/32 make kind-deploy` lets backup Jobs reach an S3 server of your own
at a private address.

`make help` lists all targets.

## Releases

A version tag `vX.Y.Z` publishes a release ([ci.yml](.github/workflows/ci.yml), FP6-F-06): after
the tests and the end-to-end test, the images `ghcr.io/alirionx/ide-workspaces-{operator,webui,devbox-base}:X.Y.Z`,
the chart `oci://ghcr.io/alirionx/charts/ide-workspaces` and a GitHub release with the packaged
chart, its checksum and the release notes.

1. Run the release checks of [docs/maintenance.md](docs/maintenance.md#before-every-release):
   versions report, `make vulncheck`, `make image-scan`, `make secrets-scan`.
2. Set `version` and `appVersion` in `charts/ide-workspaces/Chart.yaml` to `X.Y.Z` and write
   `docs/release-notes/X.Y.Z.md` (changes, upgrade notes, known issues). Commit both.
3. Push the commit, then the tag: `git tag vX.Y.Z && git push origin vX.Y.Z`. CI refuses a tag
   that does not match `Chart.yaml` or has no release notes, before anything is published.
4. The first release of a new GHCR package (the chart) is private: set it to public once in the
   package settings.

## License

Apache License 2.0, see [LICENSE](LICENSE).
