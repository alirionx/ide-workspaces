# Version report

Generated on 2026-12-31 by `make versions-report` (Renovate 45.20.7, lookups only). How to update: [maintenance.md](maintenance.md).

## versions.yaml

22 entries, 10 with a newer version.

| Entry | Current | Newest | Update |
| --- | --- | --- | --- |
| backups.versitygw | v1.12.0 | – | up to date |
| cluster.cert-manager | v1.21.3 | v1.22.0 | **minor** |
| cluster.dex | v2.46.1 | – | up to date |
| cluster.envoy-gateway | v1.10.0 | v1.10.1 | **patch** |
| images.actions-checkout | v7.0.1 | – | up to date |
| images.actions-setup-node | v7.2.0 | – | up to date |
| images.devcontainer-cli | 0.92.0 | 0.93.0 | **minor** |
| images.docker-setup-buildx | v4.4.1 | – | up to date |
| images.gitea | 28.4.0 | 29.0.0 | **major** (released 2 days ago; wait for the minimum release age) |
| images.gitea-runner | 6.2.0 | 6.2.1 | **patch** |
| images.mise | v2026.12.20 | v2026.12.22 | **patch** (released 0 days ago; wait for the minimum release age) |
| kind.cli | v0.33.0 | – | up to date |
| kind.node-image | v1.37.0 | – | up to date |
| tools.controller-tools | v0.23.0 | – | up to date |
| tools.gitleaks | v8.30.1 | – | up to date |
| tools.golangci-lint | v2.15.0 | v2.16.0 | **minor** |
| tools.govulncheck | v1.10.0 | v1.11.0 | **minor** |
| tools.kubebuilder | v4.16.0 | – | up to date |
| tools.renovate | 45.20.7 | 45.60.3 | **minor** (released recently; wait for the minimum release age) |
| tools.trivy | 0.77.0 | – | up to date |
| workspace.code-server | v4.149.0 | v4.151.0 | **minor** |
| workspace.sysbox | v0.7.2 | – | up to date |

## Go modules

5 of 13 with a newer version. Change in `go.mod`: `make deps-update` for patches, `go get <module>@<version>` for the rest.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| k8s.io/api | require | go.mod | v0.37.4 | v0.38.0 | **minor** |
| k8s.io/apimachinery | require | go.mod | v0.37.4 | v0.38.0 | **minor** |
| k8s.io/client-go | require | go.mod | v0.37.4 | v0.38.0 | **minor** |
| sigs.k8s.io/gateway-api | require | go.mod | v1.6.3 | v1.7.1 | **minor** |
| k8s.io/utils | require | go.mod | v0.0.0-20260626114624-be93311217bd | v0.0.0-20261228143213-df350c747765 | **digest** (released 2 days ago; wait for the minimum release age) |

## npm packages

4 of 28 with a newer version. Change in `web/package.json`: `make deps-update` within the ranges, `pnpm up --latest <package>` for majors.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| @fontsource-variable/inter | dependencies | web/package.json | 5.3.2 | ^6.0.0 | **major** |
| typescript-eslint | devDependencies | web/package.json | 8.77.0 | 8.79.0 | **minor** (released 2 days ago; wait for the minimum release age) |
| vue-tsc | devDependencies | web/package.json | 3.4.4 | 3.4.5 | **patch** |
| vuetify | dependencies | web/package.json | 4.4.2 | 4.4.3 | **patch** (released 0 days ago; wait for the minimum release age) |

## Base images

2 of 4 with a newer version. Change in the `ARG` and `FROM` lines of the Dockerfile named.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| docker | stage | images/devbox-base/Dockerfile | 29.10.1-cli | 29.10.2-cli | **patch** (released recently; wait for the minimum release age) |
| docker | final | images/dockerd/Dockerfile | 29.10.1-dind-rootless | 29.10.2-dind-rootless | **patch** (released recently; wait for the minimum release age) |

## GitHub Actions

1 of 12 with a newer version. Change in the `uses:` line, digest and version comment together.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| golangci/golangci-lint-action | action | .github/workflows/ci.yml | v9.3.0 | v10.0.0 | **major** |
