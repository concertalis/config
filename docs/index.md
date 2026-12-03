# Typed configuration for Go with precedence and redaction

A Go library for resolving typed configuration: a schema declares every key, its
default, and whether it is required, secret or reloadable, and five ranked sources
resolve to a snapshot that records where each value came from. It is for services
that need to know which source won, keep unset, null and zero apart, and log a
redacted view without leaking a secret.

> **Status: v0.1.0, contract only.** The v0.1.0 surface is fixed by the
> [public contract ADR](adr/0001-public-contract.md) and compiled in
> `internal/probe`; no implementation ships with the release yet.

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

Ecosystem dependency: `contracts`, with an optional `jsonetto` adapter for
ordered documents. Neither is published yet, so v0.1.0 has no `require` line and
the probe keeps the shared shapes locally.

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
