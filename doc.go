// Package config resolves a typed configuration schema against layered settings
// and returns an immutable snapshot with provenance.
//
// Five sources layer in precedence order: defaults, a base file, an
// environment-specific file, explicit environment bindings and command-line
// overrides. A value that is unset, explicitly null and zero are three different
// things, and the snapshot keeps them apart. A secret is resolved through the
// caller's provider and never appears in a redacted snapshot, a log line or a
// diagnostic.
package config
