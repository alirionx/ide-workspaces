#!/usr/bin/env bash
# Scans container images for known vulnerabilities with Trivy (`make image-scan`, ADR-0016).
# The images are handed to Trivy as archives (docker save), so the container needs no access to
# the Docker socket. Reports HIGH and CRITICAL findings; exit code 1 only for findings with a
# fixed version available (a rebuild or an update helps).
#
# Usage: hack/image-scan.sh <image>...      e.g. the images of `make docker-build docker-build-devbox docker-build-dockerd`
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require docker
[[ $# -gt 0 ]] || die "usage: hack/image-scan.sh <image>..."

trivy="aquasec/trivy:$(version tools.trivy)"
cache="${XDG_CACHE_HOME:-${HOME}/.cache}/ide-workspaces/trivy"
mkdir -p "${cache}"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

status=0
for image in "$@"; do
  log "${image}"
  docker image inspect "${image}" >/dev/null 2>&1 || die "${image} is not built; run make docker-build docker-build-devbox docker-build-dockerd"
  docker save "${image}" -o "${work}/image.tar"
  chmod 644 "${work}/image.tar"
  docker run --rm -v "${work}:/work:ro" -v "${cache}:/root/.cache/trivy" "${trivy}" image \
    --quiet --input /work/image.tar --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 \
    || status=1
  rm -f "${work}/image.tar"
done
exit "${status}"
