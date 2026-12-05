#!/usr/bin/env bash
# Loads the locally built images into kind and installs the chart (`make kind-deploy`).
#
# Usage: hack/kind/deploy.sh <operator image> <webui image> [<devbox image>]
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kind helm

operator_image="${1:?operator image}"
webui_image="${2:?webui image}"
images=("${operator_image}" "${webui_image}")
# The base workspace image; the sample template (config/samples) references its :latest tag.
if [[ -n "${3:-}" ]]; then
  docker tag "$3" "${3%:*}:latest"
  images+=("$3" "${3%:*}:latest")
fi

log "Loading images into kind"
kind load docker-image --name "${KIND_CLUSTER}" "${images[@]}" >/dev/null

log "Installing the chart into ${SYSTEM_NAMESPACE}"
h upgrade --install ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" \
  --namespace "${SYSTEM_NAMESPACE}" --create-namespace \
  -f "${ROOT_DIR}/hack/kind/values.yaml" --set baseDomain="${LOCAL_BASE_DOMAIN}" \
  --set operator.image.repository="${operator_image%:*}" --set operator.image.tag="${operator_image##*:}" \
  --set webui.image.repository="${webui_image%:*}" --set webui.image.tag="${webui_image##*:}" \
  --set operator.image.pullPolicy=Never --set webui.image.pullPolicy=Never \
  --wait --timeout 3m
