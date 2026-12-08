# Images of ide-workspaces (FP0-F-04): `--target operator` and `--target webui`.
# Base image versions live here (versions.yaml, header); Renovate updates them.
ARG NODE_IMAGE=node:26-alpine
ARG GO_IMAGE=golang:1.27.4
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian13:nonroot

# ---- SPA -----------------------------------------------------------------------------------------
FROM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
# Node 26 ships without Corepack: install the pnpm version pinned in packageManager.
RUN npm install --global --no-fund --no-audit "$(node -p 'require("./package.json").packageManager')" \
    && pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# ---- Go binaries ---------------------------------------------------------------------------------
FROM ${GO_IMAGE} AS builder
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN for cmd in operator webui; do \
      CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath \
        -ldflags "-s -w -X github.com/alirionx/ide-workspaces/internal/version.Version=${VERSION} -X github.com/alirionx/ide-workspaces/internal/version.Commit=${COMMIT}" \
        -o /out/${cmd} ./cmd/${cmd}; \
    done

# ---- Runtime images ------------------------------------------------------------------------------
FROM ${RUNTIME_IMAGE} AS operator
LABEL org.opencontainers.image.source="https://github.com/alirionx/ide-workspaces" \
      org.opencontainers.image.description="ide-workspaces operator" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=builder /out/operator /operator
USER 65532:65532
ENTRYPOINT ["/operator"]

FROM ${RUNTIME_IMAGE} AS webui
LABEL org.opencontainers.image.source="https://github.com/alirionx/ide-workspaces" \
      org.opencontainers.image.description="ide-workspaces web UI" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=builder /out/webui /webui
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/webui"]
