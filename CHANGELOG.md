# Changelog

All notable changes to Config are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and this project adheres
to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Layered configuration loading: `Schema`, `Definition`, `Setting`, `Resolve`
  and `Load` apply the five precedence layers, keep unset, null and zero apart,
  reject unknown keys in strict mode and report them as contracts diagnostics
  carrying the setting's file and line.
- Secret resolution through explicit `Provider` implementations, an
  `EnvironmentProvider` over an injected lookup, and a `Secret` wrapper that
  redacts its string, fmt, JSON, text and slog forms while a
  `SecretResolver` resolves `provider:reference` values; a missing secret
  names the provider, never the value.
- Redacted effective-configuration export with schema and per-key source-layer
  provenance (`Export`, `ExportedConfig.JSON`) and a concurrency-safe
  `Reloader` that validates and atomically swaps only declared reloadable
  values, rejecting non-reloadable changes with the snapshot left unchanged.
- Runnable examples for the primary entry points and a reusable `conformance`
  package of standalone checks, including a framework-distribution dependency
  guard for adapters.
- Intelligence descriptor export under `descriptor`: config key nodes with
  `config-key:` IDs, schema version, source span, optional `module_version`
  (empty when the caller did not know it), evidence category, revision,
  redacted secret defaults and byte-stable golden JSON.

### Fixed

- `SecretError` no longer echoes any part of an unregistered or malformed
  secret setting, including raw values containing a colon. A provider is named
  only when it is registered with the resolver; otherwise the error names the
  configuration key, says no registered provider matched and lists the
  registered provider names. `ErrSecretNotFound` still matches every case.
- `Entry.Reference` remembers the original secret reference, `Snapshot.Redacted`
  clears it, and `Reloader` compares secret entries by reference instead of
  resolved value. `Reload` now takes a context and passes it to the resolver.
  With `NewReloaderWithResolver`, every reload re-resolves every reloadable
  secret that is set and not null so rotated provider values are picked up;
  non-reloadable changes are checked first with no provider calls, provider
  failures leave the snapshot unchanged, and cancellation before the swap leaves
  it unchanged while `Snapshot` stays lock-free. Without a resolver an unchanged
  reloadable reference keeps its resolved value and a changed one fails with
  `ErrSecretResolutionRequired`; a changed non-reloadable reference fails with
  `ErrNotReloadable`.
- Unset settings no longer outrank a real lower-layer value, and a required key
  whose winning state is unset or explicitly null reports `MissingRequired` in
  both `Load`/`Resolve` and `internal/probe`.

## [0.1.0] - 2026-12-03

### Added

- The public contract fixed by [ADR 0001](docs/adr/0001-public-contract.md) and
  compiled by `internal/probe`, so the declared API cannot drift from the
  specification without a failing test.
- The published documentation site and the ecosystem specification reference.

### Notes

- v0.1.0 is a contract release. The importable package holds its documentation
  only; the implementation lands in a later minor version, which may add
  identifiers but cannot remove or change the ones fixed here.

### Added

- Repository skeleton: README, LICENSE (BSD-3-Clause), AGENTS.md, SCAFFOLDING.md.
