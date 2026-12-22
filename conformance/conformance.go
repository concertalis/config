// Package conformance holds reusable checks an adapter runs to prove the
// configuration contract still holds. An adapter passes its own testing handle,
// so this package imports no test framework and depends only on the config root
// and contracts.
package conformance

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/concertalis/config"
	"github.com/concertalis/contracts"
)

// Reporter is the part of testing.TB the checks use. *testing.T satisfies it.
type Reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

//nolint:gosec // the fixture value is a test constant, not a credential
const fixtureSecret = "conformance-secret-value"

// FixtureSchema is the schema the conformance checks resolve.
func FixtureSchema() config.Schema {
	return config.Schema{Definitions: []config.Definition{
		{Key: "app.host", Default: "localhost"},
		{Key: "app.log", Default: "info", Reloadable: true},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
	}}
}

// FixtureInput exercises every non-default source and carries a secret
// reference for the environment provider.
func FixtureInput() config.LoadInput {
	return config.LoadInput{
		BaseFile: []config.LocatedSetting{
			{Key: "app.port", Value: "8080", Set: true, Location: contracts.Location{File: "config/base.conf", Line: 3}},
			{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Location: contracts.Location{File: "config/base.conf", Line: 4}},
		},
		EnvironmentFile: []config.LocatedSetting{
			{Key: "app.host", Value: "environment-file.example", Set: true},
		},
		Environment: []config.LocatedSetting{
			{Key: "app.log", Value: "debug", Set: true},
		},
		Overrides: []config.LocatedSetting{
			{Key: "app.port", Value: "9090", Set: true},
		},
	}
}

// Report collects failures in a slice for a caller that has no testing handle.
type Report struct {
	Failures []string
}

// Helper satisfies Reporter.
func (*Report) Helper() {}

// Errorf satisfies Reporter.
func (r *Report) Errorf(format string, args ...any) {
	r.Failures = append(r.Failures, fmt.Sprintf(format, args...))
}

// Err reports whether any check failed.
func (r *Report) Err() error {
	if len(r.Failures) == 0 {
		return nil
	}
	return errors.New("conformance: " + strings.Join(r.Failures, "; "))
}

// All runs every check that needs no adapter input.
func All(r Reporter) {
	r.Helper()
	Schema(r)
	Layers(r)
	States(r)
	Secrets(r)
	Export(r)
	Reload(r)
}

// Schema checks key validation, lookup and duplicate rejection.
func Schema(r Reporter) {
	r.Helper()
	schema := FixtureSchema()
	if err := schema.Validate(); err != nil {
		r.Errorf("Schema: Validate: %v", err)
	}
	if _, ok := schema.Lookup("app.port"); !ok {
		r.Errorf("Schema: Lookup(app.port) did not find the declared key")
	}
	if _, ok := schema.Lookup("app.missing"); ok {
		r.Errorf("Schema: Lookup(app.missing) found an undeclared key")
	}
	if err := (config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}}).Validate(); err == nil {
		r.Errorf("Schema: Validate accepted a malformed key")
	}
	if err := (config.Schema{Definitions: []config.Definition{{Key: "a.b"}, {Key: "a.b"}}}).Validate(); err == nil {
		r.Errorf("Schema: Validate accepted a duplicate key")
	}
}

// Layers checks the five-layer precedence and the strict unknown-key diagnostic.
func Layers(r Reporter) {
	r.Helper()
	snapshot, diagnostics := config.Load(FixtureSchema(), FixtureInput(), true)
	if len(diagnostics) != 0 {
		r.Errorf("Layers: Load returned diagnostics: %v", diagnostics)
		return
	}
	checks := map[string]struct {
		value  string
		source config.Source
	}{
		"app.host":    {"environment-file.example", config.EnvironmentFile},
		"app.log":     {"debug", config.Environment},
		"app.port":    {"9090", config.Override},
		"db.password": {"env:DB_PASSWORD", config.BaseFile},
	}
	for key, want := range checks {
		entry, ok := snapshot.Lookup(key)
		if !ok {
			r.Errorf("Layers: snapshot is missing %s", key)
			continue
		}
		if entry.Value != want.value || entry.Source != want.source {
			r.Errorf("Layers: %s came from %s, want %s", key, entry.Source, want.source)
		}
	}
	strictSchema := config.Schema{Definitions: []config.Definition{{Key: "app.host", Default: "localhost"}}}
	_, strictDiagnostics := config.Load(strictSchema, config.LoadInput{
		BaseFile: []config.LocatedSetting{{
			Key:      "app.unknown",
			Value:    "surprise",
			Set:      true,
			Location: contracts.Location{File: "config/base.conf", Line: 9},
		}},
	}, true)
	if len(strictDiagnostics) != 1 {
		r.Errorf("Layers: strict Load returned %d diagnostics, want 1", len(strictDiagnostics))
		return
	}
	diagnostic := strictDiagnostics[0]
	if diagnostic.Code != config.CodeUnknownKey || diagnostic.Location.Line != 9 {
		r.Errorf("Layers: strict diagnostic = %s at line %d, want unknown key at line 9", diagnostic.Code, diagnostic.Location.Line)
	}
}

