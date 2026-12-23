# ADR-0020: Docker inside workspaces with a rootless sidecar

- Status: accepted
- Date: 2026-12-10
- Pack: FP-12
- Supersedes: the decision "Docker inside workspaces: Sysbox `RuntimeClass`" of 2026-12-08
  (requirements section 8)
- Refines: hard rule 7 (CLAUDE.md), NF-02, requirements section 5 "Child resources of a workspace"

## Context

On 2026-12-08, Docker inside workspaces was decided to run through the Sysbox runtime as a
`RuntimeClass`, opt-in per template, with Sysbox on RKE2 to be verified first. Checking the
current state on 2026-12-10 (`versions.yaml`) showed:

- Sysbox v0.7.2 (2026-11-23) supports Kubernetes v1.32 to v1.35 only: "Other versions of
  Kubernetes are not supported." ide-workspaces needs at least v1.34 (Envoy Gateway) and tests on
  v1.37 (kind, envtest).
- Its installer is a privileged DaemonSet that changes the nodes. It supports Ubuntu nodes (and
  Debian since v0.6.3); RKE2 is listed with Ubuntu Focal only, and there it installs CRI-O and
  restarts the kubelet. kind is not mentioned, and Sysbox inside Sysbox is unsupported, so it
  could be tested neither on kind nor in CI.
- Its sample pod runs Docker as root of the pod's user namespace (systemd as PID 1). Our
  workspace container runs as UID 1000 without capabilities, so Docker would have needed a
  separate container anyway.
- User namespaces for pods (`hostUsers: false`) are GA since Kubernetes v1.36. They need
  containerd 2.0 or later (or CRI-O 1.25 or later), runc 1.2 or crun 1.9, and filesystems with
  ID-mapped mounts for every volume of the pod (Linux 6.3 or later because of tmpfs; NFS is not
  supported).
- `docker:dind` needs `privileged`, which would give a workspace user root on the node through
  the Docker socket. `docker:dind-rootless` runs as UID 1000 but needs seccomp and AppArmor
  unconfined, unmasked `/proc` and `/dev/net/tun`.

A spike on kind (Kubernetes v1.37.0, containerd 2.3.4, kernel 6.18) tested both Docker images as a
sidecar of a pod with `hostUsers: false`, next to a container like the workspace container (UID
1000, all capabilities dropped, seccomp `RuntimeDefault`) that reached the daemon only through a
Unix socket on a shared `emptyDir`:

- Rootful `dockerd` (as root of the pod's user namespace, with `SYS_ADMIN` and `NET_ADMIN`, without
  `privileged`) starts, but cannot run a container: the pod's cgroup is owned by the host's root and
  mounted read-only, and a remount is refused. Only a runtime such as Sysbox delegates it.
- Rootless `dockerd` works with four changes:
  - sub-UIDs inside the pod's range 0–65535, since the image's default range starting at 100000
    lies outside it: `rootless:1001:64535` and then `rootless:1:999`, so the inner UIDs 0–65534
    map to the pod's IDs except its root. The second range was added on 2026-12-20, when the
    end-to-end test showed that images with files of `nobody` (65534), such as busybox, do not
    unpack with the first range alone; rootlesskit keeps the order, so the first range maps as
    before and existing Docker data stays valid;
  - seccomp and AppArmor `Unconfined` and `procMount: Unmasked`;
  - `/dev/net/tun` as a `hostPath` volume of type `CharDevice` for slirp4netns. containerd allows
    this device in the device cgroup; the alternative network mode `host` cannot give inner
    containers a network, because the inner user namespace may not enter the pod's network
    namespace;
  - a data root on a volume owned by UID 1000 (an `emptyDir` owned by root fails).
- With these, `docker run`, `docker build` with internet access, published ports (`-p`, reachable
  inside the pod) and `docker compose` with service DNS work.
- Isolation holds:
  - inner containers' traffic leaves through the pod's network namespace, so the user namespace's
    `workspace-isolation` NetworkPolicy applies (API server and web UI blocked, internet reachable);
  - `-v /:/host` shows the sidecar's own filesystem, not the node's;
  - `--privileged` sees no host block devices.
- Limits of inner containers (`--memory`) have no effect, as rootless Docker gets no cgroup
  delegation; all inner containers share the sidecar's limits.
