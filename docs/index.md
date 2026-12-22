# Typed configuration for Go with precedence and redaction

A Go library for resolving typed configuration: a schema declares every key, its
default, and whether it is required, secret or reloadable, and five ranked sources
resolve to a snapshot that records where each value came from. It is for services
that need to know which source won, keep unset, null and zero apart, and log a
redacted view without leaking a secret.

> **Status: v0.2.0.** The public contract in
> [ADR 0001](adr/0001-public-contract.md) is implemented: layered resolution,
> secret resolution and redaction, redacted provenance export, atomic
> reloading, the `conformance` checks and the `descriptor` intelligence export.

## What it does

- **A schema, not a bag of keys.** Every key is declared with a default and
  whether it is required, secret or reloadable.
- **Precedence, stated once.** Defaults, then the base file, then the environment
  file, then explicit environment bindings, then command-line overrides.
- **Three states.** Unset, explicitly null and zero are different values and stay
  different.
- **Provenance.** Each resolved entry records the source it came from, so a
  surprising value can be traced without a debugger.
- **Redaction.** A secret is resolved by the caller's provider and replaced in the
  redacted snapshot, so it never reaches a log or a diagnostic.
- **Strict mode.** An unknown key is an error when the schema says so, not a
  silent no-op.
- **Reloading.** A `Reloader` validates a candidate and swaps only declared
  reloadable keys. `Reload` takes a context and passes it to the resolver;
  `NewReloaderWithResolver` re-resolves every reloadable secret on each reload
  so provider rotations are picked up. `NewReloader` has no resolver and cannot
  see rotated secrets, and one provider failure fails the whole reload with the
  snapshot unchanged.
- **Intelligence descriptors.** `config/descriptor` exports config key nodes
  with schema version, source span, evidence and redacted secret defaults.

```mermaid
flowchart LR
    S1["Default"] --> S2["BaseFile"] --> S3["EnvironmentFile"] --> S4["Environment"] --> S5["Override"]
    S5 -->|"ranked, not merged"| Resolve["Resolve"]
    Resolve --> Snapshot["Snapshot"]
    Snapshot --> Entry["Entry<br/>Value + Source"]
    Snapshot -->|"Redacted()"| Redacted["Redacted entries<br/>RedactedValue"]
```

Sources are ranked rather than merged, so the winning `Entry.Source` alone
explains any resolved value, and redaction reads a snapshot instead of resolving
the configuration a second time.

## Module

```text
github.com/concertalis/config
```

Requires Go 1.27 or later. `go.mod` requires
`github.com/concertalis/contracts` v0.1.0; no other ecosystem dependency is
imported. The optional `jsonetto` adapter for ordered documents is planned and
does not ship in v0.2.0.

## Secrets and redaction

A resolved `Snapshot` holds real secret values so callers can use them.
`Snapshot.Redacted()` replaces the value of every key declared `Secret` with
`[redacted]` and clears its reference; all other values stay readable.
`config.Export` produces the effective configuration with the same redaction,
plus schema and per-key source provenance. Use one of those views for anything
that leaves the process, and declare every sensitive key `Secret`: an undeclared
one is not redacted. The `Secret` type redacts its string, fmt, JSON, text and
slog forms.

## What v0.2.0 does not do

- No configuration-file parser or format: callers supply `Setting` and
  `LocatedSetting` values; the `jsonetto` adapter is planned.
- No built-in provider other than `EnvironmentProvider` over an injected lookup.
- No file watcher or background reload driver; `Reloader.Reload` runs when
  called.
- No CLI, no global registry and no implicit I/O.

## Development

```bash
xdrun --list
xdrun ci
```

The library has no CLI, so there is no binary to build or package.

## License

BSD-3-Clause. See [LICENSE](https://github.com/concertalis/config/blob/master/LICENSE).

---

Part of the Concertalis ecosystem. A Phillarmonic Software project.
