#!/usr/bin/env bash
# FP0-F-07: local kind cluster with Envoy Gateway and cert-manager (`make kind-up`).
#
# Idempotent: running it again keeps the cluster and only completes missing parts.
# Afterwards: export KUBECONFIG=.kube/kind-ide-workspaces.kubeconfig
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kind kubectl helm docker

# kind publishes the gateway on 127.0.0.1 (cluster.yaml), so only listeners on that address or on
# all addresses conflict; others, such as the outbound proxy of GitHub runners on 127.0.0.2:443,
# do not.
for port in 80 443; do
  conflict="^(127\\.0\\.0\\.1|0\\.0\\.0\\.0|\\*|\\[::\\]|\\[::ffff:127\\.0\\.0\\.1\\]):${port}\$"
  if ! kind get clusters 2>/dev/null | grep -qx "${KIND_CLUSTER}" &&
    ss -ltn 2>/dev/null | awk '{print $4}' | grep -qE "${conflict}"; then
    # Name the listener: with its process where sudo needs no password (CI), else without.
    { sudo -n ss -ltnp 2>/dev/null || ss -ltnp 2>/dev/null; } | p="${conflict}" awk 'NR == 1 || $4 ~ ENVIRON["p"]' >&2
    die "host port ${port} is in use on 127.0.0.1; the local gateway needs ports 80 and 443"
  fi
done

mkdir -p "$(dirname "${KIND_KUBECONFIG}")"
if kind get clusters 2>/dev/null | grep -qx "${KIND_CLUSTER}"; then
  log "kind cluster '${KIND_CLUSTER}' already exists"
  kind export kubeconfig --name "${KIND_CLUSTER}" --kubeconfig "${KIND_KUBECONFIG}" >/dev/null
else
  log "Creating kind cluster '${KIND_CLUSTER}'"
  kind create cluster --name "${KIND_CLUSTER}" --image "$(version kind.node-image image)" \
    --config "${ROOT_DIR}/hack/kind/cluster.yaml" --kubeconfig "${KIND_KUBECONFIG}" --wait 120s
fi

# Pods with their own user namespace (hostUsers: false, the Docker sidecar of ADR-0020) mount a
# fresh sysfs, which the kernel allows only if some sysfs in the mount namespace is fully visible.
# On hosts with DMI data (cloud VMs such as GitHub runners, not WSL) kind covers the DMI product
# files of /sys with bind mounts, and the mount fails with "error mounting sysfs ... operation not
# permitted" (kubernetes-sigs/kind#3436). Two places need a fix:
# - the node: an extra read-only sysfs satisfies the check for the pods' own sysfs. /run is a
#   tmpfs, so a restarted node loses it: run make kind-up again.
# - the containers: kind's createContainer hook covers the same files in every container, which
#   breaks the containers that rootless Docker starts inside the sidecar. The cluster has a single
#   node, so the distinct product UUID the hook provides is not needed; the hook only drains the
#   container state that runc passes on stdin.
log "Letting pods with their own user namespace mount sysfs"
for node in $(kind get nodes --name "${KIND_CLUSTER}"); do
  docker exec "${node}" sh -ec '
    dir=/run/ide-workspaces-userns-sysfs
    mkdir -p "$dir"
    mountpoint -q "$dir" || mount -t sysfs -o ro,nosuid,nodev,noexec sysfs "$dir"
    printf "#!/bin/sh\n# Disabled by ide-workspaces (hack/kind/up.sh).\ncat >/dev/null\n" \
      >/kind/bin/mount-product-files.sh'
done

CERT_MANAGER_VERSION="$(version cluster.cert-manager)"
log "Installing cert-manager ${CERT_MANAGER_VERSION}"
h upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --version "${CERT_MANAGER_VERSION}" \
  --namespace cert-manager --create-namespace \
  --set crds.enabled=true \
  --wait --timeout 5m >/dev/null

log "Creating the local CA (ClusterIssuer ide-workspaces-local-ca)"
k apply -f "${ROOT_DIR}/hack/kind/local-ca.yaml" >/dev/null
k -n cert-manager wait certificate/ide-workspaces-local-ca --for=condition=Ready --timeout 2m >/dev/null
CA_FILE="$(dirname "${KIND_KUBECONFIG}")/kind-${KIND_CLUSTER}-ca.crt"
k -n cert-manager get secret ide-workspaces-local-ca -o jsonpath='{.data.ca\.crt}' | base64 -d >"${CA_FILE}"

ENVOY_GATEWAY_VERSION="$(version cluster.envoy-gateway)"
log "Installing Envoy Gateway ${ENVOY_GATEWAY_VERSION}"
h upgrade --install envoy-gateway oci://docker.io/envoyproxy/gateway-helm \
  --version "${ENVOY_GATEWAY_VERSION}" \
  --namespace envoy-gateway-system --create-namespace \
  --wait --timeout 5m >/dev/null

log "Creating the GatewayClass ide-workspaces"
k apply -f "${ROOT_DIR}/hack/kind/envoy-proxy.yaml" >/dev/null
k wait gatewayclass/ide-workspaces --for=condition=Accepted --timeout 2m >/dev/null

log "Resolving *.${LOCAL_BASE_DOMAIN} to the gateway inside the cluster"
"${ROOT_DIR}/hack/kind/coredns.sh"

k create namespace "${SYSTEM_NAMESPACE}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Done."
cat <<INFO
    Kubeconfig:   export KUBECONFIG=${KIND_KUBECONFIG}
    Base domain:  ${LOCAL_BASE_DOMAIN} (https://app.${LOCAL_BASE_DOMAIN} after make kind-deploy)
    Local CA:     ${CA_FILE} (import it into the browser to trust the local certificates)
INFO
