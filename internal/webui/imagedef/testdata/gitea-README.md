<!-- Managed by ide-workspaces, do not edit: the web UI restores this file when it differs. -->
# Workspace images

Each directory here is one workspace image of ide-workspaces, defined by its `devcontainer.json`:
a base image, Dev Container Features and, under `customizations.ide-workspaces`, the version and a
description. Edit them in the web UI of ide-workspaces; every save there is one commit to
`images/v1` and raises the version.

The workflow `.gitea/workflows/ide-images.yaml` builds every changed image with the Dev Containers CLI and pushes
it to `gitea.ide-workspace.127.0.0.1.nip.io/ide-test/<name>:<version>` and `:sha-<commit>`. A version is built once: to change an
image, raise its version. Templates of ide-workspaces pin a built version by its digest.

VS Code extensions and editor settings go under `customizations.vscode`, as in any Dev Container:

```json
"vscode": {
  "extensions": ["redhat.vscode-yaml", "golang.go@0.60.0"],
  "settings": { "editor.formatOnSave": true }
}
```

Extensions come from [Open VSX](https://open-vsx.org), in the named version or else the newest
stable one, and are fixed parts of the image; a missing one fails the build. Extensions that only a
Feature names are not installed. Settings are defaults that the user's own settings override; they
must not hold secrets.

Command-line tools go under `customizations.ide-workspaces`: from the list of the web UI, from the
releases of a public GitHub repository, or from a URL with its checksum:

```json
"ide-workspaces": {
  "version": "1.0.0",
  "tools": [
    { "name": "oc", "version": "4.20" },
    { "name": "clusterctl" },
    { "name": "tkn", "github": "tektoncd/cli", "version": "0.47.1" },
    { "name": "acme", "url": "https://example.org/acme-1.2.0.tar.gz", "sha256": "<64 hex digits>" }
  ]
}
```

[mise](https://mise.jdx.dev) installs them under `/opt/ide-tools` while the image is built, in the
named version, the newest one of a prefix such as `4.20`, or else the newest one. An unknown tool or
version and a wrong checksum fail the build.

Images keep the base image's user `coder` (UID 1000), its entrypoint and code-server.
