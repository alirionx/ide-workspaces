# ADR-0023: Editor extensions and settings in images

- Status: accepted
- Date: 2026-12-29
- Pack: FP-16
- Refines: ADR-0019 (image definition and build workflow), requirements section 5 "Workspace image",
  FP11-F-03, FP12-F-09

## Context

A `devcontainer.json` names VS Code extensions and settings in `customizations.vscode`. The Dev
Containers CLI only stores them in an image label; installing them is left to the editor that
connects, which code-server does not do. Images of FP-11 therefore start without them.

code-server gets extensions from Open VSX, not from Microsoft's marketplace. Some extensions are
missing there, e.g. `ms-python.vscode-pylance`.

The user decided on 2026-12-29: extensions are fixed parts of the image; the newest version at
build time unless one is named; the web UI checks names against Open VSX; settings come along.

Tried on 2026-12-29 with code-server 4.149.0 in the base image, in a browser:

- Extensions copied into code-server's own directory `/usr/lib/code-server/lib/vscode/extensions`
  are built-in: active at the first start, nothing in the home. Users can disable them, but cannot
  install another version ("is a built-in extension and not allowed to be updated").
- If the home already holds the same extension, the newer version of the two is used. An older one
  in the home is skipped, not deleted.
- `--install-extension` accepts `<id>@<version>`, takes the newest stable version without one,
  installs the members of extension packs, and exits with 1 for an unknown extension. It unpacks
  files only and runs no code of the extension.
- Run as root with `HOME=/home/coder`, it leaves root-owned directories in the home skeleton, and
  the entrypoint then fails.
- A built-in extension that only contributes `configurationDefaults` sets defaults: values in the
  user's settings win. Defaults for one language (`[yaml]`) lose against those of an extension
  loaded later, so its directory has to sort last.
- code-server ignores such defaults for application-wide settings, e.g. `http.proxy`,
  `telemetry.telemetryLevel`, `security.workspace.trust.enabled` and `extensions.autoUpdate`.

## Decision

- **Standard keys.** Extensions and settings live in `customizations.vscode.extensions` and
  `.settings` of `images/<name>/devcontainer.json`, as in any Dev Container. Other keys of
  `customizations.vscode` are kept as they are.
- **Built-in extensions.** The build installs the extensions into a temporary directory and copies
  them into code-server's own extension directory. The home volume is never touched, so nothing
  has to be tracked, and backups do not grow.
- **Settings as defaults.** The build writes a generated extension that carries the settings as
  `configurationDefaults`, in a directory that sorts last.
- **In the build workflow, not in the base image.** After the Dev Containers CLI has built the
  image, the workflow adds one more layer and only then pushes. This works with every base image
  that has code-server, also older ones. Images without extensions and settings are built as
  before.
- **Source label.** The added layer sets `org.opencontainers.image.source` to the image's own
  repository. The base image names `ide-workspaces` there, and GHCR refused the first push of such an
  image ("denied"), as the workflow has no rights in that repository.
- **Only what the file lists.** Extensions that Features name in their own metadata are not
  installed: nobody chose them, and one missing in Open VSX would break the build.
- **Check against Open VSX.** The web UI asks Open VSX whether an extension exists. Only the ID
  and the version are sent. The address is a chart value; an empty one switches the check off, for
  clusters without internet access.
- **Search in Open VSX (added 2026-12-31).** The image dialog searches Open VSX through the backend,
  as hardly anyone knows the IDs by heart. Unlike the catalog of Features (ADR-0029), the registry
  is too large to be kept in memory, so the typed text is sent there, but nothing about the user.
  The same chart value switches it off.
- **The workflow comes first.** Before saving an image the web UI updates an outdated build
  workflow in the repository. Otherwise an old workflow would build the image without its
  extensions and report success.

## Alternatives

- **Copying into the home at every start:** users could update and remove the extensions, but the
  start gets slower, home and backups grow, and removed extensions have to be remembered.
- **Installing at the first start:** needs Open VSX at every first start and gives workspaces of
  one image different versions.
- **Machine settings of code-server:** they win over the user's settings and live in the home.
- **Seeding the user's `settings.json`:** reaches only new homes, never existing ones.

## Consequences

- Users cannot update or remove an extension of the image, only disable it. An update needs a new
  image version and the update of the workspace.
- The base image seeds five settings into the user's `settings.json` (Workspace Trust, telemetry,
  update mode, start page, terminal profile). They count as the user's own and win over the image.
- Extensions that write into their own directory fail, as it belongs to root.
- Workspace Trust stays on: some extensions, e.g. Python, start only once the user trusts the
  folder.
- Settings are part of the Git repository and the image, so they must not hold secrets.
- The behaviour is code-server's, not a documented interface. It has to be tried again with every
  new minor version of code-server (note in `versions.yaml`).
- The web UI gets one more outbound connection, to `open-vsx.org`.
