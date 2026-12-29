# ADR-0002: Host-only session cookies per workspace

- Status: accepted
- Date: 2026-12-04
- Pack: FP-4
- Refines: concept draft, section "Authentication and authorization" (session cookie on the parent domain)
- Refined by: ADR-0007 (revocation of open connections, redirect validation, logs, audit)

## Context

The concept draft sets one session cookie for the parent domain `.<base domain>`. The browser then
sends it with every request to every workspace host, and the gateway forwards it to the workspace
pod. The owner of a workspace controls everything listening on port 8080 in it: they can stop
code-server and run their own server that records cookies. An admin who opens that workspace would
hand over a session valid for the whole platform, including the admin API.

Every workspace can also serve arbitrary JavaScript and set cookies for the parent domain (cookie
tossing against the app). And since workspace hosts and the app belong to the same site,
`SameSite` cookies do not stop cross-site request forgery from a workspace page against the API.

## Decision

- **App session:** an encrypted, signed `__Host-` cookie on `app.<base domain>` only (HttpOnly,
  Secure, SameSite=Lax, 12 hours). The `__Host-` prefix forbids a `Domain` attribute, so sibling
  hosts can neither read nor overwrite it.
- **Workspace session:** one host-only `__Host-` cookie per workspace host, obtained through a
  redirect: `/authz` sends an unauthenticated browser to the app, which checks the user's right to
  the workspace and redirects back to `/.ide-auth/callback` on the workspace host with a signed
  token bound to that host and valid for at most 60 seconds. `/authz` exchanges the token for the
  workspace cookie.
- **Revocation without a session store:** every cookie carries its issue time; `/authz` and the API
  refuse cookies issued before the user's `status.sessionsValidAfter`, which "sign out
  everywhere", password changes and disabling set. Disabled users are refused immediately.
- **CSRF:** every write to the API needs a CSRF token and a matching `Origin` header.

## Consequences

- A cookie that leaks from a workspace is valid only for that workspace host; an admin's cookie for
  Alice's workspace gives Alice nothing she does not already have.
- One extra redirect the first time a workspace is opened in a session.
- Signing out of the app does not delete workspace cookies in the browser (other hosts); they lose
  validity through `sessionsValidAfter` on "sign out everywhere", or expire after 12 hours.
- Token replay within 60 seconds is possible only for the same host and the same user; acceptable
  without a shared store.
- A separate registrable domain for forwarded dev servers stayed an option for FP-10; ADR-0024 decided
  against it.
