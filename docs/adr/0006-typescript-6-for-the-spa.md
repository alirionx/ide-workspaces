# ADR-0006: TypeScript 6 for the SPA

- Status: accepted
- Date: 2026-12-04
- Pack: FP-0
- Refines: FP0-F-02 (TypeScript strict)

## Context

TypeScript 7.0, the native compiler, is the current release (7.0.2). It ships without a
programmatic API; `typescript-eslint` 8.74 accepts only `typescript < 6.1`, and `vue-tsc` needs
the same API. capi-navigator runs TypeScript 7 for its Node backend and keeps the TypeScript 6 API
for the tools through an npm alias (its ADR-0001). iac-workspaces has no TypeScript outside the
SPA: the backend is Go, so all TypeScript is checked by `vue-tsc` and linted by
`typescript-eslint`.

## Decision

- `web/` uses plain `typescript ~6.0` (6.0.3), without aliases.
- Renovate keeps `typescript` below 6.1 until `typescript-eslint` and `vue-tsc` support a newer
  API.

## Consequences

- One TypeScript version, the official tooling works unchanged.
- The type check of the SPA does not get the speed-up of TypeScript 7; with a small SPA this is
  irrelevant.
- Revisit when `typescript-eslint` supports TypeScript 7.1 or later; the switch should need no
  code changes.
