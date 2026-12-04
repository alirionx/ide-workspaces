#!/usr/bin/env bash
# Deletes the local kind cluster (`make kind-down`).
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kind

if kind get clusters 2>/dev/null | grep -qx "${KIND_CLUSTER}"; then
  log "Deleting kind cluster '${KIND_CLUSTER}'"
  kind delete cluster --name "${KIND_CLUSTER}" --kubeconfig "${KIND_KUBECONFIG}"
else
  log "kind cluster '${KIND_CLUSTER}' does not exist"
fi
rm -f "${KIND_KUBECONFIG}" "$(dirname "${KIND_KUBECONFIG}")/kind-${KIND_CLUSTER}-ca.crt"
