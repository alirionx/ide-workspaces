# ide-workspaces

Lightweight, self-hosted browser-based development environments on Kubernetes: one `Workspace`
custom resource is one code-server with a terminal and its own persistent home, reachable at its
own HTTPS subdomain. A web UI manages users and workspaces. Kubernetes resources only, no database.

> Status: in development towards release 0.1.0. See [docs/requirements.md](docs/requirements.md)
> for the specification and the feature packs, and [docs/adr/](docs/adr/README.md) for decisions.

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

`make help` lists all targets.

## License

Apache License 2.0, see [LICENSE](LICENSE).
