package config_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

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
	if err := reloader.Reload(context.Background(), reloadSettings("api", "debug"), true); err != nil {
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

	err := reloader.Reload(context.Background(), reloadSettings("changed", "debug"), true)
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
	if err := reloader.Reload(context.Background(), settings, true); err == nil {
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
			if err := reloader.Reload(context.Background(), reloadSettings("api", level), true); err != nil {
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
	if err := reloader.Reload(context.Background(), secretReloadSettings("debug", "env:DB_PASSWORD"), true); err != nil {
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
	if err := reloader.Reload(context.Background(), secretReloadSettings("debug", "env:DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snapshot := reloader.Snapshot()
	password, _ := snapshot.Lookup("db.password")
	if password.Value != plaintext {
		t.Errorf("db.password value = %q, want the resolved secret, not the reference", password.Value)
	}
	if password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password reference = %q, want env:DB_PASSWORD", password.Reference)
	}
	logLevel, _ := snapshot.Lookup("app.log")
	if logLevel.Value != "debug" {
		t.Errorf("app.log = %q, want debug", logLevel.Value)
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
	if err := reloader.Reload(context.Background(), secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true); err != nil {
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
	err = reloader.Reload(context.Background(), secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true)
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
	err = reloader.Reload(context.Background(), secretReloadSettings("info", "env:NEW_DB_PASSWORD"), true)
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

//nolint:govet // fieldalignment: test stub fields grouped by mutable state.
type stubProvider struct {
	name    string
	mu      sync.Mutex
	calls   []string
	resolve func(ctx context.Context, key string) (config.Secret, error)
}

func (p *stubProvider) Name() string {
	if p.name == "" {
		return "env"
	}
	return p.name
}

func (p *stubProvider) Resolve(ctx context.Context, key string) (config.Secret, error) {
	p.mu.Lock()
	p.calls = append(p.calls, key)
	p.mu.Unlock()
	return p.resolve(ctx, key)
}

func (p *stubProvider) CallCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func resolveWithProvider(t *testing.T, schema config.Schema, reference string, provider config.Provider) config.Snapshot {
	t.Helper()
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: reference, Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		t.Fatalf("SecretResolver.Resolve: %v", err)
	}
	return resolved
}

func TestReloadRotatesReloadableSecretWithUnchangedReference(t *testing.T) {
	t.Parallel()

	schema := reloadSecretSchema(true)
	var mu sync.Mutex
	current := "old-secret-value"
	provider := &stubProvider{resolve: func(context.Context, string) (config.Secret, error) {
		mu.Lock()
		defer mu.Unlock()
		return config.NewSecret(current), nil
	}}
	resolved := resolveWithProvider(t, schema, "env:DB_PASSWORD", provider)
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}

	mu.Lock()
	current = "rotated-secret-value"
	mu.Unlock()

	if err := reloader.Reload(context.Background(), secretReloadSettings("info", "env:DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	password, _ := reloader.Snapshot().Lookup("db.password")
	if password.Value != "rotated-secret-value" {
		t.Errorf("db.password value = %q, want rotated-secret-value", password.Value)
	}
	if password.Reference != "env:DB_PASSWORD" {
		t.Errorf("db.password reference = %q, want env:DB_PASSWORD", password.Reference)
	}
	if calls := provider.CallCount(); calls < 2 {
		t.Errorf("provider calls = %d, want at least 2 (initial and reload)", calls)
	}
}

func TestReloadRotatesSecretAlongsideReloadableChange(t *testing.T) {
	t.Parallel()

	schema := reloadSecretSchema(true)
	var mu sync.Mutex
	current := "old-secret-value"
	provider := &stubProvider{resolve: func(context.Context, string) (config.Secret, error) {
		mu.Lock()
		defer mu.Unlock()
		return config.NewSecret(current), nil
	}}
	resolved := resolveWithProvider(t, schema, "env:DB_PASSWORD", provider)
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}

	mu.Lock()
	current = "rotated-secret-value"
	mu.Unlock()

	if err := reloader.Reload(context.Background(), secretReloadSettings("debug", "env:DB_PASSWORD"), true); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snapshot := reloader.Snapshot()
	password, _ := snapshot.Lookup("db.password")
	if password.Value != "rotated-secret-value" {
		t.Errorf("db.password value = %q, want rotated-secret-value", password.Value)
	}
	logLevel, _ := snapshot.Lookup("app.log")
	if logLevel.Value != "debug" {
		t.Errorf("app.log = %q, want debug", logLevel.Value)
	}
}

func TestReloadProviderFailureLeavesSnapshotUnchanged(t *testing.T) {
	t.Parallel()

	schema := reloadSecretSchema(true)
	const plaintext = "old-secret-value"
	calls := 0
	provider := &stubProvider{resolve: func(context.Context, string) (config.Secret, error) {
		calls++
		if calls == 1 {
			return config.NewSecret(plaintext), nil
		}
		return config.Secret{}, errors.New("provider unavailable")
	}}
	resolved := resolveWithProvider(t, schema, "env:DB_PASSWORD", provider)
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	before := reloader.Snapshot()

	reloadErr := reloader.Reload(context.Background(), secretReloadSettings("debug", "env:DB_PASSWORD"), true)
	if reloadErr == nil {
		t.Fatal("Reload succeeded while the provider failed")
	}
	if strings.Contains(reloadErr.Error(), plaintext) {
		t.Errorf("Reload error leaked the secret value: %q", reloadErr)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after a provider failure")
	}
	password, _ := after.Lookup("db.password")
	if password.Value != plaintext {
		t.Errorf("db.password value = %q, want %q", password.Value, plaintext)
	}
	logLevel, _ := after.Lookup("app.log")
	if logLevel.Value != "info" {
		t.Errorf("app.log = %q, want info", logLevel.Value)
	}
}

func TestReloadCancellationWhileProviderBlocked(t *testing.T) {
	t.Parallel()

	schema := reloadSecretSchema(true)
	resolved := resolveReloadSecret(t, schema, "env:DB_PASSWORD", "old-secret-value")
	started := make(chan struct{})
	blocking := &stubProvider{resolve: func(ctx context.Context, _ string) (config.Secret, error) {
		close(started)
		<-ctx.Done()
		return config.Secret{}, ctx.Err()
	}}
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(blocking))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	before := reloader.Snapshot()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- reloader.Reload(ctx, secretReloadSettings("debug", "env:DB_PASSWORD"), true)
	}()
	<-started

	snapshotCh := make(chan config.Snapshot, 1)
	go func() {
		snapshotCh <- reloader.Snapshot()
	}()
	select {
	case snapshot := <-snapshotCh:
		if !entriesEqual(before, snapshot) {
			t.Fatal("Snapshot changed while the reload was blocked")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Snapshot blocked on a reload in progress")
	}

	cancel()
	select {
	case reloadErr := <-done:
		if !errors.Is(reloadErr, context.Canceled) {
			t.Fatalf("Reload error = %v, want context.Canceled", reloadErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Reload did not return after cancellation")
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after cancellation")
	}
}

func TestReloadCancelledContextMakesNoProviderCalls(t *testing.T) {
	t.Parallel()

	schema := reloadSecretSchema(true)
	provider := &stubProvider{resolve: func(context.Context, string) (config.Secret, error) {
		return config.NewSecret("unused"), nil
	}}
	resolved := resolveWithProvider(t, schema, "env:DB_PASSWORD", provider)
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	before := reloader.Snapshot()
	callsBefore := provider.CallCount()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	reloadErr := reloader.Reload(ctx, secretReloadSettings("debug", "env:DB_PASSWORD"), true)
	if !errors.Is(reloadErr, context.Canceled) {
		t.Fatalf("Reload error = %v, want context.Canceled", reloadErr)
	}
	if calls := provider.CallCount(); calls != callsBefore {
		t.Errorf("provider calls = %d, want %d", calls, callsBefore)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after cancellation")
	}
}

func TestReloadRefusedChangeMakesNoProviderCalls(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.name", Required: true},
		{Key: "app.log", Default: "info", Reloadable: true},
		{Key: "db.password", Secret: true, Reloadable: true},
	}}
	const plaintext = "secret-value"
	provider := &stubProvider{resolve: func(context.Context, string) (config.Secret, error) {
		return config.NewSecret(plaintext), nil
	}}
	initial, problems := config.Resolve(schema, []config.Setting{
		{Key: "app.name", Value: "api", Set: true, Source: config.BaseFile},
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, initial)
	if err != nil {
		t.Fatalf("SecretResolver.Resolve: %v", err)
	}
	reloader, err := config.NewReloaderWithResolver(schema, resolved, config.NewSecretResolver(provider))
	if err != nil {
		t.Fatalf("NewReloaderWithResolver: %v", err)
	}
	before := reloader.Snapshot()
	callsBefore := provider.CallCount()

	reloadErr := reloader.Reload(context.Background(), []config.Setting{
		{Key: "app.name", Value: "changed", Set: true, Source: config.BaseFile},
		{Key: "app.log", Value: "debug", Set: true, Source: config.BaseFile},
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	if !errors.Is(reloadErr, config.ErrNotReloadable) {
		t.Fatalf("Reload error = %v, want ErrNotReloadable", reloadErr)
	}
	if calls := provider.CallCount(); calls != callsBefore {
		t.Errorf("provider calls = %d, want %d; refused reload must not call providers", calls, callsBefore)
	}
	after := reloader.Snapshot()
	if !entriesEqual(before, after) {
		t.Fatal("Reload changed the snapshot after rejecting a non-reloadable change")
	}
}
