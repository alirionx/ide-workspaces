#!/usr/bin/env bash
# Loads the locally built images into kind and installs the chart (`make kind-deploy`).
#
# Usage: hack/kind/deploy.sh <operator image> <webui image> [<devbox image>]
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kind helm kubectl

operator_image="${1:?operator image}"
webui_image="${2:?webui image}"
images=("${operator_image}" "${webui_image}")
# The base workspace image: the chart's template "base" uses the built tag, the sample templates
# in config/samples its :latest tag.
template_args=()
if [[ -n "${3:-}" ]]; then
  docker tag "$3" "${3%:*}:latest"
  images+=("$3" "${3%:*}:latest")
  template_args=(--set workspaceTemplates.base.image.repository="${3%:*}" --set-string workspaceTemplates.base.image.tag="${3##*:}")
fi

log "Loading images into kind"
kind load docker-image --name "${KIND_CLUSTER}" "${images[@]}" >/dev/null

# OIDC sign-in through the local Dex once `make dex-up` has run (hack/kind/dex.sh).
oidc_args=()
if k -n "${SYSTEM_NAMESPACE}" get secret ide-workspaces-oidc >/dev/null 2>&1; then
  oidc_args=(-f "${ROOT_DIR}/hack/kind/dex-values.yaml" --set webui.oidc.issuer="https://app.${LOCAL_BASE_DOMAIN}/dex")
fi

# Before FP-6 the template "base" was applied from config/samples; let Helm adopt it instead of
# refusing to install over it. --force-conflicts below takes over the fields kubectl set, and
# reverts edits made with kubectl to objects of the chart, as an upgrade should.
if k get workspacetemplate base >/dev/null 2>&1 &&
  [[ -z "$(k get workspacetemplate base -o jsonpath='{.metadata.annotations.meta\.helm\.sh/release-name}')" ]]; then
  log "Handing the template base over to Helm"
  k label workspacetemplate base app.kubernetes.io/managed-by=Helm --overwrite >/dev/null
  k annotate workspacetemplate base meta.helm.sh/release-name=ide-workspaces \
    meta.helm.sh/release-namespace="${SYSTEM_NAMESPACE}" --overwrite >/dev/null
fi

log "Installing the chart into ${SYSTEM_NAMESPACE}"
h upgrade --install ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" \
  --namespace "${SYSTEM_NAMESPACE}" --create-namespace --force-conflicts \
  -f "${ROOT_DIR}/hack/kind/values.yaml" --set baseDomain="${LOCAL_BASE_DOMAIN}" \
  --set operator.image.repository="${operator_image%:*}" --set-string operator.image.tag="${operator_image##*:}" \
  --set webui.image.repository="${webui_image%:*}" --set-string webui.image.tag="${webui_image##*:}" \
  --set operator.image.pullPolicy=Never --set webui.image.pullPolicy=Never \
  "${template_args[@]}" "${oidc_args[@]}" --wait --timeout 3m