- The image's entrypoint also listens on TCP port 2375 without TLS when `DOCKER_TLS_CERTDIR` is
  empty.

## Decision

- **Rootless sidecar.** A template may enable Docker (`spec.docker` with the sidecar's CPU and
  memory, fixed by the template). Workspaces of such a template get:
  - `hostUsers: false` for the whole pod;
  - a native sidecar container `docker` (an init container with `restartPolicy: Always`) that runs
    rootless `dockerd` as UID 1000 and listens only on the Unix socket
    `/run/user/1000/docker.sock` in an `emptyDir` shared with the workspace container, which gets
    `DOCKER_HOST`;
  - Docker's data root on the home volume (`~/.local/share/docker`), so images and volumes survive
    restarts, count against the home size, and follow the home volume's retention (ADR-0005).
- **Sidecar image.** ide-workspaces builds its own image `ide-workspaces-dockerd` from the pinned
  `docker:<version>-dind-rootless`: the sub-UID ranges `1001:64535` and `1:999`, and an
  entrypoint that starts rootless `dockerd` with the Unix socket only, never TCP.
- **Sidecar security context:** UID and GID 1000, `runAsNonRoot`, seccomp and AppArmor
  `Unconfined`, `procMount: Unmasked`, no `privileged`. All capabilities are dropped except
  `SETUID` and `SETGID`, with `allowPrivilegeEscalation: true`: `newuidmap` and `newgidmap` gain
  them as file capabilities to write the UID and GID maps of the inner user namespace. Verified on
  kind on 2026-12-10: without the two capabilities `newuidmap` fails with "operation not
  permitted", and with `allowPrivilegeEscalation: false` with "Could not set caps".
