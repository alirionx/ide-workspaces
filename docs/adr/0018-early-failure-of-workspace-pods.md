# ADR-0018: Early failure of workspace pods

- Status: accepted
- Date: 2026-12-09
- Pack: FP-2 (fix after FP-8)
- Refines: FP2-F-09, the operator's RBAC in section 4

## Context

The operator derived a workspace's phase from its Deployment only. A pod whose container can never
start, for example from a template image without code-server (`exec: "code-server": executable file
not found`), crash-loops while the Deployment still reports progress. The workspace stayed in
`Starting` until the Deployment's progress deadline of 10 minutes ran out, although the kubelet
knew after seconds that the start would never succeed. The cause was only visible in the
diagnostics.

## Decision

The operator also reads the pods of a workspace (label `ide.appscape.xyz/workspace`) and watches
them, with its cache limited to pods it manages, like the other child resources. A pod that is not
being deleted fails the workspace at once, with phase `Failed` and the condition `PodReady=False`,
when one of its containers (init containers included) waits in a state that needs a change to
recover:

| Container state | Reason of `PodReady` | Message |
| --- | --- | --- |
| `CrashLoopBackOff` | `ContainerFailing` | The last termination's message, or its exit code; for the `ide` container a hint that the image must build on `ide-workspaces-devbox-base` |
| `ImagePullBackOff`, `ErrImageNeverPull`, `InvalidImageName` | `ImagePullFailed` | The image and the kubelet's message |
| `CreateContainerConfigError` | `ContainerFailing` | The kubelet's message |

Messages are cut at 300 characters. A first `ErrImagePull` does not count, because a pull may
succeed on retry; the kubelet's back-off follows within seconds. A ready pod still means `Running`,
and the progress deadline stays as the fallback for everything else.

## Consequences

- A broken template image shows as `Failed` with its cause on the card within seconds.
- The phase recovers on its own: once a pod runs, for example after a transient pull error or an
  image update, the workspace is `Running` again. The Deployment keeps retrying meanwhile.
- The operator's ClusterRole grows by `pods: get, list, watch`. Every pod status change of a
  workspace triggers a reconcile, which is cheap because all reads come from the cache and the
  writes are server-side applies of unchanged objects.
