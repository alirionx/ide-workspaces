#!/usr/bin/env bash
# Prints a field of an entry in versions.yaml (FP0-F-08).
#
# Usage: hack/version.sh <group>.<entry> [field]     field defaults to "version"
#   hack/version.sh cluster.envoy-gateway            -> v1.10.0
#   hack/version.sh kind.node-image image            -> kindest/node:v1.37.0@sha256:…
set -euo pipefail

key="${1:?usage: hack/version.sh <group>.<entry> [field]}"
field="${2:-version}"
group="${key%%.*}"
entry="${key#*.}"
file="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/versions.yaml"

value="$(awk -v group="${group}" -v entry="${entry}" -v field="${field}" '
  /^[^ #][^:]*:/ { g = $1; sub(/:$/, "", g); e = ""; next }
  /^  [^ #][^:]*:[[:space:]]*$/ { e = $1; sub(/:$/, "", e); next }
  g == group && e == entry && $0 ~ "^    " field ":" {
    v = $0; sub("^    " field ":[[:space:]]*", "", v); print v; exit
  }
' "${file}")"

if [[ -z "${value}" ]]; then
  echo "hack/version.sh: ${key} ${field} not found in versions.yaml" >&2
  exit 1
fi
printf '%s\n' "${value}"
