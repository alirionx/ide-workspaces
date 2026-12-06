# ADR-0012: The initial admin is named "admin"

- Status: accepted
- Date: 2026-12-06
- Pack: FP-4
- Refines: ADR-0003, FP4-F-02, requirements section 3 "Naming rules"

## Context

ADR-0003 reserves the usernames `app`, `auth`, `admin`, `api`, `system` and `www`, and the
WorkspaceUser CRD refuses them. The initial admin was therefore called `root`. The name an operator
expects for the first account is `admin`, though. Only `app` (the app host) and `api`, `auth`,
`system`, `www` are technical reservations; `admin` is reserved so that nobody can pose as the
administrator.

## Decision

- The default username of the initial admin is `admin` (`naming.InitialAdminUsername`, Helm value
  `webui.initialAdmin.username`).
- The CRD reserves only `api`, `app`, `auth`, `system` and `www`; a WorkspaceUser `admin` may exist.
- The web UI keeps `admin` away from everybody else: self sign-up (onboarding) and the user
  administration refuse it (`naming.ValidateNewUsername`), and the username proposal never
  suggests it. Only the bootstrap of the initial admin creates a user `admin`.
- Host IDs and namespaces of `admin` (`admin-<workspace>`, `ws-admin`) are valid like any other.

## Consequences

- A fresh installation signs in as `admin`. Existing installations keep their initial admin; the
  bootstrap runs only while no admin exists.
- After the initial admin was deleted, the name `admin` stays unavailable in the UI; a cluster
  admin can still create it with `kubectl`.
- If an admin demotes `admin` to the user role, a non-admin carries the name; this is the admins'
  choice.
