#!/usr/bin/env bash
# Lets pods resolve the local base domain to the Envoy proxy Service, so they reach the same URLs
# as the browser, e.g. the backend calling the Dex issuer (FP0-F-07). Idempotent.
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"

target="iac-workspaces-gateway.envoy-gateway-system.svc.cluster.local"
pattern="(.*)\\.${LOCAL_BASE_DOMAIN//./\\.}"
rule="rewrite name regex ${pattern} ${target} answer auto"

corefile="$(k -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}')"
if grep -qF "${target}" <<<"${corefile}"; then
  echo "    CoreDNS rewrite already present"
  exit 0
fi

# Insert the rule as the first plugin of the default server block ".:53 {".
# The rule goes through ENVIRON: awk -v would turn its backslashes into escape sequences.
patched="$(RULE="${rule}" awk '{ print } /^\.:53 \{/ && !done { print "    " ENVIRON["RULE"]; done = 1 }' <<<"${corefile}")"
grep -qF "${rule}" <<<"${patched}" || die "could not find the server block '.:53 {' in the CoreDNS Corefile"

k -n kube-system create configmap coredns --from-literal=Corefile="${patched}" --dry-run=client -o yaml |
  k replace -f - >/dev/null
k -n kube-system rollout restart deployment/coredns >/dev/null
k -n kube-system rollout status deployment/coredns --timeout 2m >/dev/null
echo "    CoreDNS rewrites *.${LOCAL_BASE_DOMAIN} to ${target}"
