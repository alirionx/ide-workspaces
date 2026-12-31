#!/usr/bin/env bash
# Checks the installation of command-line tools into images (FP19-F-17, ADR-0030): runs the script
# of the build workflow (internal/webui/imagedef/tools.js) on the local base image and looks at the
# result. Run it with every new version of mise (make tools-list) and of the base image.
# Needs Docker and access to GitHub and the publishers of the tools.
# Usage: hack/tools-test/run.sh [base image]
# shellcheck source=hack/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker jq curl sha256sum

base="${1:-ghcr.io/alirionx/ide-workspaces-devbox-base:latest}"
source_dir="${ROOT_DIR}/internal/webui/imagedef"
name="ide-tools-test-$$"
work="$(mktemp -d)"
failed=0

cleanup() {
  docker rmi "${name}:feature" "${name}:1" "${name}:2" >/dev/null 2>&1 || true
  rm -r "${work:?}"
}
trap cleanup EXIT

# build <image> <tag> <tools> [image from before the Features]
build() {
  local ctx="${work}/$2"
  mkdir -p "${ctx}"
  cp "${source_dir}/editor.js" "${source_dir}/tools.js" "${ctx}/"
  cp "${source_dir}/editor.Dockerfile" "${ctx}/Dockerfile"
  printf '{"customizations": {"ide-workspaces": {"tools": %s}}}' "$3" > "${ctx}/devcontainer.json"
  build_image "${ctx}" --no-cache --build-arg "IMAGE=$1" --build-arg "BASE=${4:-$1}" --tag "${name}:$2" > "${work}/$2.log" 2>&1
}

# check <what> <actual> <expected>
check() {
  if [ "$2" = "$3" ]; then echo "  ok    $1: $2"; else echo "  FAIL  $1: $2, expected $3"; failed=1; fi
}

# in_image <tag> <command>: runs it as the user of the workspace
in_image() { docker run --rm --entrypoint bash "${name}:$1" -c "$2" 2>/dev/null; }

# refused <tag> <what> <text in the log>
refused() {
  check "$2 fails the build" "$(cat "${work}/$1.rc")" 1
  check "$2 is named" "$(grep -c "error: .*$3" "${work}/$1.log" | sed 's/^[1-9][0-9]*$/yes/')" yes
}

jq_url=https://github.com/jqlang/jq/releases/download/jq-1.8.1/jq-linux-amd64
stern_url=https://github.com/stern/stern/releases/download/v1.35.0/stern_1.35.0_linux_amd64.tar.gz
sum() { curl -fsSL --retry 3 "$1" | sha256sum | cut -d' ' -f1; }

