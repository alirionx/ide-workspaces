# ADR-0030: Command-line tools in images

- Status: accepted
- Date: 2026-12-30
- Pack: FP-19
- Refines: ADR-0019 (image definition and build workflow), ADR-0023 (the added image layer),
  requirements section 5 "Workspace image"

## Context

DevOps engineers are a main audience of ide-workspaces. They need command-line tools such as
`clusterctl` (Cluster API), `oc` (OpenShift) or `cf` (Cloud Foundry). Today each user downloads them
into the home volume of each workspace: they count against its size, go into the backups and have to
be updated by hand.

Dev Container Features (FP-11) do not solve this well. The public catalog has one Feature each for
`clusterctl`, `oc` and `cf`, all by private persons with 2 stars on GitHub; the one for `oc` was last
changed in 2023 (checked on 2026-12-30).

[mise](https://mise.jdx.dev) is a widely used manager for such tools (MIT, 37,000 stars). Checked and
tried on 2026-12-30 with mise v2026.12.22 in the base image:

- Its registry has 1108 tools. 964 of them, among them the three above, `kubectl`, `helm`, `k9s`,
  `argocd`, `terraform`, `opentofu`, `aws-cli` and `vault`, are available as ready-made programs from
  the publisher (backends `aqua`, `github`, `gitlab` and `http`). The others need a language runtime
  or run plugin scripts, e.g. `ansible` and `azure-cli` (Python) and `gcloud`; `tkn` and `virtctl`
  are missing.
- Seven tools were installed together in 6 seconds and ran as UID 1000 without mise in the image.
  They took between 27 and 134 MB each.
- `latest`, a prefix such as `4.20` and an exact version work. An unknown tool or version is an
  error.
- Programs from any GitHub repository with releases work, and so does a URL with a checksum; a wrong
  checksum is refused.
- `oc` brings its own, older `kubectl`, which hid the separately chosen one, because `oc` came first
  in the list.
- **mise runs template code in its configuration:** a version of `{{ exec(command='...') }}` ran the
  command.
- By default mise reports installations to a service of its project (`use_versions_host_track`).

## Decision

- **A list of tools in the image definition,** in `customizations.ide-workspaces.tools` of
  `images/<name>/devcontainer.json`: a name of the registry with an optional version, or a source of
  its own (GitHub repository, or URL with SHA-256 checksum).
- **mise installs them in the build workflow,** in the layer that ADR-0023 adds after the Dev
  Containers CLI. The programs go to `/opt/ide-tools` and are linked into `/usr/local/bin`, which is
  on the path of every shell. mise itself, its cache and its configuration do not stay in the image.
- **Ready-made programs only.** Backends that run plugins or need a language runtime are switched
  off. Languages and large environments stay with Features.
- **The list ships with the web UI.** It is generated from the registry of the mise version that the
  workflow uses, so both always match. The web UI searches it without any outbound connection.
- **A chosen tool wins.** A program named like a tool of the list comes from that tool, also when
  another tool or a Feature brings one of the same name. Otherwise the first tool of the list wins.
  A Feature that puts a directory of its own in front of the path still comes first; the build log
  says so.
- **Nothing from the file reaches mise unchecked.** Names, versions, repositories, URLs and checksums
  have to match narrow patterns without braces, quotes or white space, in the web UI and again in the
  build. Reporting to the project's service is switched off.
- **Bash completions** come from the tools themselves: the build runs `<program> completion bash` as
  the user of the workspace, for at most five seconds and without the build's secret.
- **mise is pinned** in `versions.yaml` by version and SHA-256 checksum, and checked before it runs.

## Alternatives

- **Features from the catalog:** no maintained ones for many tools, and each is third-party code that
  runs as root during the build.
- **A Feature of our own that wraps mise:** needs a published package and shows up as JSON options
  instead of a list.
- **mise in the workspace, tools chosen by each user:** flexible, but every user installs again, the
  tools fill the home volume and the backups, and versions differ between users. It can be added
  later.
- **aqua instead of mise:** a smaller tool with the same recipes, but without `oc` and `cf`.
- **Debian packages:** most of these tools are not in Debian, or outdated there.
- **All tools in the base image:** every workspace would carry hundreds of MB that few need.

## Consequences

- Image maintainers add a tool in seconds, and workspaces have it at the first start.
- Images grow by the size of their tools; the dialog says so.
- Without a fixed version, the build takes the newest release of that day. The image is pinned by
  digest in templates, so running workspaces do not change unasked.
- mise checks a download against checksums or signatures as far as its recipe names them. Not every
  publisher offers them, so an unchecked download over HTTPS is possible for some tools.
- The runner of the repository downloads from GitHub and the publishers' servers. On GitHub the
  workflow's token avoids the limit for anonymous requests; a Gitea runner has to live with it.
- That token may also push packages, and Dev Container Features run as root and may replace any
  program of their image. The tools are therefore downloaded in the image the `devcontainer.json`
  names, from before its Features, and copied into the finished one; no step with programs of a
  Feature gets the token (security review of 0.2.0). The named image itself is trusted: whoever may
  choose it may also change the workflow.
- The registry repeats tools under their aliases; without those, and without tools that need a
  language runtime or would replace a program of the platform, the list has 917 tools (v2026.12.20).
- A new mise version means a new list, a new workflow and a trial with the test script.
- Private GitHub repositories and downloads that need a sign-in are not supported.
