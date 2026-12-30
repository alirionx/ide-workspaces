# Authentication and workspace access

How users sign in to the web UI and how a browser gets into a workspace. The decisions behind
this are in [ADR-0002](adr/0002-host-only-session-cookies.md), [ADR-0003](adr/0003-built-in-user-management.md),
[ADR-0007](adr/0007-workspace-access-hardening.md), [ADR-0010](adr/0010-extauth-callback-through-authz.md)
and [ADR-0011](adr/0011-sessions-keys-and-sign-in-limits.md); the requirements are FP-4 in
[requirements.md](requirements.md).

## The short version

- The web UI on `app.<base domain>` signs users in and sets a session cookie for **that host only**.
- The browser never sends the session cookie to a workspace host such as
  `alice-backend.<base domain>`. A workspace runs arbitrary user code, so it must not see a
  credential for the app.
- Instead, every workspace host gets its **own** cookie, issued through a short round trip over the
  app.
- Envoy Gateway does not understand any of the cookies. Before every request to a workspace, it
  asks the web UI (`/authz`, extAuth) and lets the request through only on `200`.

## Hosts and ports

| Where | Served by | Purpose |
| --- | --- | --- |
| `https://app.<base domain>` | Gateway listener `app` → web UI port 8080 | SPA, `/api/*`, sign-in, `/auth/workspace` |
| `https://<user>-<workspace>.<base domain>` | Gateway listener `workspaces` → code-server | The workspace, after the extAuth check |
| `https://<port>-<user>-<workspace>.<base domain>` | Gateway listener `workspaces` → code-server → the port in the pod | A server running in the workspace (FP-10), after the same check |
| web UI port 8081 (`/authz`) | Service port `authz`, not routed through the Gateway | extAuth check, called by Envoy only |

## Cookies

All cookies are `__Host-` cookies: `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/` and no `Domain`
attribute, so the browser sends them only to the host that set them (hard rule 6).

| Cookie | Host | Lifetime | Content |
| --- | --- | --- | --- |
| `__Host-ide-session` | app | 12 h | User, issue time, CSRF token |
| `__Host-ide-oidc` | app | 10 min | State, nonce and PKCE verifier during an OIDC sign-in |
| `__Host-ide-onboarding` | app | 15 min | Issuer, subject, email and name of a new OIDC user until they pick a username |
| `__Host-ide-workspace` | one workspace host or port host | 12 h | User, workspace host, issue time |

The cookie values are not JWTs. They are sealed with AES-256-GCM; the expiry is inside the sealed
value. One master key in the Secret `<release>-keys` in the system namespace serves all replicas, and
each purpose derives its own key from it with HKDF. A value sealed for one purpose never opens for
another. There is no session store (hard rule 1).

## Signing in to the app

1. The SPA loads without a session and calls `GET /api/me`. The answer is `401`, so the router
   sends the browser to `/login` (a client-side route, not an HTTP redirect).
2. The user signs in in one of two ways:
   - **Local:** the SPA sends `POST /api/auth/login`. The backend checks the argon2id hash in the
     user's password Secret and the sign-in limits.
   - **OIDC:** the browser goes to `GET /auth/oidc/login`. This sets `__Host-ide-oidc` and redirects
     to the provider (authorization code flow with PKCE). The provider sends the browser back to
     `GET /auth/oidc/callback`. The backend checks state and nonce and exchanges the code. It then
     finds the `WorkspaceUser` by issuer and subject.
3. A **new OIDC user** gets `__Host-ide-onboarding` instead of a session and lands on
   `/onboarding`. There they confirm a username proposed from their email address. Self sign-up can
   be limited to email domains and groups (`webui.oidc.allowedDomains`, `webui.oidc.allowedGroups`);
   an unverified email is refused.
4. The backend sets `__Host-ide-session` and returns the CSRF token. Every write with a session must
   send it in `X-CSRF-Token`, together with an `Origin` of the app.
5. A user who must change the password (the initial admin, or after a reset by an admin) is held on
   `/account/password` until they have done so.

## Entering a workspace

```mermaid
sequenceDiagram
    autonumber
    participant B as Browser
    participant E as Envoy (workspaces listener)
    participant Z as Web UI /authz (:8081)
    participant A as Web UI app.<base>
    participant C as code-server

    B->>E: GET https://alice-backend.<base>/ (no cookie for this host)
    E->>Z: GET /authz/ (Host, Cookie, Upgrade)
    Z-->>E: 302 https://app.<base>/auth/workspace?rd=https://alice-backend.<base>/
    E-->>B: 302 (passed on unchanged)

    B->>A: GET /auth/workspace?rd=… (with __Host-ide-session)
    Note over A: Session valid? Workspace exists?<br/>Owner or admin, and not disabled?
    A-->>B: 302 https://alice-backend.<base>/.ide-auth/callback?token=…&rd=/

    B->>E: GET /.ide-auth/callback?token=…
    E->>Z: GET /authz/.ide-auth/callback?token=…
    Note over Z: Token valid for this host?<br/>Check the rights again
    Z-->>E: 302 / with Set-Cookie __Host-ide-workspace
    E-->>B: 302 with Set-Cookie (passed on unchanged)

    B->>E: GET / (with __Host-ide-workspace)
    E->>Z: GET /authz/ (Cookie)
    Z-->>E: 200
    E->>C: GET /
    C-->>B: The IDE
```

