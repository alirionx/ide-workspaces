#!/usr/bin/env bash
# Copies the generated CRDs and the operator's RBAC rules into the Helm chart (called by
# `make manifests`), so config/ stays the single generated source and the chart never drifts.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

chart=charts/ide-workspaces

mkdir -p "${chart}/crds"
find "${chart}/crds" -name '*.yaml' -delete
if compgen -G "config/crd/bases/*.yaml" >/dev/null; then
  cp config/crd/bases/*.yaml "${chart}/crds/"
fi

mkdir -p "${chart}/files"
if [[ -f config/rbac/role.yaml ]]; then
  cp config/rbac/role.yaml "${chart}/files/operator-role.yaml"
else
  rm -f "${chart}/files/operator-role.yaml"
fi
