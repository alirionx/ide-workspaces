# Installing ide-workspaces

This guide installs ide-workspaces from its Helm chart on a Kubernetes cluster. You need cluster
admin rights, a domain whose DNS you control, and about half an hour.

The first part covers a real cluster with Let's Encrypt certificates and Cloudflare DNS. To try
ide-workspaces on your laptop first, follow [Trying it on kind](#trying-it-on-kind) instead.

How the pieces fit together is explained in [architecture.md](architecture.md); sign-in and
workspace access are explained in [auth.md](auth.md).

## What gets installed

The chart `oci://ghcr.io/alirionx/charts/ide-workspaces` installs into one namespace, called the
system namespace below (`ide-workspaces-system` in the examples):

- the CRDs `WorkspaceUser`, `WorkspaceTemplate`, `Workspace`, `WorkspaceBackup`,
  `ImageRepository` and `PlatformSettings`;
- the operator (one active replica) and the web UI (two replicas with a PodDisruptionBudget);
- a `Gateway` with the listeners `app` (`app.<base domain>`) and `workspaces` (`*.<base domain>`),
  plus the Envoy Gateway policies for timeouts, access logs and the access check;
- a wildcard `Certificate` for `*.<base domain>`, and optionally a Let's Encrypt `Issuer`;
- the workspace template `base` with the matching workspace image;
- the namespace `ide-workspaces-passwords` for the local users' password Secrets, apart from the
  TLS key and tokens in the system namespace (ADR-0014), and for the tokens of linked image
  repositories. It stays on uninstall.
- the namespace `ide-workspaces-pull-secrets` for the pull credentials of image repositories (see
  [Images](#images)). It stays on uninstall.
- the namespace `ide-workspaces-git-credentials` for the users' Git tokens (see
  [Git credentials](#git-credentials)). It stays on uninstall.
- the namespace `ide-workspaces-backup-credentials` for the users' backup targets (see
  [Backups](#backups)). It stays on uninstall.

All images are public on GHCR (`ghcr.io/alirionx/ide-workspaces-operator`, `-webui`,
`-devbox-base` and `-dockerd`); no pull secret is needed.

Each user gets a namespace `ws-<username>`. The operator creates it together with a NetworkPolicy
and a LimitRange, and with [limits](#limits-per-user) ResourceQuotas. Each workspace in it consists of a PersistentVolumeClaim for the home directory,
a Deployment, a Service and an HTTPRoute.

## Prerequisites

| What | Version or requirement | Why |
| --- | --- | --- |
| Kubernetes | v1.34 or newer | Minimum of Envoy Gateway v1.10; CRDs use CEL validation |
| Network plugin | Must enforce NetworkPolicies (Cilium, Calico, kindnet ≥ kind v0.24, …) | Isolates workspaces from each other and from the cluster. Flannel alone does **not** enforce them |
| StorageClass | A default StorageClass, or one named in `operator.storageClass`; `ReadWriteOnce` | One home volume per workspace. Users can grow it only if the class sets `allowVolumeExpansion: true` |
| Load balancer | A `LoadBalancer` Service gets an external address | Envoy Gateway exposes the Gateway through one |
| Envoy Gateway | v1.10.1 | Gateway API implementation, TLS, WebSockets, access check |
| cert-manager | v1.21.3 | Wildcard certificate |
| DNS | A domain you control; Cloudflare for the Let's Encrypt setup below | Wildcard record and DNS-01 challenge |
| Helm, kubectl | Helm 3.8 or newer (OCI charts); tested with Helm 4 | Installation |

The versions are the ones ide-workspaces is tested with (`versions.yaml` in the repository).

### Choosing a base domain

All hosts live one level below the base domain:

- `app.<base domain>` serves the web UI;
- `<username>-<workspace>.<base domain>` serves each workspace, for example
  `alice-backend.ide.example.org`.

A wildcard certificate covers exactly one level, so pick a dedicated base domain such as
`ide.example.org` and do not put other services under it.

## 1. Install Envoy Gateway

```bash
helm upgrade --install envoy-gateway oci://docker.io/envoyproxy/gateway-helm \
  --version v1.10.1 --namespace envoy-gateway-system --create-namespace --wait
```

Create a GatewayClass for it. The chart refers to it by name (`gateway.className`):

```bash
kubectl apply -f - <<'EOF'
apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: envoy-gateway
spec:
  controllerName: gateway.envoyproxy.io/gatewayclass-controller
EOF
kubectl wait gatewayclass/envoy-gateway --for=condition=Accepted --timeout 2m
```

The Envoy proxy pods run in `envoy-gateway-system`. If you run Envoy Gateway in its
GatewayNamespace mode, the proxies run in the system namespace instead; then set
`gateway.envoyNamespace` to it. The NetworkPolicy of every user namespace admits only the proxy
pods from that namespace.

## 2. Install cert-manager

```bash
helm upgrade --install cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --version v1.21.3 --namespace cert-manager --create-namespace \
  --set crds.enabled=true --wait
```

## 3. Prepare Cloudflare

The chart can create a Let's Encrypt issuer that proves domain ownership with a DNS-01 challenge
through the Cloudflare API.

1. In the Cloudflare dashboard, create an API token (*My Profile → API Tokens → Create Token*)
   with the permissions **Zone → DNS → Edit** and **Zone → Zone → Read**. Under *Zone Resources*,
   limit it to the zone of your base domain.
2. Store the token in the system namespace:

   ```bash
   kubectl create namespace ide-workspaces-system
   kubectl -n ide-workspaces-system create secret generic cloudflare-api-token \
     --from-literal=api-token='<token>'
   ```

The DNS record follows in step 6, once the Gateway has an address.

**Another DNS provider or an existing issuer:** if cert-manager already has a `ClusterIssuer` that
can issue a certificate for `*.<base domain>`, skip this step. Instead, set `tls.issuerRef.name`
(and `tls.issuerRef.kind`) in the values and leave `tls.letsEncrypt.enabled` off.

## 4. Register an OIDC client (optional)

Users can be local, with a password managed in ide-workspaces, or come from an OpenID Connect
provider such as Keycloak, Authentik, Entra ID or Google. Skip this step for local users only, or if
an admin sets the provider up later on the Settings page, which needs no Helm values: see
[Single sign-on in the UI](#single-sign-on-in-the-ui).

At the provider, create a **confidential** client for the authorization code flow:

| Setting | Value |
| --- | --- |
| Redirect URI | `https://app.<base domain>/auth/oidc/callback` (the only one) |
| Scopes | `openid`, `email`, `profile`; also `groups` (or your groups claim) if you limit sign-up to groups. `webui.oidc.scopes` sets others, e.g. for a provider without the scope `groups` |
| PKCE | S256; ide-workspaces always sends a code challenge |
| Email | The provider must send `email` and `email_verified`; unverified addresses cannot sign up |

Store the client secret in the system namespace:

```bash
kubectl -n ide-workspaces-system create secret generic ide-workspaces-oidc \
  --from-literal=client-secret='<client secret>'
```

A new user of the provider signs up on the first sign-in and confirms a username. Without
`webui.oidc.allowedDomains` and `webui.oidc.allowedGroups`, **every** user of the provider can
sign up. Restrict it to your email domains or groups.

If the provider uses a private CA, put the CA certificate (PEM) into a Secret and name it in
`webui.oidc.caSecret`.

## 5. Install the chart

Write a values file, `ide-workspaces-values.yaml`:

```yaml
baseDomain: ide.example.org

gateway:
  className: envoy-gateway

tls:
  letsEncrypt:
    enabled: true
    email: admin@example.org          # Let's Encrypt account contact
    # Use the staging directory for a first try, as it has no rate limits; its certificates
    # are not trusted by browsers:
    # server: https://acme-staging-v02.api.letsencrypt.org/directory

webui:
  initialAdmin:
    email: admin@example.org
  # Only with step 4:
  oidc:
    issuer: https://login.example.org/realms/main
    clientId: ide-workspaces
    clientSecret:
      name: ide-workspaces-oidc
    displayName: Example SSO          # text of the sign-in button
    allowedDomains: [example.org]

operator:
  # Empty uses the default StorageClass.
  storageClass: ""
```

Every value is described in the chart's `values.yaml`, and `values.schema.json` rejects unknown or
mistyped keys. Settings worth reviewing:

- `operator.egressBlockedCIDRs`: address ranges workspaces must not reach. The defaults cover the
  private ranges, which usually hold the pod, service and node networks. Add yours if they lie
  outside them. The API server is always blocked. **If your nodes have public addresses**, add
  them too (as `/32`), or workspaces can reach the kubelet and NodePorts there (ADR-0015).
- `userLimits`: how many workspaces, CPU, memory and storage a user may have in total (see
  [Limits per user](#limits-per-user)). Empty by default, so nothing is limited.
- `workspaceTemplates`: the templates users choose from (see [Templates](#templates)).
- `gateway.workspaces.maxStreamDuration`: open editors and terminals reconnect, and pass the access
  check again, after this time (default 12 h).

Install:

```bash
helm upgrade --install ide-workspaces oci://ghcr.io/alirionx/charts/ide-workspaces \
  --version 0.2.0 --namespace ide-workspaces-system --create-namespace \
  -f ide-workspaces-values.yaml --wait
```

The chart is also attached as `ide-workspaces-0.2.0.tgz` to the GitHub release. `helm install`
accepts that file instead of the `oci://` reference.

## 6. Point DNS to the Gateway

Read the Gateway's external address:

```bash
kubectl -n ide-workspaces-system get gateway ide-workspaces \
  -o jsonpath='{.status.addresses[*].value}{"\n"}'
```

**A fixed address:** load balancers such as kube-vip or MetalLB take it from an annotation of the
Service that Envoy Gateway creates. Set it in the values, with the annotation of your load balancer:

```yaml
gateway:
  infrastructure:
    annotations:
      kube-vip.io/loadbalancerIPs: 192.168.1.50
```

Envoy Gateway puts these annotations on its proxy pods as well, so changing them later replaces the
pods, and open editors and terminals reconnect.

In Cloudflare, create one wildcard record for the base domain:

| Type | Name | Content | Proxy status |
| --- | --- | --- | --- |
| `A` (or `CNAME` for a hostname) | `*.ide` (for `ide.example.org` in the zone `example.org`) | the address above | **DNS only** (grey cloud) |

The record must not be proxied. Cloudflare's free certificates do not cover a wildcard two levels
deep, and the Gateway terminates TLS itself.

**No domain at hand, for a test?** [nip.io](https://nip.io) resolves every name that contains an
IP address to that address. Install with any placeholder base domain, read the Gateway's address
as above, and upgrade with `baseDomain: ide.<address>.nip.io`, for example
`ide.203.0.113.10.nip.io`. Let's Encrypt does not issue certificates for nip.io, so use your own
CA issuer (`tls.issuerRef`) and trust that CA in the browser.

Then wait for the certificate. cert-manager creates the DNS-01 challenge records by itself. This
takes one to three minutes:

```bash
kubectl -n ide-workspaces-system get certificate ide-workspaces-tls -w
```

## 7. Sign in as the initial admin

On its first start, the web UI creates the local admin `admin` with a generated password:

```bash
kubectl -n ide-workspaces-system get secret ide-workspaces-initial-admin \
  -o jsonpath='{.data.password}' | base64 -d; echo
```

Open `https://app.<base domain>` and sign in with the username `admin` and this password. You must
choose a new password, at least 12 characters, right away. The Secret then still holds the old one.
To set the first password yourself, create a Secret with the key `password` before installing and
name it in `webui.initialAdmin.existingSecret`.

Under **Users**, the admin creates local users or adjusts users who signed up through OIDC. Under
**All workspaces**, admins see and manage the workspaces of every user and create workspaces for
them; under **Templates**, they manage the templates (see [Templates](#templates)). Under
**Images**, admins and users with the role **image-maintainer** compose workspace images (see
[Images](#images)).

## 8. Check the installation

```bash
kubectl -n ide-workspaces-system get pods,gateway,certificate
```

- Both web UI pods and the operator are `Running`, the Gateway is `Programmed`, and the
  certificate is `Ready`.
- Create a workspace in the UI with the template **Base** and open it. The first start pulls the
  workspace image and takes a minute or two.
- If a workspace stays in *Starting* or shows a problem, open **Diagnostics** on its card. It
  shows the events and the start logs.
- The access check guards every workspace; code-server itself has no password. Check that its
  policy is accepted, and that a private window opening a workspace URL lands on the sign-in page:

  ```bash
  kubectl -n ide-workspaces-system get securitypolicy -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.status.ancestors[*].conditions[?(@.type=="Accepted")].status}{"\n"}{end}'
  ```

  It prints `True` for the policy. Check this again after every Envoy Gateway upgrade (ADR-0015).

### Security notes

A few accepted risks need cluster-side measures to close (ADR-0015 and the
[security review](security-review-0.2.0.md)):

- The operator holds rights on Deployments, Services, PVCs and HTTPRoutes in every namespace, and
  the web UI may delete PVCs in every namespace. Both restrict themselves to `ws-*` namespaces in
  code; protect their service accounts like cluster-admin credentials.
- Whoever may label namespaces can attach routes to `*.<base domain>`. Grant that right only to
  cluster admins.
- Public node addresses are not blocked for workspaces. On Azure, the platform address
  `168.63.129.16/32` is not either, and in clusters with NAT64 the range `64:ff9b::/96` leads around
  the blocked IPv4 networks. Add what applies to `operator.egressBlockedCIDRs`, together with the
  default ranges, as the value replaces them.
- Behind a load balancer that translates source addresses, all clients share one address for the
  sign-in limits. Set `externalTrafficPolicy: Local` on the Gateway's service where your load
  balancer supports it (ADR-0011).

## Templates

Templates decide which image a workspace runs, with default and maximum CPU, memory and storage.
The chart installs the templates under `workspaceTemplates`; by default, that is `base` with the
workspace image of the release:

```yaml
workspaceTemplates:
  base:
    displayName: Base
    description: Debian with code-server, git and curl
    image:
      repository: ghcr.io/alirionx/ide-workspaces-devbox-base
      tag: ""                         # the chart's appVersion
    defaults: { cpu: "1", memory: 2Gi, storage: 10Gi }
    limits: { cpu: "4", memory: 8Gi, storage: 50Gi }
  python:
    displayName: Python
    image:
      repository: registry.example.org/devbox-python
      tag: "1.2.0"
      digest: sha256:…                # optional, pins the image
    defaults: { cpu: "1", memory: 2Gi, storage: 10Gi }
    limits: { cpu: "4", memory: 8Gi, storage: 50Gi }
    docker: { cpu: "2", memory: 4Gi } # optional, Docker in the workspaces (see below)
    idleTimeout: { defaultMinutes: 60, maxMinutes: 480 }   # optional, stop unused workspaces (see below)
```

- Helm owns these templates, so change them in the values, not with `kubectl`, or the next upgrade
  reverts the change. `base: null` removes the default. The **Templates** page shows them read-only,
  marked **Managed by Helm**.
- Admins create further templates on the **Templates** page, or with `kubectl` (see
  `config/samples` in the repository). Helm does not touch them, and the page edits, deprecates and
  deletes them. A template can be deleted only while no workspace uses it.
- An image of your own should build on `ide-workspaces-devbox-base`, which runs code-server as user
  `coder` (UID 1000). The workspace runs without privileges, and only `/home/coder` persists. Pods
  in user namespaces get a pull secret only for images of a linked image repository with pull
  credentials (see [Images](#images)); any other registry must be reachable without credentials.
- When a template gets a new image, running workspaces keep theirs. Their cards show **Update
  available**, and the user decides when to switch.
- `deprecated: true`, or **Deprecate** on the **Templates** page, retires a template: it is no
  longer offered for new workspaces or template switches, while workspaces that use it keep running
  unchanged and show a hint.

## Stopping unused workspaces

A workspace reserves its CPU and memory as long as it runs. With an idle timeout it stops on its own
once nobody has used it for that time. The home volume is kept, and one click starts it again.
Without a setting nothing stops by itself.

**What counts as use:** an open browser tab with the workspace, also without typing, and every request
to the workspace or to one of its [ports](#ports). What runs without an open tab does not count:
**programs, builds, trainings and containers end when the workspace stops.**

For users:

- **Stop when unused** in the create wizard and under **Settings** of a workspace sets the time, or
  **Never**. A change needs no restart. For a long run without an open tab, choose a longer time or
  **Never** first.
- If the template has a maximum, longer times and **Never** are not offered.
- The card shows the time that applies, and after a stop when and why the workspace was stopped.
- Opening the address of a stopped workspace, e.g. from a bookmark, shows a page with a **Start**
  button. The workspace then opens in the same tab. After a start through the address of a port the
  editor opens, because the server has to be started again.
- A tab left open keeps the workspace running, and a computer that goes to sleep may do so for a
  while.

For admins, per template (`workspaceTemplates.<name>.idleTimeout`, or the **Templates** page), in
minutes from 5 to 10080 (7 days):

- `defaultMinutes` is copied into new workspaces. Existing ones keep their setting.
- `maxMinutes` is optional: the longest time users may choose. It applies **at once to all workspaces of
  the template**, also to running ones, and users cannot switch the shutdown off. The time counts
  from the moment a workspace gets its first timeout, so none stops right away.
- A workspace stops at most two minutes after its time has passed. The operator logs every stop
  ("Stopped an idle workspace") and writes the event `IdleStopped`.

The operator asks code-server in every workspace with a timeout once a minute. For that, the
NetworkPolicy of the user namespaces admits the operator's pods to port 8080 (ADR-0025). If a
workspace does not answer, it is **not** stopped, and its card says that its last use is unknown.

## Limits per user

Admins can limit how many workspaces a user has and how much CPU, memory and storage they use in
total. Without a setting nothing is limited.

| Limit | What counts |
| --- | --- |
| Workspaces | All workspaces of the user, also stopped ones |
| CPU, memory | Running workspaces, with their [Docker](#docker-in-workspaces) sidecars. Stopped ones and backups do not count |
| Storage | The sizes of all home volumes, also those of stopped workspaces and retained ones |

For users: the **Workspaces** page shows what is in use of each limit. The create wizard and the
**Settings** of a workspace show what is left. If a limit is in the way:

- **CPU or memory:** stop another workspace if one runs, or choose less. Restoring a backup creates a workspace
  and needs room like any other.
- **Storage:** delete a retained volume, or a workspace together with its data.
- **Workspaces:** delete one. Its home volume can be kept, but still counts as storage.

For admins:

- `userLimits` in the Helm values is the default for all users, admins included. The
  [Settings](#settings-in-the-ui) page can override it.

  ```yaml
  userLimits:
    workspaces: 5      # 0 allows none
    cpu: "8"
    memory: 16Gi
    storage: 100Gi     # leave a field out for no limit
  ```

- Exceptions: **Users → Edit → Own limits**. They replace the default as a whole, so an empty field
  is unlimited for this user. The page also shows what every user has in use.
- **Lowering a limit stops nothing.** Workspaces keep running, but a user above the limit cannot
  start or restart one until there is room. If Kubernetes replaces a pod by itself, e.g. because a
  node fails, the new pod is refused, and the card says why.
- **Limits reserve nothing.** Their sum over all users may exceed the cluster. A workspace within its
  limits can still wait for a node with free resources.

Kubernetes enforces the limits with the ResourceQuotas `workspace-limits` and `workspace-running` in
every user namespace, so they also hold for `kubectl`:

```bash
kubectl -n ws-alice describe resourcequota
```

## Settings in the UI

The page **Settings**, for admins only, changes some Helm values without an upgrade (ADR-0027):

| Tab | Setting | Helm value |
| --- | --- | --- |
| Limits | Default limits per user | `userLimits` |
| Limits | Defaults of containers | `operator.limitRange` |
| Networks | Blocked networks | `operator.egressBlockedCIDRs` |
| Single sign-on | Single sign-on (OIDC) | `webui.oidc` |

- **A value changed here wins over Helm**, also after an upgrade, until **Reset to the Helm value**.
  The page shows for each setting where its value comes from. With `kubectl`:

  ```bash
  kubectl get platformsettings default -o yaml   # "not found": everything comes from Helm
  ```

- Changes apply within seconds to all users. No workspace restarts.
- Each setting is saved on its own. A dot at a tab marks input that is not saved yet; it is kept
  while you look at another tab.
- **Removing a blocked network opens it for every workspace of every user**, at once. The defaults
  protect the pods, services and nodes of the cluster, your internal network, and the metadata
  address of the cloud (`169.254.169.254`), which may hand out credentials. The page therefore asks
  for a confirmation. The API server stays blocked in any case.
- The defaults of containers hardly matter: workspaces and backups set their own resources.
- Every change is in the web UI's log ("Setting changed") with the admin, the old and the new value.

Whoever takes over an admin account can open these networks and send the sign-in to another
provider. Keep the number of admins small.

### Single sign-on in the UI

An admin can set up the sign-in through an OpenID Connect provider without Helm (ADR-0028):

1. Make sure that a **local** admin exists who can sign in with a password. This account undoes a
   wrong setting.
2. Under **Settings → Single sign-on**, copy the **redirect URI**. At the provider, register a
   confidential client for the authorization code flow with this URI.
3. Turn the switch on, enter the issuer and press **Test**. It shows what the provider offers, or why
   it cannot be used.
4. Enter client ID and client secret, and restrict who can sign up with email domains or groups.
   Without a restriction, **every** user of the provider can. Save after the preview.
5. The test cannot prove client ID, secret and redirect URI. Try a sign-in in a private window
   while you stay signed in.

Examples:

| Provider | Issuer | Restricting the sign-up |
| --- | --- | --- |
| Keycloak | `https://<host>/realms/<realm>` | Email domains, for users with a verified email. For groups, add a mapper *Group Membership* with the claim name `groups` to the client, **Add to ID token** on and **Full group path** off, and enter `email` and `profile` as scopes, as Keycloak has no scope `groups` by itself. For realm roles, use the groups claim `realm_access.roles` and turn on **Add to ID token** in the mapper *realm roles* of the client scope `roles` |
| Entra ID | `https://login.microsoftonline.com/<tenant ID>/v2.0` | Groups: add the groups claim under **Token configuration** and enter the **object IDs** of the groups, with `email` and `profile` as scopes. Email domains do not work, because Entra ID does not say whether an email is verified. Use your tenant's ID, not `common` |
| Google | `https://accounts.google.com` | Email domains; Google sends no groups |
| Dex | The `issuer` of its configuration, e.g. `https://dex.example.org` | Email domains or groups, depending on the connector |

If a **private CA** signed the provider's certificate, enter that CA under **CA certificate**.

What a change means for existing users:

- **Turning it off** keeps the settings. Users of the provider are signed out of the app and their
  workspaces and cannot sign in. Their workspaces, volumes and running programs stay, and turning it
  on again brings everything back. An open terminal keeps its connection until it is closed, for at
  most 12 hours; stop the workspace to cut it at once. Local users notice nothing.
- **Another issuer** is another set of users. The users of the old one are signed out; at the new one
  they sign up again and get a new, empty account. The client secret has to be entered again.
- **Another client ID** at the same issuer keeps the accounts with most providers. Entra ID gives
  each user another identity per client, so there they appear as new users.
- Domains and groups are checked at the sign-up only. To lock an existing user out, disable the user
  on the **Users** page.

The preview names the users who are signed out.

**Undoing a wrong setting:** sign in as the local admin and press **Reset to the Helm value**, or
turn the switch off. Without a working admin, use `kubectl`; both take effect within seconds:

```bash
# Turn the sign-in through the provider off, and keep the settings:
kubectl patch platformsettings default --type=merge -p '{"spec":{"oidc":{"enabled":false}}}'
# Or go back to the Helm value:
kubectl patch platformsettings default --type=merge -p '{"spec":{"oidc":null}}'
```

The client secret is in a Secret `oidc-client-<random>` in the namespace of the passwords
(`ide-workspaces-passwords`) and is never shown again. A reset with `kubectl` leaves this Secret behind;
the reset on the page removes it.

The other way are the Helm values of [step 4](#4-register-an-oidc-client-optional), e.g. for a setup
from Git. A setting saved on the page wins over them until it is reset.

## Docker in workspaces

A template can let its workspaces run Docker: `docker: { cpu, memory }` in the values, or the
**Docker** switch on the **Templates** page. Each workspace of the template then gets a rootless
Docker daemon in a sidecar container, with these fixed resources for the daemon and all its
containers together. In the workspace, `docker`, `docker compose` and `docker buildx` work as
usual; images, containers and volumes live in the home volume (`~/.local/share/docker`), survive a
restart and count against its size (`docker system prune` frees space). The sidecar image is
`operator.dockerImage`. Templates without Docker keep the pod as before. Design and decisions:
ADR-0020 in the repository.

**Node requirements.** The pod of a Docker workspace runs in its own user namespace
(`hostUsers: false`). The nodes it can run on need:

| What | Requirement |
| --- | --- |
| Kubernetes | v1.36 or later |
| Container runtime | containerd 2.0 or later, or CRI-O 1.25 or later |
| Linux kernel | 6.3 or later |
| Home volumes | A StorageClass whose filesystem supports ID-mapped mounts (ext4, xfs, btrfs); **not NFS** |
| Device | `/dev/net/tun` from a device plugin as the resource `operator.dockerTunResource` (default `devic.es/tun`): set `tunDevicePlugin.enabled: true`, or offer it with your own plugin (below) |
| Ubuntu 23.10 or later | `sysctl kernel.apparmor_restrict_unprivileged_userns=0` if the daemon cannot create its user namespace; the workspace's **Docker daemon** log in **Diagnostics** shows the error |

**The TUN device plugin.** Kubernetes refuses a `hostPath` volume of `/dev/net/tun` in pods with
their own user namespace, so the Docker daemon gets the device from a device plugin. With
`tunDevicePlugin.enabled: true` the chart runs
[generic-device-plugin](https://github.com/squat/generic-device-plugin) as a DaemonSet in the
release namespace. Its pods mount `/dev` and the kubelet's device-plugin directory from the node,
so the release namespace must allow the Pod Security level `privileged` (namespaces without a
`pod-security.kubernetes.io/enforce` label do). Limit it to the nodes that run workspaces with
`tunDevicePlugin.nodeSelector` and `tolerations`. Check that the nodes offer the device:

```bash
kubectl get nodes -o custom-columns='NODE:.metadata.name,TUN:.status.allocatable.devic\.es/tun'
```

If no node offers it, a Docker workspace stays **Starting** with the scheduler's message, for
example `Insufficient devic.es/tun`.

If a node cannot run the pod, the workspace shows the reason, for example `PodCreationFailed` with
the message of an admission policy (Kyverno, Gatekeeper, a fixed Pod Security level), or a
container that keeps restarting with its log in **Diagnostics**.

**Accepted risks.** Docker stays opt-in per template because the sidecar is the one exception to
the locked-down workspace pod:

- The sidecar runs as UID 1000 without `privileged`, but with seccomp and AppArmor unconfined, an
  unmasked `/proc`, the device `/dev/net/tun`, and the capabilities `SETUID` and `SETGID` (for `newuidmap`
  and `newgidmap`). Its attack surface on the kernel is larger: system calls seccomp would block
  and nested user namespaces. The pod's user namespace maps every ID, root included, to
  unprivileged IDs on the node, which limits what an escape could do.
- While a user has a workspace with Docker, the user's namespace enforces the Pod Security level
  `privileged`; `warn` and `audit` keep reporting what `restricted` would refuse. Only the operator
  creates pods there, and all other pods still meet `restricted`.
- There are no limits per inner container; the sidecar's limits bound all of them together.
- Inner containers reach the internet like the workspace, but not the cluster: the workspace's
  NetworkPolicy applies to them, so the API server, the web UI and other users stay unreachable.
  `-v /:/host` and `--privileged` only reach the sidecar's own namespace, not the node.
- `docker run --privileged` needs a writable sysfs, which some kernels refuse in a nested user
  namespace (seen with 7.0 on GitHub's runners, not with 6.18); such containers then fail with
  `error mounting "sysfs" ... operation not permitted`. Containers without `--privileged` are not
  affected.
- The container `ide`, where users work, is unchanged: UID 1000, no privileges, no capabilities.

## Git credentials

Users store HTTPS tokens for their Git hosts once, under **Account** → **Git credentials**: host
(such as `github.com` or `git.example.com:3000`), username and token, up to 20 hosts. Every
workspace of the user then clones private repositories (**Git repository** in the wizard) and
dotfiles with them, and `git pull` and `git push` work in the terminal without a prompt
(FP-13, ADR-0021).

Tokens users need:

| Host | Token | To clone | To push as well |
| --- | --- | --- | --- |
| GitHub | fine-grained personal access token, limited to the repositories needed | *Contents*: read-only | *Contents*: read and write |
| Gitea | access token | `read:repository` | `write:repository` |
| GitLab | personal access token | `read_repository` | `write_repository` |

How it works:

- The web UI keeps a user's entries in the Secret `user-<username>-git` in
  `ide-workspaces-git-credentials` (chart value `gitCredentials.namespace`) and never shows a
  token again; it does not contact the hosts, so a wrong token shows only when Git uses it (the
  log of `git-clone` in **Diagnostics**, `~/.dotfiles.log`, or the terminal).
- The operator copies the entries as `ws-git-credentials` into the user's namespace, in the
  format of Git's credential store. Every workspace pod mounts it read-only at
  `/var/run/ide-workspaces/git` in the containers `ide`, `git-clone` and `dotfiles`, never in the
  Docker sidecar, and points Git to it through `GIT_CONFIG_*` variables; `~/.gitconfig` stays the
  user's own. Changes reach running workspaces within about a minute, without a restart.
- Git servers inside the cluster stay unreachable from workspaces (network isolation); only hosts
  outside the cluster work.
- Upgrading to this version restarts running workspaces once, because their pods get the mount.

Accepted risks (ADR-0021): everything that runs as the user in the workspace can read the token
file, the user's extensions and tools included, as with a token the user would store there by
hand. Admins see only hosts and usernames in the user administration, but an admin who opens a
user's workspace (ADR-0007) can read the file there; the audit log records such access. Ask users
for tokens limited to the repositories and permissions they need.

## Backups

Users back up the home volumes of their workspaces to **their own S3 bucket** (FP-14, ADR-0022):
on demand, or daily or weekly on a schedule. [restic](https://restic.net) writes the backups in
Jobs of the operator; they are encrypted before they leave the cluster.

### Setting up a target

1. Create a bucket at any S3 provider, and an access key that can read, write and delete in this
   bucket only.
2. **Account** → **Backup target** → **Set up**: endpoint (`https://…`, without the bucket),
   bucket, prefix (default: the username), region if the provider asks for one, and the keys. For a
   server with a private CA, also paste that CA's certificate (PEM). A server at a private address
   must additionally be allowed by an admin, see `allowedCIDRs` below.
3. **Store the encryption password.** The web UI generates it and shows it exactly once. Without it
   nobody can restore the backups after the cluster or the target is gone, admins included. Keep it
   outside the cluster, such as in a password manager.
4. A Job checks the target; the card shows **Ready**, or what is wrong.

Then use **Back up now** or **Backup schedule** in a workspace's menu. Schedules are in UTC; each
workspace starts at its own minute of the chosen hour. A stopped workspace is backed up only if it
ran since its last backup. The **Backups** page lists all backups, also those of deleted
workspaces.

### Restoring

**Backups** → **Restore** opens the create wizard with the backup selected. The new workspace is
*Restoring* until all files are there and then starts; a failed restore never starts a workspace
with part of the files. Backups are never restored into an existing home.

### After losing the cluster

Install ide-workspaces on a new cluster and create the user. The user sets up the same endpoint,
bucket and prefix, switches on **The bucket already holds my backups** and enters the encryption
password. The earlier backups then appear on the **Backups** page. Mind the prefix: it has to be
the old one, even if the username is new.

### Restoring without ide-workspaces

A target is a plain restic repository. With restic 0.17 or newer on any machine:

```bash
export RESTIC_REPOSITORY=s3:https://s3.example.com/<bucket>/<prefix>
export AWS_ACCESS_KEY_ID=<access key> AWS_SECRET_ACCESS_KEY=<secret key>
export RESTIC_PASSWORD=<encryption password>

restic snapshots                                             # the host is the workspace
restic restore --host <workspace> latest --target ./restored # its files, below ./restored
```

Set `AWS_DEFAULT_REGION` if the provider needs a region, and `--cacert <file>` for a private CA.

### What a backup does not cover

- **Docker data** in `~/.local/share/docker`: images, containers and **volumes**. Export a database
  that runs in a Docker volume into the home first, for example with `pg_dump`.
- `~/.cache`, unsaved editor contents, running processes and the workspace's image and settings.
- Consistency of files that change meanwhile: the workspace keeps running during a backup. Stop it
  first for an exact copy. Starting it again waits until its backup is done.
- Protection against the user's own keys: they can delete the backups. Turn on versioning or object
  lock in the bucket if you need that.

Deleting a workspace, the target or the user never deletes data in the bucket. Only **Delete** on
the **Backups** page and the clean-up of scheduled backups do. The clean-up keeps the newest
scheduled backup of each day, week and month as configured, and the oldest one until there are
enough of them; backups started by hand stay until the user deletes them.

### Chart values

```yaml
backups:
  image:                              # restic; mirror it for clusters without access to GHCR
    repository: ghcr.io/restic/restic
    tag: "0.20.0"
  credentialNamespace:                # the users' S3 keys and encryption passwords
    name: ""                          # default <release>-backup-credentials
    create: true
  timeout: 2h                         # limit of one backup, restore or clean-up
  retention:                          # scheduled backups kept per workspace
    daily: 7
    weekly: 4
    monthly: 6
  resources:                          # of the Jobs; large repositories need more memory
    requests: { cpu: 100m, memory: 256Mi }
    limits: { cpu: "1", memory: 1Gi }
  allowedCIDRs: []                    # private S3 servers, opened for backup Jobs only
  caSecret:                           # extra CAs (PEM) trusted for all users; users can add their own
    name: ""                          # a Secret in the system namespace; empty: public CAs only
    key: ca.crt
```

An S3 server at a **private address** is blocked by default, like every private address in
workspaces. List it in `allowedCIDRs`, as narrow as possible (`10.20.0.5/32`): any user can point a
target at these addresses, on every port. Workspaces themselves still cannot reach them.

The Jobs run in the user's namespace as UID 1000 under Pod Security `restricted`, one at a time per
user, with the home mounted read-only for a backup. The web UI stores a target in the Secret
`user-<username>-backup` in `ide-workspaces-backup-credentials` and never contacts the S3 server;
the operator copies it as `ws-backup-credentials` into the user's namespace, where no workspace pod
uses it. Whoever can read Secrets in these namespaces can read the user's backups.

## Dotfiles

Users bring their shell setup with a dotfiles repository: **Account** → **Dotfiles repository**
(an `https://` Git URL; a private one needs [Git credentials](#git-credentials) for its host). The create wizard prefills it, and it can be changed or cleared per
workspace. It is applied **once**, at the first start of a new workspace; later changes to the
repository are pulled by the user (`git -C ~/.dotfiles pull`).

- The repository is cloned into `~/.dotfiles`. If it contains one of `install.sh`, `install`,
  `bootstrap.sh`, `bootstrap`, `script/bootstrap`, `setup.sh`, `setup` or `script/setup` (checked
  in this order), the first one runs in the repository, without input, as user `coder`, with
  `bash` if it is not executable.
- Without such a script, its top-level files and directories starting with `.` (except `.git`) are
  linked into the home; files they replace move to `~/.dotfiles-backup/`.
- The script may take 4 minutes, the clone 1 minute; a failing or hanging script never blocks the
  start. The output is in `~/.dotfiles.log`. A failed clone is tried again at the next start.
- The workspace has no root rights: install into the home (`~/.local/bin`), not with `apt`.

## Ports

A server that runs in a workspace, such as a dev server, has an address of its own for every port:
`https://<port>-<user>-<workspace>.<base domain>`, e.g. `https://8000-alice-backend.example.org`.
Nothing has to be set up. The app is served at `/`, so it needs no root path as under
`/proxy/<port>/`, which keeps working.

- **Opening:** start the server in the terminal. Then use **Open port** in the workspace's menu in
  the web UI, or the **PORTS** view of VS Code: add the port there if it is not listed, and open its
  address.
- **Access:** the same as for the workspace: only its owner and admins, after signing in. Ports
  cannot be shared with other users or made public.
- **Port 8080** is VS Code itself and has no address of its own.
- **HTTP and WebSocket** only; hot reload works. A database port cannot be opened this way.
- **Containers** started with Docker in the workspace: publish the port (`docker run -p 8000:80`).

If the page does not open:

| Message | Reason |
| --- | --- |
| `connect ECONNREFUSED 0.0.0.0:<port>` | Nothing listens on the port over IPv4. Start the server, or let it listen on `127.0.0.1`, e.g. `vite --host 127.0.0.1`. Images built on a base image older than FP-10 need this for servers that listen on `localhost` |
| `Blocked request`, `Invalid Host header` or similar | The framework checks the host. Vite works as it is; for others, allow `.<base domain>` in their settings, e.g. `ALLOWED_HOSTS` in Django |
| `404` | The host is misspelled, or the workspace does not exist |
| `503` | The workspace is not running. A browser tab gets the page with the **Start** button instead |

A frontend on one port cannot simply call an API on another: they are different origins
for the browser, and the access check refuses requests without a cookie of that host. Use the proxy of the
dev server instead, e.g. `server.proxy` in Vite, so the browser only talks to the frontend's port.

## Images

The **Images** page composes workspace images from the base image `ide-workspaces-devbox-base` and
[Dev Container Features](https://containers.dev/features), without writing a Dockerfile. The
cluster builds nothing itself: the images live in a Git repository on GitHub or Gitea, whose CI
builds and pushes them (ADR-0019).

- **Who:** admins and users with the role **image-maintainer** link repositories and edit images.
  Only admins put a built image into a template.
- **Images in Git:** each image is a file `images/<name>/devcontainer.json`. Every save is a commit
  that names the user and must raise the image's version, so a tag is never rebuilt with other
  content. A change in Git since the page was opened is reported rather than overwritten.
- **Builds:** linking commits a build workflow (`.github/workflows/ide-images.yaml` or
  `.gitea/workflows/ide-images.yaml`; do not edit it) and an `images/README.md`. The workflow
  builds every changed image on a push and pushes `<registry>/<name>:<version>`. The page shows
  the last builds with a link to each run, and **Rebuild** repeats a failed one. A version that is
  already in the registry is never built again.
- **Image dialog:** the steps **Basics**, **Features**, **Tools**, **Editor** (VS Code extensions and
  settings) and **Preview** open in any order, so a new version of an image needs only a click on
  **Preview**. A step with an error is marked in red. Nothing is saved before **Commit and build**.
- **Import:** **New image** → **Import devcontainer.json** takes a project's existing
  `devcontainer.json`, pasted or chosen as a file and read in the browser only (comments and
  trailing commas are fine). It fills in the name, the Features from an OCI registry, the VS Code
  extensions and settings and the command-line tools of an image made by ide-workspaces, and saves
  nothing by itself. The file's `image` is shown as a hint only, because an image must build on
  `ide-workspaces-devbox-base`; everything else (`build`, local Features, lifecycle commands, ports,
  environment, mounts, users, other customizations) is listed as not imported, with the reason
  (FP12-F-09).
- **Use in template:** for a built version, the page resolves the digest and sets the template's
  image to `<registry>/<name>:<version>@sha256:…`. Workspaces of the template then show **Update
  available**. The template dialog can do the same: choose the **Image repository** first, then one
  of its images in the menu of the field **Image**.

### Finding Features

**Search** in the step **Features** of the image dialog searches the public catalog of
[containers.dev](https://containers.dev/features) by ID, name, description and keywords (FP-18,
ADR-0029). All words must occur: `aws cli` finds fewer Features than `aws`. **Add** puts a Feature
into the image with its major version, e.g. `ghcr.io/devcontainers/features/node:2`.

| Mark | Meaning |
| --- | --- |
| **Official** | Maintained by the Dev Container project (`ghcr.io/devcontainers/features`). All others are third-party code |
| **Deprecated** | Its publisher no longer maintains it; look for another one |
| **No effect in workspaces** | The Feature asks for something that workspaces do not have, e.g. privileged mode, mounts, an entrypoint or a lifecycle command such as `postCreateCommand`. It can be added, and the rest of it often works. For Docker, use a template with **Docker** instead of `docker-in-docker` |

A Feature runs as root while the image is built, in the CI of the repository. Use only those whose
publisher you trust; the link **Documentation** leads to the source.

**Options (n)** below a Feature lists its options with their values and defaults, also for Features
that were typed in or imported. A click puts an option with its default into the JSON field, where
you change the value. If the catalog has another major version than the image, the dialog says so,
because the options may differ.

The catalog is a help only: a Feature that is not in it, e.g. from your own registry, is typed in with
**Add**, and saving an image never asks the catalog. The build decides whether a Feature works.

For admins: the web UI reads the catalog from `https://containers.dev/static/devcontainer-index.json`
(about 2 MB) on the first use, keeps it in memory and refreshes it every 6 hours at most. It needs
outbound HTTPS to `containers.dev`; the browser does not, and search texts stay in the installation.
`imageManagement.featureIndexURL` names a mirror, e.g. a copy of the file on a web server of your own
(`https` only, without a sign-in; a private CA goes into `imageManagement.caSecret`). An empty value
turns the search off and hides the button. Without an answer the search shows the reason, and
everything else works as before.

### Command-line tools

An image can carry command-line tools such as `kubectl`, `oc`, `clusterctl` or `cf`, so they are in
the terminal of its workspaces at the first start (FP-19, ADR-0030). They are outside the home
volume: they take no space there and are not in the backups.

- **Adding tools:** in the image dialog, step **Tools**. The search covers names,
  programs and descriptions, so `cluster api` finds `clusterctl` and `tofu` finds `opentofu`.
- **Versions:** empty for the newest one, a prefix such as `4.20` for the newest 4.20.x, or an exact
  version. The build picks the version and names it in its log.
- **Updating tools:** save the image with a higher version. The build then takes the newest versions
  that fit; workspaces get them with **Update available**.
- **Own sources:** **Own source** adds a tool that is not in the list, from the releases of a public
  GitHub repository (e.g. `tkn` from `tektoncd/cli`) or from a URL with its SHA-256 checksum. The
  program runs in every workspace of the image, so use only sources you trust. Private repositories
  and downloads with a sign-in are not supported.
- **What belongs into Features instead:** languages such as Node.js, Go or Python, and tools that
  need one or an installer of their own, e.g. Ansible, the Azure CLI or `gcloud`.
- **Two tools with the same program:** `oc` brings a `kubectl` of its own. If `kubectl` is in the
  list, too, that one is used, whatever the order; it also replaces one that a Feature has put into
  `/usr/local/bin`.
- **Size:** many tools take 30 to 150 MB each. A large image takes longer to start on a node that
  does not have it yet.
- **For users:** the tools are read-only. A user who needs another version can still put it into
  `~/.local/bin`, which comes first in a login shell.

The build installs the tools with [mise](https://mise.jdx.dev), which does not stay in the image. It
checks a download against the publisher's checksum or signature where the publisher offers one; for
the others only HTTPS protects the download. An unknown version or a wrong checksum fails the build,
and nothing is pushed.

For admins: the CI runner downloads `mise` and most tools from GitHub, asks `mise-versions.jdx.dev`
for versions, and fetches some tools from the publisher's own server (e.g. `oc` from
`mirror.openshift.com`). The web UI itself connects to none of them: the list of tools comes with the
release and fits the version of `mise` in the build workflow. A tool that `mise` adds later appears
with a newer release of ide-workspaces; until then use an own source.

### VS Code extensions and settings

An image can carry VS Code extensions and editor settings, so its workspaces have them at the first
start without a download (FP-16, ADR-0023).

- **Adding extensions:** in the image dialog, step **Editor**: search by name, e.g. `yaml`, and click
  a hit, or use **Add by ID**, e.g. `redhat.vscode-yaml`. For a fixed version append it to the ID:
  `redhat.vscode-yaml@2.0.0`. Without one the build takes the newest stable version.
- **Open VSX:** extensions come from [open-vsx.org](https://open-vsx.org), not from Microsoft's
  marketplace. Some are missing there, e.g. Pylance (`ms-python.vscode-pylance`). The dialog marks
  them, and an image with a missing extension cannot be saved. Extensions that only a Feature names
  are not installed: add them to the list.
- **Updating extensions:** save the image with a higher version. The build then takes the newest
  versions of all extensions without a fixed one; workspaces get them with **Update available**.
- **For users:** the extensions are listed as built-in (search for `@builtin`). Users can disable
  them, but not update or remove them. Extensions they installed themselves stay in their home; if
  the image has the same one, the newer version is used. Some extensions, e.g. Python, start only
  once the user trusts the folder.
- **Settings:** a JSON object as in VS Code's `settings.json`. They are defaults: the user's own
  settings win, including the few that every new home starts with (Workspace Trust, telemetry,
  update mode, start page, terminal profile). Application-wide settings, such as the proxy, have no
  effect. Settings go into Git and the image, so they must not hold secrets.
- **Existing repositories:** a repository linked with an older release gets the new build workflow
  with the next image that is saved, as a commit of its own.

For the check and the search the web UI needs outbound HTTPS to `open-vsx.org`. It sends only the ID
and the version, or the text of the search. `imageManagement.openVSXURL` names another registry, and
an empty value turns both off; without an answer, images can still be saved. The CI runner needs Open VSX in any case.

### Linking a repository

Create an empty repository, or use one, and link it under **Images** → **Link repository**. The
page checks the access first, and names a missing permission. Images go to the registry of the
repository owner: `ghcr.io/<owner>` on GitHub, `<Gitea host>/<owner>` on Gitea.

| | GitHub | Gitea |
| --- | --- | --- |
| Repository token | Fine-grained PAT for the repository: Contents, Workflows and Actions read and write, Metadata read | Access token with `write:repository` |
| Registry token (the workflow pushes with it) | Not needed; the workflow's `GITHUB_TOKEN` pushes | Token with `write:package`, set as the repository's Actions secrets `IDE_REGISTRY_USER` and `IDE_REGISTRY_TOKEN` |
| Pull credentials (only for private images) | Your GitHub user and a PAT (classic) with `read:packages`; GHCR accepts no fine-grained tokens | A user and a token with `read:package` |

A write permission is only noticed when it is first used: a token without Actions write links
fine, but **Rebuild** then reports the missing permission. Packages pushed from a private GitHub
repository are private; their visibility can only be changed on GitHub.

The web UI keeps the tokens in Secrets of `ide-workspaces-passwords` and never shows them again;
the list only tells whether pull credentials are set, and **Settings** replaces the tokens. Pull credentials
are stored as a `kubernetes.io/dockerconfigjson` Secret in the pull-secret namespace. The operator
copies it as `ws-pull-<repository>` into each user namespace whose workspaces use a template of the
repository, and removes the copy with the last such workspace.

A template gets the pull credentials only while it is linked to the repository: **Use in template**
sets the link, and the template dialog's field **Image repository** shows it. The dialog prefills
the field when the image is in the registry of exactly one linked repository, and warns when an
image in a registry with pull credentials is not linked; without the link, pulling a private
image fails with `401 Unauthorized`.

A repository can be unlinked only while no template uses it. Unlinking deletes its tokens and pull
credentials; the Git repository and the built images stay.

### Chart values

```yaml
imageManagement:
  baseImage:                          # default base image of new images
    repository: ghcr.io/alirionx/ide-workspaces-devbox-base
    tag: ""                           # the chart's appVersion
                                      # (not installing a release? take the tag of your images)
  pullSecretNamespace:
    name: ""                          # default <release>-pull-secrets
    create: true
  caSecret:                           # extra CAs (PEM) for a Gitea or registry with a private CA
    name: ""                          # a Secret in the system namespace; empty: system CAs only
    key: ca.crt
```

`caSecret` lets the web UI reach a self-hosted Gitea with a private CA. The nodes need the same CA
to pull its images, and the Gitea runner's Docker daemon needs it under
`/etc/docker/certs.d/<host>/ca.crt` to push them.

## Upgrading

1. Read the release notes of the new version.
2. Upgrade Envoy Gateway if the release notes name a newer version. Helm does not upgrade its CRDs, so
   they come first:

   ```bash
   helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm --version v1.10.1 \
     --set crds.envoyGateway.enabled=true | kubectl apply --server-side --force-conflicts -f -
   helm upgrade envoy-gateway oci://docker.io/envoyproxy/gateway-helm --version v1.10.1 \
     --namespace envoy-gateway-system --reset-then-reuse-values --wait
   kubectl -n envoy-gateway-system get deployment envoy-gateway \
     -o jsonpath='{.spec.template.spec.containers[*].image}{"\n"}'
   ```

   The last command must print the new version. `--reset-then-reuse-values` (Helm 3.14 or newer) keeps
   your own values and takes the defaults of the new chart. Do not use `--reuse-values`: it also keeps
   the old defaults, among them the image, so the old Envoy Gateway would go on running.

   This leaves the CRDs of the Gateway API as they are, which is right within Envoy Gateway v1.10. For
   a jump from an older minor version follow the
   [upgrade notes of Envoy Gateway](https://gateway.envoyproxy.io/docs/install/install-yaml/).
3. **Apply the CRDs of the chart before the chart.** Helm installs the CRDs from the chart's `crds/`
   directory only on the first install and never upgrades them:

   ```bash
   helm pull oci://ghcr.io/alirionx/charts/ide-workspaces --version <new version> --untar
   kubectl apply --server-side --force-conflicts -f ide-workspaces/crds/
   ```

   `--force-conflicts` takes the CRDs over from Helm, which created them; without it the command stops
   with *conflict with "helm"*.
4. Upgrade the release with the same values file:

   ```bash
   helm upgrade ide-workspaces oci://ghcr.io/alirionx/charts/ide-workspaces \
     --version <new version> -n ide-workspaces-system -f ide-workspaces-values.yaml --wait
   ```

What an upgrade does:

- The web UI rolls over one replica at a time. Users stay signed in, because sessions live in
  cookies sealed with the key in the Secret `ide-workspaces-keys`. Keep that Secret.
- Running workspaces keep running. Only a new default template image shows **Update available** on
  their cards. Exception: the upgrade from 0.1.0 to 0.2.0 restarts running workspaces once, as the command line of code-server changes. Announce it to your users.
- Running workspaces with [Docker](#docker-in-workspaces) restart once with **every** upgrade, because
  the sidecar image has the version of the chart (`operator.dockerImage.tag` pins it). Their
  containers stop; images, volumes and the home stay.
- A linked image repository gets the build workflow of the new version, as a commit of its own, when
  an image is saved the next time.
- Images built on the previous base image keep working. Rebuild them when convenient, so servers that
  listen on `localhost` are reached at their [port's address](#ports).
- [Idle timeouts](#stopping-unused-workspaces) (FP-7) stop nothing until a template or a user sets
  one. The NetworkPolicy of every user namespace gets a rule for the operator; no workspace restarts.
- [Limits](#limits-per-user) (FP-9) apply only after you set some. No workspace restarts. Existing
  users above a new limit keep what they have.
- Home volumes are never deleted or shrunk by an upgrade.

## Uninstalling

`helm uninstall ide-workspaces -n ide-workspaces-system` removes the web UI, the operator and the
Gateway. It leaves these in place: the CRDs, every `WorkspaceUser` and `Workspace`, the user
namespaces with their pods, the home volumes, the namespace `ide-workspaces-passwords` with
the local users' passwords and the repository tokens, the namespace
`ide-workspaces-git-credentials` with the users' Git tokens, the namespace
`ide-workspaces-backup-credentials` with their backup targets, and the linked image repositories
with the pull-secret namespace. Workspaces are then unreachable, but no data is lost.

To remove everything, delete it in this order while the operator still runs:

1. the workspaces, with **Also delete data** in the UI;
2. the retained volumes;
3. the users;
4. only then the release and, if you want, the CRDs.

Deleting the CRDs deletes every remaining resource of these kinds. Backups stay in the users'
buckets.

## Trying it on kind

The repository creates a local cluster with everything from steps 1 to 3 already in place:

- kind with a NetworkPolicy-enforcing CNI;
- Envoy Gateway and cert-manager;
- a local CA instead of Let's Encrypt;
- the base domain `ide-workspace.127.0.0.1.nip.io`, which resolves to your own machine.

You need Docker, kind v0.33 or newer, kubectl, Helm and free ports 80 and 443 on `127.0.0.1`.

```bash
git clone https://github.com/alirionx/ide-workspaces.git && cd ide-workspaces
make kind-up
export KUBECONFIG=$PWD/.kube/kind-ide-workspaces.kubeconfig

helm upgrade --install ide-workspaces oci://ghcr.io/alirionx/charts/ide-workspaces \
  --version 0.2.0 --namespace ide-workspaces-system --create-namespace \
  -f hack/kind/values.yaml --wait
```

Then:

1. Trust the local CA in your browser. `make kind-up` writes it to
   `.kube/kind-ide-workspaces-ca.crt`; import it as a certificate authority. Without this, the
   browser warns on every workspace host.
2. Read the initial password as in [step 7](#7-sign-in-as-the-initial-admin) and open
   `https://app.ide-workspace.127.0.0.1.nip.io`.
3. Create and open a workspace. It is served at
   `https://admin-<name>.ide-workspace.127.0.0.1.nip.io`.

`make kind-down` deletes the cluster again. For development with locally built images, use
`make kind-deploy` instead of `helm install` (see the README).

## Troubleshooting

| Symptom | Look at |
| --- | --- |
| Certificate stays not ready | `kubectl -n ide-workspaces-system describe certificate,certificaterequest,order,challenge`: usually the token's permissions or zone, or a proxied DNS record |
| `app.<base domain>` does not resolve or times out | The wildcard record and the Gateway address (`kubectl get gateway -A`); a load balancer that never got an address |
| Sign-in through OIDC fails | Web UI logs (`kubectl -n ide-workspaces-system logs deploy/ide-workspaces-webui`): issuer URL, client secret, the exact redirect URI. See [Single sign-on in the UI](#single-sign-on-in-the-ui) for undoing a change |
| A workspace shows *No access* | Only the owner and admins may open a workspace. Disabled users cannot open any |
| A port of a workspace does not open | The table in [Ports](#ports) |
| A workspace stops by itself | Its idle timeout: the card shows the time and the stop, see [Stopping unused workspaces](#stopping-unused-workspaces) |
| A card says that it is unknown when the workspace was last used | The operator cannot ask code-server. *Did not answer*: the NetworkPolicy `workspace-isolation` lacks the rule for the operator (flags `--operator-namespace` and `--operator-pod-labels`), or another policy blocks port 8080. *Does not contain its last use*: the image runs another version of code-server; build it on the current base image |
| A workspace is *Failed* with "limit is …" (`LimitExceeded`) | The limits of its user, see [Limits per user](#limits-per-user). Stop another workspace, then restart this one to skip the wait for the next attempt |
| A changed `userLimits`, `operator.egressBlockedCIDRs`, `operator.limitRange` or `webui.oidc` has no effect | It was changed on the **Settings** page, which wins until it is reset, see [Settings in the UI](#settings-in-the-ui) |
| A backup target is *Failed* or a backup fails | The message on the **Account** or **Backups** page. *Does not answer* for a server at a private address: `backups.allowedCIDRs`; *certificate is not trusted*: the **CA certificate** of the target, or `backups.caSecret` for all users |
| `docker: command not found` in a workspace with Docker | Its image builds on a base image older than the Docker support, such as `0.1.0`. Edit the image on the **Images** page: a newer **Base image** and a new version. After the build use it in the template, then **Update from the template** on the workspace |
| A workspace never becomes ready | **Diagnostics** on its card: image pull errors, a full node, a StorageClass without a provisioner |
| A workspace is *Failed* with "keeps failing" or "cannot be pulled" | The template's image: it must exist, be reachable without credentials, and build on `ide-workspaces-devbox-base` (a plain `ubuntu` image has no code-server). Fix the template's image, then **Update the image** on the workspace |
| A workspace can reach internal services | The CNI does not enforce NetworkPolicies, or the address range is missing from the blocked networks (**Settings** page or `operator.egressBlockedCIDRs`; public node addresses are not blocked by default) |
| A user's namespace is not ready (`NamespaceConflict`) | A namespace `ws-<username>` exists that ide-workspaces did not create; the operator leaves it alone. Delete or rename it, or delete the user and choose another name |