// States checks that unset, null and zero stay distinct.
func States(r Reporter) {
	r.Helper()
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "state.zero"},
		{Key: "state.null"},
		{Key: "state.unset"},
	}}
	snapshot, diagnostics := config.Load(schema, config.LoadInput{
		BaseFile:  []config.LocatedSetting{{Key: "state.zero", Set: true}},
		Overrides: []config.LocatedSetting{{Key: "state.null", Set: true, Null: true}},
	}, true)
	if len(diagnostics) != 0 {
		r.Errorf("States: Load returned diagnostics: %v", diagnostics)
		return
	}
	zero, _ := snapshot.Lookup("state.zero")
	if !zero.Set || zero.Null || zero.Value != "" {
		r.Errorf("States: zero entry was not kept as set-and-empty")
	}
	null, _ := snapshot.Lookup("state.null")
	if !null.Set || !null.Null || null.Value != "" {
		r.Errorf("States: null entry was not kept as set-and-null")
	}
	unset, _ := snapshot.Lookup("state.unset")
	if unset.Set || unset.Null {
		r.Errorf("States: unset entry was not kept unset")
	}
}

// Secrets checks provider resolution, redaction in fmt and JSON, and the
// provider name in a missing-secret failure without ever echoing the value.
func Secrets(r Reporter) {
	r.Helper()
	schema := FixtureSchema()
	snapshot, diagnostics := config.Load(schema, FixtureInput(), true)
	if len(diagnostics) != 0 {
		r.Errorf("Secrets: Load returned diagnostics: %v", diagnostics)
		return
	}
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" {
			return fixtureSecret, true
		}
		return "", false
	})
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		r.Errorf("Secrets: Resolve: %v", err)
		return
	}
	entry, ok := resolved.Lookup("db.password")
	if !ok || entry.Value != fixtureSecret || !entry.Secret {
		r.Errorf("Secrets: resolved secret did not keep the real value in the snapshot")
	}
	redacted := resolved.Redacted()
	for _, item := range redacted {
		if item.Key == "db.password" && item.Value != config.RedactedValue {
			r.Errorf("Secrets: Redacted did not replace the secret value")
		}
	}
	secret := config.NewSecret(fixtureSecret)
	for _, rendered := range []string{secret.String(), fmt.Sprintf("%v %#v %q", secret, secret, secret)} {
		if strings.Contains(rendered, fixtureSecret) || !strings.Contains(rendered, config.RedactedValue) {
			r.Errorf("Secrets: a formatted secret was not redacted")
		}
	}
	encoded, marshalErr := json.Marshal(secret)
	if marshalErr != nil {
		r.Errorf("Secrets: marshal secret: %v", marshalErr)
	} else if strings.Contains(string(encoded), fixtureSecret) || !strings.Contains(string(encoded), config.RedactedValue) {
		r.Errorf("Secrets: JSON form of a secret was not redacted")
	}

	missing := config.NewEnvironmentProvider(func(string) (string, bool) { return "", false })
	_, missingErr := config.NewSecretResolver(missing).Resolve(context.Background(), schema, snapshot)
	if missingErr == nil {
		r.Errorf("Secrets: Resolve accepted a missing secret")
		return
	}
	if !errors.Is(missingErr, config.ErrSecretNotFound) {
		r.Errorf("Secrets: missing secret error is not ErrSecretNotFound")
	}
	if !strings.Contains(missingErr.Error(), "env") {
		r.Errorf("Secrets: missing secret error does not name the provider")
	}
	if strings.Contains(missingErr.Error(), fixtureSecret) || strings.Contains(missingErr.Error(), "DB_PASSWORD") {
		r.Errorf("Secrets: missing secret error leaked the value or reference")
	}
}

