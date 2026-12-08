# ADR-0014: Password Secrets in their own namespace

- Status: accepted
- Date: 2026-12-08
- Pack: FP-6
- Refines: requirements section 4 "State storage" and "RBAC", FP4-F-01, NF-01, NF-04

## Context

Section 4 gave the web UI read and write rights on all Secrets of the system namespace, where the
password Secrets, the keys and the initial admin's password live. The security review of release
0.1.0 (FP6-F-05) found that the same namespace also holds the wildcard TLS key, the Cloudflare API
token, the ACME account key and the OIDC client secret. A code-execution bug in the internet-facing
web UI would have handed over the DNS zone and a certificate valid for every host of the
installation. Password Secrets get dynamic names, so `resourceNames` cannot restrict them.

## Decision

- The users' password Secrets (`user-<username>-password`) live in their own namespace,
  `<release>-passwords` by default (`webui.passwordNamespace`). The chart creates it with the Pod
  Security profile `restricted` and keeps it on uninstall (`helm.sh/resource-policy: keep`), so
  local users keep their passwords across a reinstall with the same release name. There the web
  UI may get, create, update and delete Secrets, without list or watch.
- In the system namespace the web UI may only get `<release>-keys` and the initial admin's Secret
  by name, and create Secrets, which it needs on the first start. RBAC cannot restrict create by
  name; a create fails for an existing name, so the web UI cannot overwrite the TLS key or the
  token, nor read them.
- The web UI flag `--password-namespace` defaults to the system namespace, for `make run-webui`.

## Consequences

- The web UI can no longer read the TLS key, the Cloudflare token, the ACME key or the OIDC client
  secret (it gets the client secret as an environment variable from the kubelet).
- Installations from before this decision (only development and test clusters, no release) have
  to move their password Secrets into the new namespace once.
- `hack/e2e-users` writes into the password namespace (`-password-namespace`).
