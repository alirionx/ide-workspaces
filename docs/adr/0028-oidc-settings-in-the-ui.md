# ADR-0028: OIDC settings in the UI

- Status: accepted
- Date: 2026-12-30
- Pack: FP-17
- Refines: ADR-0003, ADR-0014, ADR-0027, FP4-F-03

## Context

Since FP-9, admins change settings of the platform on the **Settings** page, but OIDC is only shown
there (ADR-0027). Setting it up needs access to the cluster for the client secret, and a Helm
upgrade.

The user asked on 2026-12-30 to solve it as in their project capi-navigator (its ADR-0020): one
provider, configured by admins in the web UI, tested by a discovery before saving, a preview of the
change, a write-only client secret, a switch that keeps the settings, applied on all replicas
without a restart, and a local sign-in that cannot be turned off. This ADR takes that over and
records where ide-workspaces has to differ.

## Decision

- **A block `oidc` in `PlatformSettings`** holds everything except the client secret. Like the other
  blocks it replaces its Helm value as a whole, and removing it brings the Helm value back
  (ADR-0027).
- **The client secret lives in a Secret of the password namespace** (ADR-0014), where the web UI
  already may write. It is write-only: no response, log or audit event contains it. Every new secret
  gets a Secret of its own, which the block names, so settings and secret change in one step and a
  refused save leaves the old pair intact.
- **A stored secret is only reused for the same issuer.** A new issuer needs the secret entered
  again. Otherwise a taken-over admin account could point the issuer to a server of its own and
  receive the stored secret.
- **Test before saving, by discovery.** The web UI reads the provider's discovery document with the
  entered issuer and CA and shows what it offers. It cannot check client ID, client secret and
  redirect URI, which only a sign-in shows; the page says so and asks for one in a private window.
- **The local sign-in always stays**, so a wrong setting or a provider that is down never locks out
  a local admin. The page warns when no enabled local admin exists.
- **Sessions follow the provider.** A session or workspace cookie of an OIDC user is valid only while
  OIDC is on with the issuer the user is linked to. Turning OIDC off or changing the issuer signs
  these users out on the next request; their workspaces keep running.
- **Existing accounts stay.** They are linked by issuer and subject (ADR-0003). The preview names the
  users who cannot sign in after a change of the issuer. Going back to the old issuer makes their
  accounts work again.

## Differences to capi-navigator

| Topic | capi-navigator | ide-workspaces |
| --- | --- | --- |
| Helm values | Removed, UI only | Kept as the starting value, like every setting of ADR-0027 |
| Access | Groups and people mapped to roles, no user record | A `WorkspaceUser` with an own namespace per person; groups only restrict who may sign up, and roles stay in the app (ADR-0003) |
| Another provider | Mappings of people do not apply | Accounts stay without a way to sign in; the preview names them |
| Stored secret with a new issuer | Kept | Has to be entered again |

## Alternatives

- **A test sign-in that is required before saving:** also proves client ID, secret and redirect URI,
  but needs a draft of the settings with its secret, stored somewhere between the steps. The local
  sign-in already bounds the damage.
- **Remove the Helm values:** one place less, but it breaks existing installations and the common
  rule of the **Settings** page.
- **Link existing accounts to a new provider:** by email address it allows account takeover
  (ADR-0003); a safe way needs a flow of its own. Left out until someone needs it.
- **Keep sessions until they expire:** a provider turned off after an incident would leave its users
  signed in for up to 12 hours.

## Consequences

- Admins set up sign-in without access to the cluster.
- The web UI requests a URL that an admin enters. It accepts `https` only, also on redirects, with a
  timeout and a size limit, and never shows the content of an answer, so the test cannot be used to
  read internal services.
- `/authz` needs the settings on every request to a workspace, so the web UI watches
  `PlatformSettings` instead of reading it each time.
- **Accepted risk:** whoever takes over an admin account can point the sign-in to another provider.
  Admins can already create users and other admins, and the log shows the change.
