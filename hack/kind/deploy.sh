#!/usr/bin/env bash
# Loads the locally built images into kind and installs the chart (`make kind-deploy`).
#
# Usage: hack/kind/deploy.sh <operator image> <webui image> [<devbox image> [<dockerd image>]]
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kind helm kubectl curl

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
# The Docker sidecar of templates with Docker (images/dockerd, ADR-0020).
docker_args=()
if [[ -n "${4:-}" ]]; then
  images+=("$4")
  docker_args=(--set operator.dockerImage.repository="${4%:*}" --set-string operator.dockerImage.tag="${4##*:}")
fi

log "Loading images into kind"
kind load docker-image --name "${KIND_CLUSTER}" "${images[@]}" >/dev/null

# OIDC sign-in through the local Dex once `make dex-up` has run (hack/kind/dex.sh).
oidc_args=()
if k -n "${SYSTEM_NAMESPACE}" get secret ide-workspaces-oidc >/dev/null 2>&1; then
  oidc_args=(-f "${ROOT_DIR}/hack/kind/dex-values.yaml" --set webui.oidc.issuer="https://app.${LOCAL_BASE_DOMAIN}/dex")
fi

# The web UI trusts the local CA for the Gitea of `make gitea-up` (hack/kind/gitea.sh).
image_args=()
if k -n "${SYSTEM_NAMESPACE}" get secret gitea-test >/dev/null 2>&1; then
  image_args=(--set imageManagement.caSecret.name=local-ca)
fi

# The backup Jobs reach and trust the S3 server of `make s3-up` (hack/kind/s3.sh).
backup_args=()
s3_address="$(k -n "${SYSTEM_NAMESPACE}" get secret s3-test -o 'jsonpath={.data.address}' 2>/dev/null | base64 -d || true)"
if [[ -n "${s3_address}" ]]; then
  backup_args=(--set backups.caSecret.name=local-ca)
fi
if [[ -n "${s3_address}${KIND_BACKUP_CIDRS:-}" ]]; then
  backup_args+=(--set "backups.allowedCIDRs=$(backup_cidrs "${s3_address}")")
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

# Helm installs CRDs only with the first install, never on upgrades; apply them first, as the
# upgrade guide does (docs/install.md), so new resources such as ImageRepository exist.
log "Applying the CRDs"
k apply --server-side --force-conflicts -f "${ROOT_DIR}/charts/ide-workspaces/crds/" >/dev/null

log "Installing the chart into ${SYSTEM_NAMESPACE}"
h upgrade --install ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" \
  --namespace "${SYSTEM_NAMESPACE}" --create-namespace --force-conflicts \
  -f "${ROOT_DIR}/hack/kind/values.yaml" --set baseDomain="${LOCAL_BASE_DOMAIN}" \
  --set operator.image.repository="${operator_image%:*}" --set-string operator.image.tag="${operator_image##*:}" \
  --set webui.image.repository="${webui_image%:*}" --set-string webui.image.tag="${webui_image##*:}" \
  --set operator.image.pullPolicy=Never --set webui.image.pullPolicy=Never \
  "${template_args[@]}" "${docker_args[@]}" "${oidc_args[@]}" "${image_args[@]}" "${backup_args[@]}" --wait --timeout 3m

# Helm waits for the pods only. The Gateway needs the certificate and Envoy its listeners before
# https://app.<base domain> answers; wait for that, so the end-to-end test can start right away.
log "Waiting for the certificate, the Gateway and the app"
k -n "${SYSTEM_NAMESPACE}" wait certificate --all --for=condition=Ready --timeout=3m >/dev/null
k -n "${SYSTEM_NAMESPACE}" wait gateway ide-workspaces --for=condition=Programmed --timeout=3m >/dev/null
ca_file="$(dirname "${KIND_KUBECONFIG}")/kind-${KIND_CLUSTER}-ca.crt"
for _ in $(seq 60); do
  if curl -fsS -o /dev/null --max-time 5 --cacert "${ca_file}" "https://app.${LOCAL_BASE_DOMAIN}/healthz"; then
    log "https://app.${LOCAL_BASE_DOMAIN} is ready"
    exit 0
  fi
  sleep 2
done
die "https://app.${LOCAL_BASE_DOMAIN} did not answer within two minutes"
