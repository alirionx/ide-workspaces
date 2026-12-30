# ADR-0029: Feature search instead of image components

- Status: accepted
- Date: 2026-12-30
- Pack: FP-18 (replaces FP-15)
- Refines: ADR-0019, FP11-F-04

## Context

ADR-0019 split the image management into two stages. Stage 2 (FP-15) was to bring own components
with an `install.sh` editor, a searchable public feature catalog, an impact view, webhooks and the
GitHub App. It was meant for a platform team that maintains many images for many teams and puts the
same tools of its own into them.

On 2026-12-30 the user reviewed FP-15 and found no such need: a handful of images use public Features
only, and FP-11, FP-12 and FP-16 cover the rest (Features, import of a `devcontainer.json`, dotfiles,
extensions and settings). What remains awkward is that the ID of a Feature and its options have to be
looked up on containers.dev and typed in.

Checked on 2026-12-30:

- The Dev Container project publishes its catalog as one JSON file,
  `https://containers.dev/static/devcontainer-index.json`, and as the OCI artifact
  `ghcr.io/devcontainers/index:latest`. Both were about 2 MB and updated the same day.
- It lists 1460 Features in 308 collections, each with ID, version, major version, name,
  documentation link and mostly a description and options (type, default, proposals, description).
  Without unused fields it takes about 0.8 MB.
- It is community data with flaws: 28 Features have no description, one has an option that is not an
  object, and 462 documentation links use `http`.
- Only 8 are marked as deprecated. There are no figures on use or ratings.
- Some Features ask for what an image cannot carry into our workspaces: 13 for `privileged`, 7 for
  capabilities, 95 for mounts, 30 for an entrypoint, 103 for lifecycle commands. The Dev Containers
  CLI only stores these in an image label, which ide-workspaces does not read. Many of them still
  work in part, e.g. Go without its debugger's extra capability.

## Decision

- **FP-15 is dropped.** Only the search is built, as FP-18. The other parts come back only with a
  concrete need, as packs of their own.
- **The web UI's backend reads the catalog** from containers.dev, keeps a reduced copy in memory and
  answers searches from it. Nothing the user types leaves the installation, and the browser needs no
  further address in the Content Security Policy.
- **The address is a chart value**, like that of Open VSX: another one names a mirror, empty turns the
  search off. The catalog is a help, never a condition: every ID can still be typed in, and saving an
  image does not ask the catalog.
- **All Features, official ones first.** Those of the Dev Container project
  (`ghcr.io/devcontainers/features/`) are marked and come first; the others show their publisher. A
  Feature runs as root during the image build, so the dialog says that others than the official ones
  are third-party code.
- **Options stay JSON.** The dialog lists a Feature's options with description, proposals and default,
  and a click puts one into the JSON field.
- **Limits are shown, not enforced.** A Feature that asks for privileges, mounts, an entrypoint or
  lifecycle commands is marked with what does not take effect, and can still be chosen.

## Alternatives

- **A generated form for the options:** more comfortable, but far more code, and the JSON field would
  stay for Features outside the catalog.
- **Only official Features:** safer at first sight, but any ID can be typed in anyway, and useful
  tools such as `apt-packages` come from the community.
- **The browser loads the catalog itself:** containers.dev allows it, but every dialog would load
  2 MB, and every user's address would reach a third party.
- **Ship the catalog with the release:** works without internet access, but ages with every release.
- **The OCI artifact instead of the file:** the same content, but it needs a token exchange and two
  more requests; a mirror of a plain file is easier to run.

## Consequences

- The web UI gets one more outbound connection, to `containers.dev`; without it the dialog works as
  before.
- The format of the catalog is not specified. The web UI reads only the fields it needs and skips
  entries it cannot read; if the format changes, the search says so and nothing else breaks.
- Every web UI replica keeps about 1 MB more in memory once the search is used.
- ADR-0019 stays valid for stage 1; its references to FP-15 are superseded by this ADR.
