#!/usr/bin/env bash
# Writes the list of command-line tools for images (FP19-F-08, ADR-0030) from the registry of the
# mise version in versions.yaml, and that version with its checksums into the script of the build
# workflow. Only tools with a ready-made program are listed: no language runtimes, plugins or
# packages, and none that would replace a program of the platform.
# Usage: hack/tools-list.sh   (needs Linux and access to GitHub)
# shellcheck source=hack/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
require curl jq sha256sum

dir="${ROOT_DIR}/internal/webui/imagedef"
version="$("${ROOT_DIR}/hack/version.sh" images.mise)"
x64="$("${ROOT_DIR}/hack/version.sh" images.mise sha256-x64)"
arm64="$("${ROOT_DIR}/hack/version.sh" images.mise sha256-arm64)"
case "$(uname -m)" in
  x86_64) arch=x64 sum="${x64}" ;;
  aarch64 | arm64) arch=arm64 sum="${arm64}" ;;
  *) die "mise has no program for $(uname -m)" ;;
esac

work="$(mktemp -d)"
trap 'rm -r "${work:?}"' EXIT
log "Reading the registry of mise ${version}"
curl -fsSL --retry 3 -o "${work}/mise" "https://github.com/jdx/mise/releases/download/${version}/mise-${version}-linux-${arch}"
echo "${sum}  ${work}/mise" | sha256sum --check --quiet || die "the checksum of mise differs from versions.yaml"
chmod +x "${work}/mise"
(cd "${work}" && env -i HOME="${work}" PATH="${PATH}" ./mise registry --json) > "${work}/registry.json"

# One tool per line keeps the diff of an update readable.
jq -r --arg version "${version}" '
  def binary: any(.backends[]; test("^(aqua|github|gitlab|http):"));
  def runtime: any(.backends[]; startswith("core:"));
  def platform: any(.bins[]?, .short; IN("docker", "code-server", "tini", "ide-entrypoint"));
  # The registry repeats a tool under each of its aliases; the original is not its own alias.
  def original: .short as $name | any(.aliases[]?; . == $name) | not;
  [.[] | select(original and binary and (runtime | not) and (platform | not))
    | {name: .short, aliases: (.aliases // []), programs: (.bins // []), description: (.description // "")}]
  | sort_by(.name)
  | "{\"mise\": \($version | tojson), \"tools\": [\n" + (map(tojson) | join(",\n")) + "\n]}"
' "${work}/registry.json" > "${dir}/tools.json"

sed -i -E \
  -e "s/^(  version: ').*(',)$/\1${version}\2/" \
  -e "s/^(  x64: ').*(',)$/\1${x64}\2/" \
  -e "s/^(  arm64: ').*(',)$/\1${arm64}\2/" "${dir}/tools.js"
log "$(jq '.tools | length' "${dir}/tools.json") tools in internal/webui/imagedef/tools.json"