// Export checks that every key names its layer, secrets are redacted and the
// JSON is byte-stable.
func Export(r Reporter) {
	r.Helper()
	schema := FixtureSchema()
	snapshot, diagnostics := config.Load(schema, FixtureInput(), true)
	if len(diagnostics) != 0 {
		r.Errorf("Export: Load returned diagnostics: %v", diagnostics)
		return
	}
	exported, err := config.Export(schema, snapshot)
	if err != nil {
		r.Errorf("Export: Export: %v", err)
		return
	}
	for _, entry := range exported.Entries {
		if entry.Source == "" {
			r.Errorf("Export: entry %s has no source layer", entry.Key)
			continue
		}
		if _, parseErr := config.ParseSource(entry.Source); parseErr != nil {
			r.Errorf("Export: entry %s source %q is not a layer", entry.Key, entry.Source)
		}
		if entry.Key == "db.password" && entry.Value != config.RedactedValue {
			r.Errorf("Export: db.password was not redacted")
		}
	}
	first, firstErr := exported.JSON()
	if firstErr != nil {
		r.Errorf("Export: JSON: %v", firstErr)
		return
	}
	second, secondErr := exported.JSON()
	if secondErr != nil {
		r.Errorf("Export: second JSON: %v", secondErr)
		return
	}
	if string(first) != string(second) {
		r.Errorf("Export: JSON is not byte-stable across two runs")
	}
	if strings.Contains(string(first), fixtureSecret) {
		r.Errorf("Export: JSON leaked a secret value")
	}
}

// Reload checks that a reloadable key swaps atomically and a non-reloadable
// change is rejected with the snapshot unchanged.
func Reload(r Reporter) {
	r.Helper()
	schema := FixtureSchema()
	initial, diagnostics := config.Load(schema, FixtureInput(), true)
	if len(diagnostics) != 0 {
		r.Errorf("Reload: Load returned diagnostics: %v", diagnostics)
		return
	}
	reloader, err := config.NewReloader(schema, initial)
	if err != nil {
		r.Errorf("Reload: NewReloader: %v", err)
		return
	}
	same := []config.Setting{
		{Key: "app.host", Value: "environment-file.example", Set: true, Source: config.EnvironmentFile},
		{Key: "app.log", Value: "trace", Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: config.Override},
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}
	if reloadErr := reloader.Reload(context.Background(), same, true); reloadErr != nil {
		r.Errorf("Reload: reloadable reload: %v", reloadErr)
		return
	}
	logLevel, _ := reloader.Snapshot().Lookup("app.log")
	if logLevel.Value != "trace" {
		r.Errorf("Reload: reloadable app.log did not swap")
	}

	before := reloader.Snapshot()
	changed := []config.Setting{
		{Key: "app.host", Value: "environment-file.example", Set: true, Source: config.EnvironmentFile},
		{Key: "app.log", Value: "info", Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "1000", Set: true, Source: config.Override},
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}
	err = reloader.Reload(context.Background(), changed, true)
	if err == nil || !errors.Is(err, config.ErrNotReloadable) {
		r.Errorf("Reload: non-reloadable change was not rejected with ErrNotReloadable")
	}
	if !sameEntries(before, reloader.Snapshot()) {
		r.Errorf("Reload: rejected reload changed the snapshot")
	}
}

func sameEntries(a, b config.Snapshot) bool {
	if len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		if a.Entries[i] != b.Entries[i] {
			return false
		}
	}
	return true
}

// FrameworkFree reports an error when dir/go.mod requires or replaces the
// framework distribution.
func FrameworkFree(dir string) error {
	path := filepath.Join(dir, "go.mod")
	// #nosec G304 -- path is <dir>/go.mod for a module the caller named.
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		for field := range strings.FieldsSeq(line) {
			if field == "github.com/concertalis/concertalis" || strings.HasPrefix(field, "github.com/concertalis/concertalis/") {
				return fmt.Errorf("%s names the framework distribution %s", path, field)
			}
		}
	}
	return nil
}
