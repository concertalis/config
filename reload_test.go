package config_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/concertalis/config"
)

func reloadSchema() config.Schema {
	return config.Schema{Definitions: []config.Definition{
		{Key: "app.name", Required: true},
		{Key: "app.log", Default: "info", Reloadable: true},
		{Key: "app.port", Default: "8080"},
		{Key: "db.password", Secret: true},
	}}
}

func reloadSettings(name, logLevel string) []config.Setting {
	return []config.Setting{
		{Key: "app.name", Value: name, Set: true, Source: config.BaseFile},
		{Key: "app.log", Value: logLevel, Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "db.password", Value: "reload-s3cret-value", Set: true, Source: config.BaseFile},
	}
}

func newReloaderFixture(t *testing.T) *config.Reloader {
	t.Helper()
	schema := reloadSchema()
	snapshot, problems := config.Resolve(schema, reloadSettings("api", "info"), true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	reloader, err := config.NewReloader(schema, snapshot)
	if err != nil {
		t.Fatalf("NewReloader: %v", err)
	}
	return reloader
}

func entriesEqual(a, b config.Snapshot) bool {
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

func TestReloadSwapsReloadableValues(t *testing.T) {
	t.Parallel()

	reloader := newReloaderFixture(t)
	if err := reloader.Reload(reloadSettings("api", "debug"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snapshot := reloader.Snapshot()
	logLevel, _ := snapshot.Lookup("app.log")
	if logLevel.Value != "debug" || logLevel.Source != config.BaseFile {
		t.Errorf("app.log = %+v, want debug from base file", logLevel)
	}
	name, _ := snapshot.Lookup("app.name")
	if name.Value != "api" {
		t.Errorf("app.name = %q, want api", name.Value)
	}
	redacted := snapshot.Redacted()
	for _, entry := range redacted {
		if entry.Key == "db.password" && entry.Value != config.RedactedValue {
			t.Error("Snapshot.Redacted did not redact db.password")
		}
	}
}

func TestReloadRejectsNonReloadableKeyAndLeavesSnapshotUnchanged(t *testing.T) {
	t.Parallel()

	reloader := newReloaderFixture(t)
	before := reloader.Snapshot()

	err := reloader.Reload(reloadSettings("changed", "debug"), true)
	if err == nil {
		t.Fatal("Reload accepted a change to non-reloadable app.name")
	}
	if !errors.Is(err, config.ErrNotReloadable) {
		t.Fatalf("Reload error = %v, want ErrNotReloadable", err)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after rejecting it")
	}
	name, _ := after.Lookup("app.name")
	if name.Value != "api" {
		t.Errorf("app.name = %q, want api", name.Value)
	}
	logLevel, _ := after.Lookup("app.log")
	if logLevel.Value != "info" {
		t.Errorf("app.log = %q, want info", logLevel.Value)
	}
}

func TestReloadRejectsInvalidSettingsAndLeavesSnapshotUnchanged(t *testing.T) {
	t.Parallel()

	reloader := newReloaderFixture(t)
	before := reloader.Snapshot()

	settings := reloadSettings("api", "debug")
	settings = settings[1:]
	if err := reloader.Reload(settings, true); err == nil {
		t.Fatal("Reload accepted settings missing the required app.name")
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after validation failed")
	}
}

func TestReloaderSnapshotIsAnImmutableCopy(t *testing.T) {
	t.Parallel()

	reloader := newReloaderFixture(t)
	first := reloader.Snapshot()
	first.Entries[0].Value = "mutated"
	second := reloader.Snapshot()
	if second.Entries[0].Value == "mutated" {
		t.Fatal("mutating a returned snapshot changed the reloader's snapshot")
	}
}

func TestReloaderNewRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	schema := reloadSchema()
	if _, err := config.NewReloader(schema, config.Snapshot{}); !errors.Is(err, config.ErrInvalidSnapshot) {
		t.Fatalf("NewReloader error = %v, want ErrInvalidSnapshot", err)
	}
	invalidSchema := config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}}
	if _, err := config.NewReloader(invalidSchema, config.Snapshot{}); err == nil {
		t.Fatal("NewReloader accepted an invalid schema")
	}
}

func TestReloaderConcurrentReadsAndReloads(t *testing.T) {
	t.Parallel()

	reloader := newReloaderFixture(t)
	var group sync.WaitGroup
	readers := 4
	for range readers {
		group.Go(func() {
			for range 100 {
				snapshot := reloader.Snapshot()
				if _, ok := snapshot.Lookup("app.log"); !ok {
					t.Error("snapshot lost app.log during reload")
					return
				}
			}
		})
	}
	group.Go(func() {
		for i := range 50 {
			level := "debug"
			if i%2 == 0 {
				level = "info"
			}
			if err := reloader.Reload(reloadSettings("api", level), true); err != nil {
				t.Errorf("Reload during concurrent reads: %v", err)
				return
			}
		}
	})
	group.Wait()
}

func reloadSecretSchema(reloadable bool) config.Schema {
	return config.Schema{Definitions: []config.Definition{
		{Key: "app.log", Default: "info", Reloadable: true},
		{Key: "db.password", Required: true, Secret: true, Reloadable: reloadable},
	}}
}

func resolveReloadSecret(t *testing.T, schema config.Schema, reference, secretValue string) config.Snapshot {
	t.Helper()
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: reference, Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" || name == "NEW_DB_PASSWORD" {
			return secretValue, true
		}
		return "", false
	})
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		t.Fatalf("SecretResolver.Resolve: %v", err)
	}
	return resolved
}