- **`/dev/net/tun` from a device plugin** (changed on 2026-12-22, the user's choice). The sidecar
  requests one unit of an extended resource (`operator.dockerTunResource`, default
  `devic.es/tun`) instead of a `hostPath` volume. Kubernetes ID-maps every volume of a pod with
  `hostUsers: false`, and the devtmpfs `/dev` of real nodes refuses that: on the RKE2 test cluster
  (Debian 13, kernel 6.12, containerd 2.3.7) the sidecar failed with "failed to set
  MOUNT_ATTR_IDMAP on /dev/net/tun: invalid argument". kind did not show it, as `/dev` of its node
  container is a tmpfs. A device plugin passes the device as a device, which runc creates in the
  container without an ID-mapped mount (verified on the RKE2 cluster: a pod with
  `hostUsers: false` opened `/dev/net/tun` as UID 1000). The chart installs
  [generic-device-plugin](https://github.com/squat/generic-device-plugin) when
  `tunDevicePlugin.enabled` is set (as on kind); a cluster may provide the resource with another
  plugin. A workspace whose pod no node can take shows the scheduler's message and points to the
  plugin when the resource is missing. The rejected alternatives: rootful `dockerd` in the pod's
  user namespace (cannot run containers, see above) and rootlesskit without its own network
  namespace (no Docker networks for inner containers).
- **Workspace container unchanged.** The container `ide` keeps the security context of section 5
  (UID 1000, no privileges, all capabilities dropped, seccomp `RuntimeDefault`). No ServiceAccount
  token is mounted into any container of the pod.
- **Pod Security level per user.** User namespaces enforce the Pod Security Standard
  `restricted` (FP2-F-01); the sidecar violates it and also `baseline` (verified with a server-side
  dry run). The operator therefore sets `pod-security.kubernetes.io/enforce: privileged` on a user's
  namespace only while one of the user's workspaces has `spec.docker` (also a stopped one, or one
  being deleted, until it is gone), and `restricted` otherwise; `warn` and `audit` always stay
  `restricted`, so the sidecar's exceptions remain visible. A workspace with Docker does not apply
  its Deployment before its namespace enforces `privileged`; until then it is `Pending` with the
  `PodReady` reason `WaitingForPodSecurity`. If the operator has no sidecar image, it fails with
  `DockerUnavailable`. A pod refused by admission shows as `Failed` with `PodCreationFailed` and
  the ReplicaSet's message, instead of waiting for the progress deadline. The user's choice
  (2026-12-10) over a fixed `privileged` level for all user namespaces or a separate namespace for
  Docker workspaces.
- **Opt-in per template.** Templates without Docker keep today's pod, without `hostUsers: false`,
  so clusters without user-namespace support and home volumes on NFS keep working.
- **Node requirements for Docker templates:** Kubernetes v1.36 or later, containerd 2.0 or later
  (or CRI-O 1.25 or later), Linux 6.3 or later, and a StorageClass whose filesystem supports
  ID-mapped mounts. The install guide names them, and the end-to-end test runs on kind.

## Consequences

- Hard rule 7 gets an exception for the `docker` sidecar of Docker templates: it runs without
  privileges and as UID 1000, but with seccomp and AppArmor unconfined, unmasked `/proc` and a
  `hostPath` device. A workspace user controls this daemon, so the kernel's attack surface for them
  grows by the syscalls seccomp would block and by nested user namespaces; the pod's user namespace
  maps all of it to unprivileged host IDs. This is an accepted risk, documented in the install
  guide, and the reason Docker stays opt-in per template.
- While a user has a workspace with Docker, their namespace admits any pod. Only the operator
  creates pods there (users have no Kubernetes access, NF-02), and every other pod the operator
  builds still meets `restricted`, which `warn` and `audit` keep reporting.
- Clusters whose own admission policies (Kyverno, Gatekeeper, a Pod Security admission
  configuration with fixed levels) refuse these pods in `ws-*` namespaces cannot run Docker
  templates; the workspace then shows `PodCreationFailed` with the policy's message.
- Limits per inner container are not available; the sidecar's limits bound all of them.
- Docker data counts against the home volume; users free space with `docker system prune`.
- A template switch that turns Docker on or off changes `hostUsers` and therefore recreates the pod,
  like any other change of the pod template.
- Verified on kind on 2026-12-10: the minimum capabilities (above), and the home volume under
  `hostUsers: false` (files on disk stay owned by UID 1000, existing homes keep working when Docker
  is switched on). Verified on the RKE2 test cluster on 2026-12-23 (RKE2 v1.37.2, Debian 13 with
  Linux 6.12, containerd 2.3, Calico, Cinder CSI): the end-to-end test passes with the device
  plugin of the chart; the Cinder home volume mounts ID-mapped and the workspace sees its home as
  UID 1000. Ubuntu's `kernel.apparmor_restrict_unprivileged_userns` (24.04 and later) blocks
  rootlesskit: GitHub's runners (Ubuntu 26.04, 2026-12-20) set it to 1, and an unprivileged user
  namespace on the runner itself fails ("write failed /proc/self/uid_map: Operation not
  permitted"); the end-to-end job therefore sets it to 0, and the install guide names the setting
  for such nodes.
- kind on hosts with DMI data (cloud VMs such as GitHub's runners, not WSL) covers the DMI product
  files in `/sys` with bind mounts; the kernel then refuses the fresh sysfs of every pod with
  `hostUsers: false` ("error mounting sysfs ... operation not permitted", kubernetes-sigs/kind#3436).
  Its createContainer hook covers the same files in every container, which breaks the containers
  that rootless Docker starts in the sidecar. `make kind-up` therefore adds an extra read-only
  sysfs to each node so the check passes, and turns the hook into a no-op (a single node needs no
  distinct product UUID). Real nodes do not cover `/sys` and need nothing.
- `docker run --privileged` needs a writable sysfs. rootlesskit mounts one for its network
  namespace where the kernel allows it (WSL 6.18 on 2026-12-20) and falls back to a read-only one
  otherwise (GitHub's runners with 7.0, where the pod's `/sys` is read-only); privileged inner
  containers then fail with "error mounting sysfs ... operation not permitted", others work. This
  is accepted (the user's choice, 2026-12-21): a refusal keeps the container inside as well. The
  end-to-end test accepts both outcomes and logs the kernel and the daemon's sysfs (read-only on
  the runner, confirmed on 2026-12-22, and on the RKE2 test cluster with Linux 6.12, 2026-12-23),
  so privileged inner containers are refused on both.
- Should a later Sysbox release support the Kubernetes versions in use, it remains an alternative
  that adds cgroup limits per inner container; it would get its own ADR.
