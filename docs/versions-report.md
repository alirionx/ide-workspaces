# Version report

Generated on 2026-12-08 by `make versions-report` (Renovate 45.20.7, lookups only). How to update: [maintenance.md](maintenance.md).

## versions.yaml

13 entries, 2 with a newer version.

| Entry | Current | Newest | Update |
| --- | --- | --- | --- |
| cluster.cert-manager | v1.20.5 | v1.21.3 | **minor** |
| cluster.dex | v2.46.1 | – | up to date |
| cluster.envoy-gateway | v1.10.0 | – | up to date |
| kind.cli | v0.33.0 | – | up to date |
| kind.node-image | v1.37.0 | – | up to date |
| tools.controller-tools | v0.23.0 | – | up to date |
| tools.gitleaks | v8.30.1 | – | up to date |
| tools.golangci-lint | v2.15.0 | – | up to date |
| tools.govulncheck | v1.10.0 | – | up to date |
| tools.kubebuilder | v4.16.0 | – | up to date |
| tools.renovate | 45.20.7 | – | up to date |
| tools.trivy | 0.77.0 | – | up to date |
| workspace.code-server | v4.146.0 | v4.149.0 | **minor** (released 1 days ago; wait for the minimum release age) |

## Go modules

6 of 13 with a newer version. Change in `go.mod`: `make deps-update` for patches, `go get <module>@<version>` for the rest.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| sigs.k8s.io/gateway-api | require | go.mod | v1.6.1 | v1.7.0 | **minor** |
| k8s.io/api | require | go.mod | v0.37.0 | v0.37.3 | **patch** |
| k8s.io/apimachinery | require | go.mod | v0.37.0 | v0.37.3 | **patch** |
| k8s.io/client-go | require | go.mod | v0.37.0 | v0.37.3 | **patch** |
| sigs.k8s.io/controller-runtime | require | go.mod | v0.25.0 | v0.25.3 | **patch** |
| k8s.io/utils | require | go.mod | v0.0.0-20260626114624-be93311217bd | v0.0.0-20261203222508-229abab9d2c4 | **digest** |

## npm packages

5 of 27 with a newer version. Change in `web/package.json`: `make deps-update` within the ranges, `pnpm up --latest <package>` for majors.

| Name | Type | File | Current | Newest | Update |
| --- | --- | --- | --- | --- | --- |
| eslint-config-prettier | devDependencies | web/package.json | 10.1.9 | 10.2.0 | **minor** (released 0 days ago; wait for the minimum release age) |
| typescript-eslint | devDependencies | web/package.json | 8.74.0 | 8.75.0 | **minor** (released 0 days ago; wait for the minimum release age) |
| vue-tsc | devDependencies | web/package.json | 3.3.14 | 3.4.0 | **minor** |
| @fontsource-variable/inter | dependencies | web/package.json | 5.3.0 | 5.3.1 | **patch** (released 1 days ago; wait for the minimum release age) |
| vite | devDependencies | web/package.json | 8.4.1 | 8.4.2 | **patch** (released 0 days ago; wait for the minimum release age) |

## Base images

All 2 up to date.

## GitHub Actions

All 12 up to date.
