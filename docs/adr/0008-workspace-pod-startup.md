# ADR-0008: Workspace pod startup – entrypoint seeds, the operator passes arguments

- Status: accepted
- Date: 2026-12-04
- Pack: FP-2
- Refines: requirements section 5 "Child resources of a workspace" (pod spec) and "Workspace image"

## Context

Section 5 lets the operator set the container **command** to `code-server …`, and the image's
entrypoint seeds `/home/coder` only when it is **empty**. Both do not work together:

- A Kubernetes `command` replaces the image's `ENTRYPOINT`, so the seeding entrypoint would never
  run.
- The init container clones `spec.gitRepo` into `/home/coder/project` before the main container
  starts. On the first start the home is then no longer empty, and it would never be seeded.

The clone also takes a user-provided URL; building a shell command from it would allow shell
injection.

## Decision

- The operator sets only **`args`** (`code-server --bind-addr 0.0.0.0:8080 --auth none
  --disable-telemetry --disable-update-check /home/coder/project`). The image's entrypoint
  (`tini -- ide-entrypoint`) seeds the home and then executes these arguments.
- The entrypoint seeds once, guarded by the marker file
  `/home/coder/.local/share/ide-workspaces/seeded`, and copies the skeleton `/etc/skel-ide`
  without overwriting existing files (`cp --update=none`). User changes are never overwritten,
  and a cloned project is kept.
- The init container runs a fixed script with the repository URL in an environment variable,
  never interpolated into the script; a failed clone is logged and does not block the start.
- Template images build on `devbox-base` and keep this entrypoint contract.

## Consequences

- Deleting the marker file re-seeds missing skeleton files on the next start, without touching
  existing ones.
- Images that do not follow the contract still start, because `args` carry the full code-server
  command line, but their home is not seeded.
