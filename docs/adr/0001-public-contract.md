# ADR 0001: The config public contract

- **Status:** Accepted
- **Date:** 2026-12-02
- **Deciders:** Phillarmonic Software
- **Scope:** the v0.1.0 public API of `github.com/concertalis/config`
- **Sources:** ecosystem specification §3 (Configuration), §11, ADR 0003

## Context

Specification §3 states the whole contract in one paragraph: typed schemas with
defaults, validation, documentation and environment-specific overlays;
precedence from defaults through base file, environment file, explicit environment
bindings and CLI overrides; reject unknown keys in strict mode; distinguish unset,
null and zero; resolve secrets through explicit provider interfaces with no secret
value in graph exports, logs or diagnostics; export schema and redacted effective
configuration with provenance; immutable snapshots by default, reload only
explicitly declared reloadable values with validation and atomic replacement; no
silent coercion.

Four of those sentences decide the API:

- **Precedence is a total order**, so a source is a comparable rank rather than a
  set of booleans.
- **Unset, null and zero differ**, so a resolved entry cannot be a plain string
  with an empty default.
- **Provenance is part of the output**, so every entry names its source.
- **Secrets must not leak**, so a redacted view is a first-class operation, not a
  formatter's responsibility.

The file formats are not decided here. The optional `jsonetto` adapter owns
ordered documents; v0.1.0 resolves values a caller already parsed, which keeps the
core module free of a codec and makes the precedence rules testable on their own.

## Decision

### 1. A schema of definitions

A schema is a list of definitions, each with a key, a default and three flags:
required, secret, reloadable. A key is dotted lower-case segments
(`app.port`, `db.password`). `Schema.Validate` rejects an empty or malformed key
and a duplicate. `Schema.Lookup` answers by key.

A setting is a supplied value with a source. It is valid only in one of three
states: unset (no value, not null), null (set and null, no value), or a value
(set, not null, possibly the empty string). Any other combination is refused,
which is what keeps zero and unset apart at the boundary.

### 2. Sources rank; they do not merge

The five sources are ordered: `Default` < `BaseFile` < `EnvironmentFile` <
`Environment` < `Override`. `Resolve` picks, per key, the setting with the highest
rank. Two settings for one key at the same source are a `DuplicateSetting`
problem rather than a coin toss.

There is no deep merge and no per-key overlay of maps. A later source replaces an
earlier one for that key, which is the only rule that stays predictable when two
files disagree.

### 3. Strict mode

`Resolve(schema, settings, strict)` reports `UnknownKey` for a setting whose key
the schema does not declare when `strict` is true, and ignores it when false. The
strict flag is an argument, not a package-level switch, so a test and a production
boot can differ without changing global state.

### 4. Redaction is an operation

`Snapshot.Redacted` returns the same entries with every secret value replaced by
`RedactedValue`. The snapshot itself holds the real value, because the application
needs it; the redacted slice is what a log line, a diagnostic or a graph export
may carry. Making redaction a method means the safe form is one call away and
reviewable, rather than a habit each caller reimplements.

### 5. API sketch for v0.1.0

```go
package config

type Source uint8

const (
	Default Source = iota + 1
	BaseFile
	EnvironmentFile
	Environment
	Override
)

func ParseSource(s string) (Source, error)
func (s Source) String() string
func (s Source) Rank() int

type Definition struct {
	Key        string
	Default    string
	Required   bool
	Secret     bool
	Reloadable bool
}

type Schema struct {
	Definitions []Definition
}

func (s Schema) Validate() error
func (s Schema) Lookup(key string) (Definition, bool)

type Setting struct {
	Key    string
	Value  string
	Set    bool
	Null   bool
	Source Source
}

func (s Setting) Validate() error

type Entry struct {
	Key    string
	Value  string
	Set    bool
	Null   bool
	Source Source
	Secret bool
}

type Snapshot struct {
	Entries []Entry
}

func (s Snapshot) Lookup(key string) (Entry, bool)
func (s Snapshot) Redacted() []Entry

const RedactedValue = "[redacted]"

type ProblemKind uint8

const (
	InvalidSetting ProblemKind = iota + 1
	UnknownKey
	MissingRequired
	DuplicateSetting
)

func (k ProblemKind) String() string

type Problem struct {
	Kind   ProblemKind
	Key    string
	Detail string
}

func (p Problem) Error() string

type Problems []Problem

func (p Problems) Error() string

func Resolve(schema Schema, settings []Setting, strict bool) (Snapshot, Problems)
```

`Resolve` returns an empty snapshot and a non-nil `Problems` when anything is
wrong, so a caller cannot use half a configuration by accident. Entries are sorted
by key and problems by kind then key, so the output is stable across runs.

### 6. Error model

`Problem` is a value that implements `error`, and `Problems` is the batch. The
four kinds are the failures this package can name: a malformed setting, an
undeclared key, a required key with no value, and two settings at one source.
`Error` prints one line per problem, which is what a boot log wants.

Parsing and validation of a single value (`Source`, `Setting`, `Schema`) return a
plain `error` whose message names the field. Domain errors (the database is
unreachable, the certificate expired) belong to the caller; this package resolves
strings and does not interpret them.

### 7. Allowed ecosystem dependencies

`contracts`, plus an optional `jsonetto` adapter for ordered documents, matching
the specification §2 row:

| Component | Allowed direct ecosystem dependencies |
|---|---|
| `config` | `contracts`, optional `jsonetto` adapter |

Neither is published, so v0.1.0 has no `require` line and no nested module. When
they publish, the adapter becomes `config/jsonetto` and the root module keeps only
`contracts`.

### 8. Descriptor node kinds exported to the intelligence graph

v0.1.0 exports none: it resolves a schema the caller passes and writes no
descriptor. When configuration schemas are generated, this component contributes
`config key` nodes and `validates` edges from the §12.1 vocabulary, which is what
the intelligence overview uses to show which key a component reads. That is a
later milestone and is not claimed here.

### 9. Milestone and compatibility

v0.1.0 resolves settings and returns a snapshot in M1. File loading, the jsonetto
adapter, reload and the schema export land later and add types rather than change
these signatures.

## Non-goals

- **A file format.** JSON, YAML and ordered documents arrive through the
  `jsonetto` adapter; the core resolves values.
- **Coercion.** A value is a string here. A typed decode is the caller's step, and
  the decoder reports its own errors instead of hiding them in a silent conversion.
- **A package-level configuration.** No global `Load`, no `init` reading the
  environment. The caller passes settings in.
- **Reload in v0.1.0.** The `Reloadable` flag is recorded; the reload machinery is a
  later decision because atomic replacement needs a lifecycle owner.

## Consequences

The precedence rules are testable without a filesystem, which is the main reason
they are published before the loaders. A caller that wants provenance gets it for
free, and a caller that logs a snapshot gets a redacted one by asking for it.

The cost is that the caller does the parsing. That is deliberate: this module
decides precedence and validation, not document syntax.

## Validation

```console
$ test -s docs/adr/0001-public-contract.md
$ go vet ./...
$ go test -race ./...
$ xdrun ci
```

The probe compiles the sketch; its tests cover each source, the three setting
states, precedence, both strict modes, the four problem kinds, redaction and
determinism. The specification has no Go example for this component, so there is
no example to amend.
