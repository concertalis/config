# Config

**Documentation:** <https://concertalis.github.io/config/> — guides, the public contract ADR and the API reference.

Typed configuration schemas, layered precedence, secret resolution and redacted provenance export.

> **Status: v0.2.0.** The public contract in
> [ADR 0001](docs/adr/0001-public-contract.md) is implemented: layered
> resolution, secret resolution and redaction, redacted provenance export,
> atomic reloading, the `conformance` checks and the `descriptor` intelligence
> export.
>
> A `Snapshot` holds real secret values; use `Snapshot.Redacted` or `Export`
> before anything leaves the process.

## Module

```text
github.com/concertalis/config
```

Requires Go 1.27 or later. The module requires
`github.com/concertalis/contracts` v0.1.0 and no other ecosystem dependency. The
optional `jsonetto` adapter for ordered documents is planned and does not ship
in v0.2.0.

## Usage

Declare a schema, resolve ranked settings and read the redacted view:

```go
schema := config.Schema{Definitions: []config.Definition{
	{Key: "app.host", Default: "localhost"},
	{Key: "app.port", Required: true},
	{Key: "db.password", Required: true, Secret: true},
}}
settings := []config.Setting{
	{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
	{Key: "app.port", Value: "9090", Set: true, Source: config.Environment},
	{Key: "db.password", Value: "s3cret", Set: true, Source: config.Environment},
}
snapshot, problems := config.Resolve(schema, settings, true)
fmt.Println(problems == nil) // true
port, _ := snapshot.Lookup("app.port")
fmt.Println(port.Value, port.Source) // 9090 environment
for _, entry := range snapshot.Redacted() {
	if entry.Key == "db.password" {
		fmt.Println(entry.Key, entry.Value) // db.password [redacted]
	}
}
```

`config.Load` accepts located settings from the base file, environment file,
environment bindings and overrides and returns `contracts.Diagnostics` for
invalid or unknown keys in strict mode. A secret reference such as
`env:DB_PASSWORD` is resolved by `config.NewSecretResolver(provider)` or an
`EnvironmentProvider` over an injected lookup.

Reloading takes a context and swaps the snapshot atomically only when every
changed key is declared reloadable:

```go
reloader, err := config.NewReloader(schema, snapshot)
if err != nil {
	return err
}
err = reloader.Reload(context.Background(), nextSettings, true)
```

Use `config.NewReloaderWithResolver(schema, snapshot, resolver)` to pick up
provider rotations: every reload re-resolves every reloadable secret that is set
and not null, and one provider failure fails the whole reload with the snapshot
unchanged. `NewReloader` has no resolver and cannot see rotated secret values: an
unchanged reference keeps its current value and a changed reference is refused
with `ErrSecretResolutionRequired`. Non-reloadable changes are checked before
any provider call. Runnable versions live in `example_test.go`, and
`go test ./...` executes them.

## Secrets and redaction

A resolved `Snapshot` stores the real secret values so callers can use them.
`Snapshot.Redacted()` replaces the value of every key declared `Secret` with
`[redacted]` and clears its reference; all other values stay readable.
`config.Export` produces the effective configuration with the same redaction,
plus schema and per-key source provenance. Use one of those views for anything
that leaves the process, and declare every sensitive key `Secret`: an undeclared
one is not redacted. The `Secret` type redacts its string, fmt, JSON, text and
slog forms.

## What v0.2.0 does not do

- No configuration-file parser or format: callers supply `Setting` and
  `LocatedSetting` values; the `jsonetto` adapter for ordered documents is
  planned, not shipped.
- No built-in provider other than `EnvironmentProvider` over an injected lookup.
- No file watcher or background reload driver: `Reloader.Reload` runs when the
  caller invokes it.
- No CLI, no global registry and no implicit I/O.

## Place in the ecosystem

| | |
|---|---|
| Layer | foundation |
| Umbrella milestone | M1 |
| Ecosystem dependencies | `contracts` |
| Optional adapters | `jsonetto` (planned) |
| Used by | `kernel`, `concertalis` |

Every Concertalis component works without the framework distribution, an LLM,
MCP, a network connection or telemetry.

## License

BSD-3-Clause. See [LICENSE](LICENSE).

---

Part of the Concertalis ecosystem. A Phillarmonic Software project.