func secretReloadSettings(logLevel, reference string) []config.Setting {
	return []config.Setting{
		{Key: "app.log", Value: logLevel, Set: true, Source: config.BaseFile},
		{Key: "db.password", Value: reference, Set: true, Source: config.BaseFile},
	}
}

func TestReloadResolvedNonReloadableSecretWithReloadableChange(t *testing.T) {
	t.Parallel()

	const plaintext = "non-reloadable-secret-value"
	schema := reloadSecretSchema(false)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", plaintext)
	reloader, err := config.NewReloader(schema, resolved)
	if err != nil {
		t.Fatalf("NewReloader: %v", err)
	}
	if err := reloader.Reload(secretReloadSettings("debug", "env:DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snapshot := reloader.Snapshot()
	password, _ := snapshot.Lookup("db.password")
	if password.Value != plaintext {
		t.Errorf("db.password value = %q, want the resolved secret", password.Value)
	}
	if password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password reference = %q, want env:DB_PASSWORD", password.Reference)
	}
	logLevel, _ := snapshot.Lookup("app.log")
	if logLevel.Value != "debug" {
		t.Errorf("app.log = %q, want debug", logLevel.Value)
	}
}

func TestReloadReloadableSecretUnchangedReferenceKeepsValue(t *testing.T) {
	t.Parallel()

	const plaintext = "reloadable-secret-value"
	schema := reloadSecretSchema(true)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", plaintext)
	reloader, err := config.NewReloader(schema, resolved)
	if err != nil {
		t.Fatalf("NewReloader: %v", err)
	}
	if err := reloader.Reload(secretReloadSettings("info", "env:DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	password, _ := reloader.Snapshot().Lookup("db.password")
	if password.Value != plaintext {
		t.Errorf("db.password value = %q, want the resolved secret, not the reference", password.Value)
	}
	if password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password reference = %q, want env:DB_PASSWORD", password.Reference)
	}
}

func TestReloadChangedReloadableSecretReferenceResolves(t *testing.T) {
	t.Parallel()

	const newPlaintext = "new-reloadable-secret-value"
	schema := reloadSecretSchema(true)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", "old-reloadable-secret-value")
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "NEW_DB_PASSWORD" {
			return newPlaintext, true
		}
		return "", false
	})
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	if err := reloader.Reload(secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	password, _ := reloader.Snapshot().Lookup("db.password")
	if password.Value != newPlaintext {
		t.Errorf("db.password value = %q, want %q", password.Value, newPlaintext)
	}
	if password.Reference != "env:NEW_DB_PASSWORD" {
		t.Errorf("db.password reference = %q, want env:NEW_DB_PASSWORD", password.Reference)
	}
}

func TestReloadChangedReloadableSecretReferenceWithoutResolverRefused(t *testing.T) {
	t.Parallel()

	const plaintext = "old-reloadable-secret-value"
	schema := reloadSecretSchema(true)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", plaintext)
	reloader, err := config.NewReloader(schema, resolved)
	if err != nil {
		t.Fatalf("NewReloader: %v", err)
	}
	before := reloader.Snapshot()
	err = reloader.Reload(secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true)
	if !errors.Is(err, config.ErrSecretResolutionRequired) {
		t.Fatalf("Reload error = %v, want ErrSecretResolutionRequired", err)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after refusing a changed secret reference")
	}
	password, _ := after.Lookup("db.password")
	if password.Value != plaintext || password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password = %+v, want the original resolved value and reference", password)
	}
}

func TestReloadNonReloadableSecretReferenceChangeRejected(t *testing.T) {
	t.Parallel()

	const plaintext = "non-reloadable-secret-value"
	schema := reloadSecretSchema(false)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", plaintext)
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(
		config.NewEnvironmentProvider(func(string) (string, bool) { return "unused", true }),
	))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	before := reloader.Snapshot()
	err = reloader.Reload(secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true)
	if !errors.Is(err, config.ErrNotReloadable) {
		t.Fatalf("Reload error = %v, want ErrNotReloadable", err)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after rejecting a secret reference change")
	}
	password, _ := after.Lookup("db.password")
	if password.Value != plaintext || password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password = %+v, want the original resolved value and reference", password)
	}
}
