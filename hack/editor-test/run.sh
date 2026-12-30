#!/usr/bin/env bash
# Checks the installation of VS Code extensions and settings into images (FP16-F-10, ADR-0023): runs
# the script of the build workflow (internal/webui/imagedef/editor.js) on the local base image and
# looks at the result in a running code-server. Run it with every new version of code-server.
# Needs Docker, access to Open VSX and the browser of the end-to-end test.
# Usage: hack/editor-test/run.sh [base image]
# shellcheck source=hack/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker jq node

base="${1:-ghcr.io/alirionx/ide-workspaces-devbox-base:latest}"
here="${ROOT_DIR}/hack/editor-test"
builtin_dir=/usr/lib/code-server/lib/vscode/extensions
name="ide-editor-test-$$"
work="$(mktemp -d)"
failed=0

cleanup() {
  docker rm -f "${name}-1" "${name}-2" "${name}-3" >/dev/null 2>&1 || true
  docker volume rm "${name}-2" "${name}-3" >/dev/null 2>&1 || true
  docker rmi "${name}:1" "${name}:2" >/dev/null 2>&1 || true
  rm -r "${work:?}"
}
trap cleanup EXIT

# build <base> <tag> <vscode customizations>
build() {
  local ctx="${work}/$2"
  mkdir -p "${ctx}"
  cp "${ROOT_DIR}/internal/webui/imagedef/editor.js" "${ROOT_DIR}/internal/webui/imagedef/tools.js" "${ctx}/"
  cp "${ROOT_DIR}/internal/webui/imagedef/editor.Dockerfile" "${ctx}/Dockerfile"
  printf '{"customizations": {"vscode": %s}}' "$3" > "${ctx}/devcontainer.json"
  build_image "${ctx}" --no-cache --build-arg "IMAGE=$1" --tag "${name}:$2" > "${work}/$2.log" 2>&1
}

# check <what> <actual> <expected>
check() {
  if [ "$2" = "$3" ]; then echo "  ok    $1: $2"; else echo "  FAIL  $1: $2, expected $3"; failed=1; fi
}

# probe <container> <image> [docker arguments]: opens the editor and prints what an extension sees.
# With TRUST=1 the user trusts every folder; without, extensions that need it stay off (ADR-0023).
probe() {
  local container="$1" image="$2" port
  shift 2
  docker run -d --name "${container}" -p 127.0.0.1::8080 -v "${here}/probe:${builtin_dir}/ide-test.probe:ro" "$@" "${image}" >/dev/null
  port="$(docker port "${container}" 8080/tcp | head -1 | cut -d: -f2)"
  for _ in $(seq 30); do curl -fs "http://127.0.0.1:${port}/healthz" >/dev/null && break; sleep 0.5; done
  if [ "${TRUST:-0}" = 1 ]; then
    docker exec "${container}" sed -i 's/\("security.workspace.trust.enabled": \)true/\1false/' \
      /home/coder/.local/share/code-server/User/settings.json
  fi
  node "${here}/open.mjs" "${port}"
  docker exec "${container}" cat /tmp/probe.json
}

log "Building images with extensions and settings"
build "${base}" 1 '{"extensions": ["redhat.vscode-yaml@1.15.0"],
  "settings": {"workbench.colorTheme": "Solarized Light", "editor.fontSize": 21, "[yaml]": {"editor.tabSize": 7}, "http.proxy": "http://proxy.invalid"}}' \
  || { cat "${work}/1.log"; die "the first image could not be built"; }
# An image on top of the first one: another version of the extension, another setting.
build "${name}:1" 2 '{"extensions": ["redhat.vscode-yaml@1.18.0", "ms-kubernetes-tools.vscode-kubernetes-tools"],
  "settings": {"editor.wordWrap": "on", "editor.fontSize": 22}}' \
  || { cat "${work}/2.log"; die "the second image could not be built"; }

log "Checking the failure of a missing extension"
if build "${base}" missing '{"extensions": ["ms-python.vscode-pylance"]}'; then rc=0; else rc=1; fi
check "build with a missing extension fails" "${rc}" 1
check "its log names the extension" "$(grep -q "ms-python.vscode-pylance' not found" "${work}/missing.log" && echo yes)" yes

log "Checking files and owners"
check "files of root in the home" "$(docker run --rm --entrypoint find "${name}:2" /home/coder -user root | wc -l)" 0
check "directories of the extension" "$(docker run --rm --entrypoint ls "${name}:2" "${builtin_dir}" | grep -c '^redhat.vscode-yaml-')" 1
check "leftovers" "$(docker run --rm --entrypoint ls "${name}:2" /tmp | wc -l)" 0
check "user" "$(docker image inspect -f '{{.Config.User}}' "${name}:2")" 1000:1000

log "Checking the running editor: a new home, one with a newer and one with an older version"
docker run --rm -v "${name}-2:/home/coder" "${base}" code-server --install-extension redhat.vscode-yaml@2.0.0 >/dev/null 2>&1 &
docker run --rm -v "${name}-3:/home/coder" "${base}" sh -c \
  'code-server --install-extension redhat.vscode-yaml@1.14.0 && sed -i "s/^{/{\"editor.fontSize\": 11,/" ~/.local/share/code-server/User/settings.json' >/dev/null 2>&1 &
wait
TRUST=1 probe "${name}-1" "${name}:2" > "${work}/new.json" &
probe "${name}-2" "${name}:1" -v "${name}-2:/home/coder" > "${work}/newer.json" &
probe "${name}-3" "${name}:1" -v "${name}-3:/home/coder" > "${work}/older.json" &
wait
get() { jq -r "$2" "${work}/$1.json"; }
kubernetes='.extensions | has("ms-kubernetes-tools.vscode-kubernetes-tools")'
yaml='.extensions["redhat.vscode-yaml"]'
check "new home: extension" "$(get new "${yaml}.version")" 1.18.0
check "new home: extension comes from the image" "$(get new "${yaml}.path | startswith(\"${builtin_dir}/\")")" true
check "new home: second extension is there" "$(get new "${kubernetes}")" true
check "new home: extensions in the home" "$(docker exec "${name}-1" sh -c 'ls ~/.local/share/code-server/extensions | grep -vc "^extensions.json$"' || true)" 0
check "new home: setting" "$(get new .values.wordWrap)" on
check "new home: setting of the first image is kept" "$(get new .values.theme)" "Solarized Light"
check "new home: setting of the second image wins" "$(get new .values.fontSize)" 22
check "new home: setting for a language" "$(get new .values.yamlTabSize)" 7
check "new home: application-wide setting has no effect" "$(get new .values.proxy)" ""
check "newer version in the home wins" "$(get newer "${yaml}.version")" 2.0.0
check "older version in the home is not used" "$(get older "${yaml}.version")" 1.15.0
check "older version in the home is kept" "$(docker exec "${name}-3" sh -c 'ls ~/.local/share/code-server/extensions | grep -c vscode-yaml-1.14.0')" 1
check "setting of the user wins" "$(get older .values.fontSize)" 11
check "setting of the image" "$(get older .values.theme)" "Solarized Light"

[ "${failed}" = 0 ] || die "extensions or settings do not work as ADR-0023 expects"
log "Extensions and settings work with $(docker run --rm --entrypoint code-server "${base}" --version 2>/dev/null | tail -1)"
