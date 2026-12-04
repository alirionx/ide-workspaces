# ADR-0003: Built-in user management with local and OIDC users

- Status: accepted
- Date: 2026-12-04
- Pack: FP-1, FP-4
- Refines: concept draft (OIDC only, namespace `ws-<owner-short>` from the email local part, admin group from an OIDC claim)

## Context

The concept derives the user namespace and the host IDs from the email local part. Without a
database that collides: `alice@a.com` and `alice@b.com` both map to `ws-alice`, and so do
`first.last` and `first-last` after sanitizing. It also depends on an identity provider for every
installation, including small ones and local development.

## Decision

- **`WorkspaceUser` custom resource** (cluster-scoped) for every user; its name is the
  **username**, the immutable, unique short name used in the namespace `ws-<username>` and in all
  workspace hosts. Uniqueness comes from the Kubernetes API (create fails on an existing name).
- **Usernames without dashes:** `^[a-z][a-z0-9]{1,19}$`. The first dash of a host ID then always
  separates username and workspace name, so `alice-back` + `end` and `alice` + `back-end` cannot
  both produce `alice-back-end`. A few names are reserved (`app`, `auth`, `admin`, `api`,
  `system`, `www`).
- **Local users:** created by admins; argon2id password hashes in a Secret per user in the system
  namespace. The initial admin comes from a Secret and must change the password on first sign-in.
- **OIDC users:** created on the first sign-in. The backend proposes a username from the email
  address; the user confirms or changes it once. The identity is linked by issuer and subject.
  Self sign-up can be restricted to email domains and/or groups.
- **Exactly one auth source per user** (local or OIDC). Accounts are never linked by email
  address, because some identity providers do not verify addresses (account takeover).
- **Admin role only in the app** (`spec.role`); OIDC groups never grant it.

## Consequences

- No naming collisions; hosts stay readable (`alice-backend.<base domain>`).
- People with dots or dashes in their email get a username without them (`first.last` →
  `firstlast`), which they can change at first sign-in.
- The web UI needs write access to `WorkspaceUser` and to Secrets in the system namespace.
- Admins must grant the admin role manually; group-based admin mapping can be added later if needed.
- A person who signs in both locally and through OIDC gets two separate users.
