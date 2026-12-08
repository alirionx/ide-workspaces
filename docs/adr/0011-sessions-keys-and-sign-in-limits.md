# ADR-0011: Sessions, keys, CSRF and sign-in limits without shared state

- Status: accepted
- Date: 2026-12-05
- Pack: FP-4
- Refines: ADR-0002, FP4-F-08, FP4-F-09, FP4-F-12, FP4-F-14, NF-03

## Context

The web UI keeps no state of its own and runs with several replicas (hard rule 1, NF-25). Sessions,
workspace cookies, callback tokens, the OIDC state and the onboarding of a new OIDC user must
therefore be readable by every replica without a session store. FP4-F-09 asks for "one-time"
callback tokens and FP4-F-14 for sign-in limits, both of which normally need shared state.

## Decision

- **One master key.** The first replica generates a 32-byte key into the Secret `<release>-keys` in
  the system namespace; the others read it (create-if-absent, so concurrent starts agree). Every
  purpose (app session, workspace cookie, callback token, OIDC state, onboarding) derives its own
  key with HKDF-SHA256 and seals its value with AES-256-GCM. The expiry is inside the sealed value,
  and a value sealed for one purpose never opens for another.
- **Revocation by timestamp.** "Sign out everywhere", password changes, password resets and
  disabling set `status.sessionsValidAfter` to the next full second. Status timestamps have a
  resolution of one second; rounding up ends everything issued within the current second, and a
  new session issued in that second is dated to it, so it stays valid.
- **CSRF.** The session carries a random CSRF token, which `GET /api/me` and the sign-in return to
  the SPA. Every write with a session needs it in `X-CSRF-Token` and an `Origin` of the app (or a
  configured extra origin, such as the Vite dev server). Sign-in, sign-out and onboarding have no
  session yet and check the `Origin` only.
- **Callback tokens are short-lived, not single-use.** A callback token is bound to one user and one
  workspace host and valid for 60 seconds; within that time it can be replayed on the same host by
  the same user only, as ADR-0002 accepted. A replay on another host, an expired token or a token
  of another purpose is refused. True single use would need state shared by all replicas. The
  token carries its issue time, so "sign out everywhere" and a password change reach tokens issued
  just before (amended 2026-12-08, FP6-F-05).
- **Sessions are bound to the user's creation.** Sessions, workspace cookies and callback tokens
  issued before the user's `metadata.creationTimestamp` are refused, so a value of a deleted user
  does not carry over to a new user of the same name (amended 2026-12-08, FP6-F-05).
- **Sign-in limits per replica.** Each replica counts in memory, in fixed windows: 20 attempts per
  minute per client address (the last `X-Forwarded-For` entry, which Envoy appends) and 10
  failures per 15 minutes per username and client address. Counting failures per username alone
  let anybody lock out a known user such as `admin` (amended 2026-12-08, FP6-F-05). With n
  replicas, an attacker who spreads requests over them gets up to n times as many attempts;
  argon2id keeps each attempt expensive, and at most four hashes run at once per replica, so a
  burst of sign-ins cannot exhaust the memory limit.
- **`/authz` without a cookie** redirects browser page loads (`GET`, `HEAD`) to the app and answers
  every other request, including WebSocket upgrades, with `401`; Envoy passes `Upgrade` to `/authz`
  for this.
- **User administration.** Admins type the initial password of a new local user and the password of
  a reset; the API never generates or returns a password (hard rule 10). The user must change it at
  the next sign-in. Admins cannot change their own role, disable or delete themselves, so at least
  the acting admin always remains.

## Consequences

- No session store, no sticky sessions; a replica can be replaced at any time.
- Deleting the Secret `<release>-keys` and restarting the web UI signs everybody out; this is the
  way to rotate the key in 0.1.0.
- The effective sign-in limits depend on the number of replicas.
- A leaked callback URL is usable for at most 60 seconds, only on its own host and only as its own
  user; access logs never contain the query (ADR-0007). It works in any browser, so a user who
  passes their own callback URL on gives the recipient their workspace for that host; the owner
  could share the workspace through a tunnel anyway.
- The client address is only as good as the Gateway's view of it: behind a load balancer that
  translates source addresses (`externalTrafficPolicy: Cluster`), all clients share one address
  and with it the per-address limit. The install guide recommends `externalTrafficPolicy: Local`.