- **Step 1–4:** without a valid workspace cookie, `/authz` sends browser page loads (`GET`,
  `HEAD`) to the app. Every other request, including a WebSocket upgrade, gets `401`, because a
  redirect would not help there.
- **Step 5–7:** if the browser has no app session yet, `/auth/workspace` sends it to
  `/login?next=…` first. After the sign-in it comes back to `/auth/workspace`. The callback token
  is bound to the user and the workspace host and is valid for 60 seconds.
- **Step 8–12:** the callback never reaches code-server; `/authz` answers it itself. Envoy Gateway
  passes `302`, `Location` and `Set-Cookie` of a denied check to the client (ADR-0010). An admin
  who is not the owner causes one audit log entry here, once per cookie.
- **Step 13–17:** from now on every request to this host, including the terminal's WebSocket,
  carries the workspace cookie and passes the check.

## What `/authz` checks on every request

1. The host is a workspace host under the base domain, or the host of one of its ports (1 to 65535,
   not 8080, which is code-server itself; ADR-0024).
2. The workspace cookie opens, has not expired and was issued **for this host**. A cookie copied
   from another workspace host or another port counts as no cookie.
3. The user still exists. Their `status.sessionsValidAfter` is not later than the cookie's issue
   time. For an OIDC user, OIDC must be on with the issuer the user is linked to (FP-17, ADR-0028).
4. The user is enabled and is the owner of the workspace or an admin. Otherwise the answer is `403`.

If the workspace is not running, the navigation of a browser tab (`Sec-Fetch-Dest: document`) is
redirected to the start page of the app (`/start/<owner>/<workspace>?rd=<address>`, ADR-0025), also by
`/auth/workspace`. That happens after all checks, and the page starts nothing without a click. It
opens `rd` only if the address belongs to that workspace. Every other request passes and gets the
Gateway's `503`.

`/authz` answers from the web UI's informer cache, not from the API server. It never logs tokens
or cookies.

## Where this is configured

The extAuth step is the Envoy Gateway `SecurityPolicy` `<release>-workspaces` in the system
namespace (chart template `templates/webui.yaml`). It targets the Gateway's `workspaces` listener,
so it covers every workspace `HTTPRoute`, without any per-workspace configuration:

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: ide-workspaces-workspaces
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: ide-workspaces
      sectionName: workspaces
  extAuth:
    failOpen: false                       # workspaces stay closed while the web UI is down
    headersToExtAuth: ["cookie", "upgrade", "sec-fetch-dest"]
    http:
      path: /authz                        # Envoy appends the original path
      backendRefs:
        - name: ide-workspaces-webui
          port: 8081                      # webui.service.authzPort
```

Related settings:

- **ClientTrafficPolicy `<release>-workspaces`:** the timeouts and the maximum stream duration of
  the workspaces listener (`gateway.workspaces.maxStreamDuration`, default 12 h).
- **Helm values under `webui`:** `initialAdmin`, `oidc` and `extraOrigins`. Admins can replace `oidc`
  on the Settings page (ADR-0028).

## Signing out and revocation

- **Sign out** removes the app session cookie in this browser.
- **Sign out everywhere**, a password change, a password reset and disabling a user set
  `status.sessionsValidAfter` on the `WorkspaceUser`, rounded up to the next second. Every session
  and workspace cookie issued earlier is then refused, in every browser and on every replica.
- **Turning OIDC off or changing its issuer** refuses the sessions and workspace cookies of the OIDC
  users concerned. With the old issuer back, they sign in again and find their accounts as before.
- **Disabling a user** also makes the operator stop their workspaces. This closes open terminals.
- The SPA's event streams (`/api/events`, and `/api/admin/events` for admins) check the session
  with every heartbeat (25 seconds) and close with a `signout` event once it is no longer valid
  (ADR-0013); the admin stream also ends when the user loses the admin role.

extAuth checks a WebSocket only when it is opened. After "sign out everywhere" or a change of OIDC, an already open
terminal keeps running until it closes or reaches the maximum stream duration (12 h, ADR-0007).
Disabling ends it at once, because the workspace stops.

## Sign-in limits

Each web UI replica counts sign-in attempts in memory:

- 20 attempts per minute per client address;
- 10 failures per 15 minutes per username and client address, so nobody can lock a user out from
  elsewhere.

With several replicas, the effective limits are multiplied by the replica count. At most four
password hashes run at once per replica; further sign-ins wait. The client address is the last
`X-Forwarded-For` entry that Envoy appends; behind a load balancer that translates source
addresses, set `externalTrafficPolicy: Local` on the Gateway's service (ADR-0011).

## Initial admin

On the first start without any admin, the web UI creates the local admin `admin`
(`webui.initialAdmin.username`). Its password is generated into the Secret `<release>-initial-admin`
unless `webui.initialAdmin.existingSecret` names one. The admin must change it at the first
sign-in. Only this bootstrap can create the user `admin`: sign-up and the user administration
refuse the name (ADR-0012).

```bash
kubectl -n ide-workspaces-system get secret ide-workspaces-initial-admin \
  -o jsonpath='{.data.password}' | base64 -d; echo
```

## Rotating the key

Delete the Secret `<release>-keys` and restart the web UI. Every replica then uses a new master
key, and everybody is signed out.
