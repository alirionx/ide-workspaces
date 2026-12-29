# ADR-0026: Limits per user

- Status: accepted
- Date: 2026-12-29
- Pack: FP-9
- Refines: ADR-0004, ADR-0022, requirements section 4 "RBAC", section 5

## Context

Templates limit a single workspace, but nothing limits how many workspaces a user has or what they
use together. As requests equal limits, one user can reserve the whole cluster.

The user decided on 2026-12-29: CPU and memory count only for running workspaces; the installation
has a default for everyone, and admins set exceptions per user; admins follow the same rules;
retained home volumes count towards the storage.

Checked on 2026-12-29 on kind with a ResourceQuota in the namespace of a test user:

- `count/workspaces.ide.appscape.xyz` works for our custom resource: the API server refused the third
  of two allowed workspaces with "exceeded quota", also for `kubectl`.
- A second workspace over the CPU limit was created, but its pod was refused. The workspace became
  *Failed* with the message of Kubernetes, which users do not understand.
- After the first workspace was stopped, the second one ran within 9 seconds without any action.
  Kubernetes retries at growing intervals, so this can take longer after a long wait.
- Stopping one workspace and starting another at the same moment worked: it ran after 11 seconds.
- Lowering the quota below the use left the running pod alone.
- A quota with the scope `NotTerminating` does not count a pod with `activeDeadlineSeconds`. The pods
  of our backup Jobs do not set it; only the Jobs themselves do.

Not tried: a quota on growing a volume, because the StorageClass of kind cannot grow volumes. This
is part of the acceptance on RKE2.

## Decision

- **Two layers.** The web UI checks before it writes and explains the refusal. ResourceQuotas in the
  user namespace enforce the same limits, also for `kubectl` and for two requests at the same time.
- **Two ResourceQuotas**, because a scope for pods cannot be combined with volumes and object counts:
  `workspace-limits` for the number of workspaces and the storage, `workspace-running` for CPU and
  memory with the scope `NotTerminating`.
- **Backup Jobs do not count.** Their pods get `activeDeadlineSeconds`, which takes them out of the
  scope. Otherwise a user at the limit could not back up. They stay bounded: fixed resources, one Job
  at a time per user.
- **Own limits replace the default as a whole.** A user without `spec.limits` has the default. With
  it, exactly these values apply, and a missing field is unlimited. So no special value for
  "unlimited" is needed, and the resource shows what applies.
- **Lowering a limit stops nothing.** Whoever is above a limit keeps what runs. The web UI refuses
  restarts and changes that replace the pod, because the new pod would be refused and the workspace
  would be gone.
- **One calculation.** `internal/limits` computes limits and use for the operator and the web UI, and
  a test compares it with the pods the builder creates.

## Alternatives

- **Checks only in the web UI:** two requests at the same time could pass both, and `kubectl` is not
  limited.
- **Only ResourceQuotas:** the workspace is created and then fails with a message of Kubernetes; the
  user learns of the limit too late.
- **A validating webhook:** needs a certificate and an endpoint that must always answer. Quotas are
  built in.
- **Counting stopped workspaces for CPU and memory:** no longer fits the idle shutdown, which gives
  these resources back.
- **Own limits per field on top of the default:** needs a special value for "unlimited", and it is
  harder to see what applies to a user.
- **Limits per role:** no exceptions for single people; can follow later.

## Consequences

- Limits reserve nothing. Their sum may exceed the cluster; then workspaces wait as before.
- A changed default does not reach users with own limits.
- A pod that is replaced while its user is above a limit, e.g. after a node failed or an upgrade of
  the operator changed the pods, does not start again. The card names the reason.
- The operator gets the right to manage ResourceQuotas. Web UI and operator get the same default from
  the chart, and admins can override it in the UI (ADR-0027).