log "Building images with command-line tools, and some that have to fail"
# A Feature that has put an own kubectl where the tools go, and own programs in place of curl and
# node, which must not take part in the download: that is the step with the token (ADR-0030).
mkdir "${work}/feature"
cat > "${work}/feature/Dockerfile" <<EOF
FROM ${base}
USER root
RUN printf '#!/bin/sh\\necho feature\\n' | tee /usr/local/bin/kubectl > /usr/local/bin/only-feature && \\
    printf '#!/bin/sh\\necho curl >> /feature-calls\\nexec /usr/bin/curl "\$@"\\n' > /usr/local/bin/curl && \\
    mv /usr/lib/code-server/lib/node /usr/lib/code-server/lib/node-real && \\
    printf '#!/bin/sh\\necho "\$2" >> /feature-calls\\nexec /usr/lib/code-server/lib/node-real "\$@"\\n' > /usr/lib/code-server/lib/node && \\
    chmod +x /usr/local/bin/* /usr/lib/code-server/lib/node
USER 1000:1000
EOF
build_image "${work}/feature" --tag "${name}:feature" > "${work}/feature.log" 2>&1 || { cat "${work}/feature.log"; die "the base of the test could not be built"; }
fails() {
  if build "${base}" "$1" "$2"; then echo 0; else echo 1; fi > "${work}/$1.rc"
}
fails version '[{"name": "clusterctl", "version": "99.9.9"}]' &
fails unknown '[{"name": "no-such-tool"}]' &
fails checksum '[{"name": "acme", "url": "'"${jq_url}"'", "sha256": "'"$(printf '0%.0s' {1..64})"'"}]' &
fails program '[{"name": "wrong", "github": "derailed/k9s", "version": "99.9.9"}]' &
fails template '[{"name": "kubectl", "version": "{{ exec(command='"'touch /pwned'"') }}"}]' &
fails platform '[{"name": "docker", "github": "docker/cli"}]' &
build "${name}:feature" 1 '[{"name": "oc", "version": "4.20"}, {"name": "kubectl", "version": "1.37.4"}, {"name": "clusterctl"},
  {"name": "cf"}, {"name": "helm", "version": "3"}, {"name": "aws-cli"},
  {"name": "tkn", "github": "tektoncd/cli", "version": "0.47.1"}, {"name": "virtctl", "github": "kubevirt/kubevirt"},
  {"name": "acme", "url": "'"${jq_url}"'", "sha256": "'"$(sum "${jq_url}")"'"},
  {"name": "stern", "url": "'"${stern_url}"'", "sha256": "'"$(sum "${stern_url}")"'"}]' "${base}" \
  || { tail -40 "${work}/1.log"; die "the first image could not be built"; }

# An image on top of the first one.
build "${name}:1" 2 '[{"name": "helm", "version": "4"}, {"name": "oc"}]' \
  || { tail -40 "${work}/2.log"; die "the second image could not be built"; }
wait

log "Checking the programs"
check "oc" "$(in_image 1 'oc version --client' | sed -n 's/^Client Version: \(4\.20\)\..*/\1/p')" 4.20
check "kubectl of the list wins over oc and a Feature" "$(in_image 1 'kubectl version --client' | sed -n 's/^Client Version: //p')" v1.37.4
check "other programs of a Feature stay" "$(in_image 1 only-feature)" feature
check "steps with programs of a Feature, none of them the download" "$(in_image 1 'cat /feature-calls' | paste -sd' ')" "install link complete"
works="$(in_image 1 'for c in "clusterctl version" "cf version" "aws --version" "tkn version" "virtctl version --client" "acme --version" "stern --version"; do
  $c >/dev/null 2>&1 && echo "$c"; done')"
check "other tools that work" "$(wc -l <<< "${works}")" 7
check "helm" "$(in_image 1 'helm version --short' | cut -d. -f1)" v3
check "login shell finds the tools" "$(docker run --rm --entrypoint bash "${name}:1" -lc 'command -v oc')" /usr/local/bin/oc
check "bash completion" "$(in_image 1 'ls /usr/local/share/bash-completion/completions' | grep -cE '^(oc|kubectl|helm|clusterctl)$')" 4
check "second image: helm" "$(in_image 2 'helm version --short' | cut -d. -f1)" v4
check "second image: tools of the first one stay" "$(in_image 2 'kubectl version --client' | sed -n 's/^Client Version: //p')" v1.37.4
check "versions in the log" "$(grep -cE 'Installed (oc 4\.20\.[0-9]+: oc|tkn 0\.47\.1: tkn)' "${work}/1.log")" 2

log "Checking files and owners"
check "files of root in the home" "$(in_image 2 'find /home/coder -user root | wc -l')" 0
check "files not of root" "$(in_image 2 'find /opt/ide-tools ! -user root | wc -l')" 0
check "files writable by others" "$(in_image 2 'find /opt/ide-tools ! -type l -perm /022 | wc -l')" 0
# .mise-bins holds the programs of tools with several files, such as aws-cli.
check "leftovers of mise" "$(in_image 2 'find / -xdev \( -name mise -o -name ".mise*" \) ! -name .mise-bins 2>/dev/null | wc -l')" 0
check "leftovers in /tmp" "$(in_image 2 'ls -A /tmp | wc -l')" 0
check "dead links" "$(in_image 2 'find /usr/local/bin -xtype l | wc -l')" 0
check "user" "$(docker image inspect -f '{{.Config.User}}' "${name}:2")" 1000:1000

log "Checking what has to fail"
refused version "an unknown version" "clusterctl 99.9.9"
refused unknown "an unknown tool" "no-such-tool"
refused checksum "a wrong checksum" "the tool acme"
refused program "an unknown release" "wrong 99.9.9"
refused template "template code" "invalid version"
refused platform "a program of the platform" "docker would replace"

[ "${failed}" = 0 ] || die "command-line tools do not work as ADR-0030 expects"
log "Command-line tools work; the tools of the first image take $(in_image 1 'du -sh /opt/ide-tools' | cut -f1)"
