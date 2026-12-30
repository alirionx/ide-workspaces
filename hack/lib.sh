#!/usr/bin/env bash
# Shared helpers for the scripts in hack/.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export ROOT_DIR

KIND_CLUSTER="${KIND_CLUSTER:-ide-workspaces}"
# A kubeconfig of its own, so the scripts never touch another cluster (FP0-F-07).
KIND_KUBECONFIG="${KIND_KUBECONFIG:-${ROOT_DIR}/.kube/kind-${KIND_CLUSTER}.kubeconfig}"
KIND_CONTEXT="kind-${KIND_CLUSTER}"
# Local base domain: nip.io resolves every name below 127.0.0.1.nip.io to 127.0.0.1, also on the
# second level (checked 2026-12-04, docs/requirements.md FP0-F-07).
LOCAL_BASE_DOMAIN="${LOCAL_BASE_DOMAIN:-ide-workspace.127.0.0.1.nip.io}"
SYSTEM_NAMESPACE="${SYSTEM_NAMESPACE:-ide-workspaces-system}"
export KIND_CLUSTER KIND_KUBECONFIG KIND_CONTEXT LOCAL_BASE_DOMAIN SYSTEM_NAMESPACE

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

require() {
  local tool
  for tool in "$@"; do
    command -v "${tool}" >/dev/null 2>&1 || die "${tool} is required but not installed"
  done
}

# version <group>.<entry> [field] – a pinned version from versions.yaml (NF-24).
version() { "${ROOT_DIR}/hack/version.sh" "$@"; }

# Wrappers that always use the kind cluster's kubeconfig and context.
k() { kubectl --kubeconfig "${KIND_KUBECONFIG}" --context "${KIND_CONTEXT}" "$@"; }
h() { helm --kubeconfig "${KIND_KUBECONFIG}" --kube-context "${KIND_CONTEXT}" "$@"; }

# backup_cidrs [<address of the local S3 server>] prints backups.allowedCIDRs for helm --set: that
# address and those of KIND_BACKUP_CIDRS (comma-separated), such as an S3 server in the home network.
backup_cidrs() {
  local cidrs="${1:+$1/32}" extra="${KIND_BACKUP_CIDRS:-}"
  printf '{%s}' "${cidrs}${cidrs:+${extra:+,}}${extra}"
}

# build_image <context directory> <docker buildx build arguments...>: builds with BuildKit in the
# Docker daemon, as the build workflow of images does, also where the local client has no buildx.
build_image() {
  local context="$1" cli
  shift
  cli="$(sed -n 's/^ARG DOCKER_CLI_IMAGE=//p' "${ROOT_DIR}/images/devbox-base/Dockerfile")"
  docker run --rm -v /var/run/docker.sock:/var/run/docker.sock -v "${context}:/context:ro" "${cli}" \
    docker buildx build --builder default --progress plain "$@" /context
}
