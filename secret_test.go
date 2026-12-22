package config_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/concertalis/config"
)

func requireRedacted(t *testing.T, label, output, plaintext string) {
	t.Helper()
	if strings.Contains(output, plaintext) {
		t.Fatalf("%s leaked the secret value", label)
	}
	if !strings.Contains(output, config.RedactedValue) {
		t.Fatalf("%s did not use the redaction marker", label)
	}
}

func TestSecretRedactsFmtForms(t *testing.T) {
	t.Parallel()

	const plaintext = "s3cret-value-must-not-leak"
	secret := config.NewSecret(plaintext)
	if secret.Reveal() != plaintext {
		t.Fatal("Reveal did not return the wrapped value")
	}
	if secret.IsZero() {
		t.Fatal("IsZero reported a non-empty secret as zero")
	}
	if !config.NewSecret("").IsZero() {
		t.Fatal("IsZero did not report an empty secret as zero")
	}

	requireRedacted(t, "Secret.String", secret.String(), plaintext)
	requireRedacted(t, "Secret.GoString", secret.GoString(), plaintext)

	var buffer bytes.Buffer
	fmt.Fprintf(&buffer, "%s %v %+v %#v %q", secret, secret, secret, secret, secret)
	requireRedacted(t, "fmt.Printf", buffer.String(), plaintext)
}

func TestSecretRedactsJSONAndText(t *testing.T) {
	t.Parallel()

	const plaintext = "json-s3cret-value-must-not-leak"
	secret := config.NewSecret(plaintext)

	encoded, err := json.Marshal(secret)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	requireRedacted(t, "json.Marshal", string(encoded), plaintext)

	payload := struct {
		Token config.Secret `json:"token"`
	}{Token: secret}
	wrapped, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal payload: %v", err)
	}
	requireRedacted(t, "json.Marshal payload", string(wrapped), plaintext)

	text, err := secret.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	requireRedacted(t, "MarshalText", string(text), plaintext)
}

func TestSecretRedactsSlogOutput(t *testing.T) {
	t.Parallel()

	const plaintext = "slog-s3cret-value-must-not-leak"
	secret := config.NewSecret(plaintext)

	var textBuffer bytes.Buffer
	textLogger := slog.New(slog.NewTextHandler(&textBuffer, nil))
	textLogger.Info("configuration loaded", "secret", secret)
	requireRedacted(t, "slog text handler", textBuffer.String(), plaintext)

	var jsonBuffer bytes.Buffer
	jsonLogger := slog.New(slog.NewJSONHandler(&jsonBuffer, nil))
	jsonLogger.Info("configuration loaded", "secret", secret)
	requireRedacted(t, "slog JSON handler", jsonBuffer.String(), plaintext)
}

func TestEnvironmentProviderResolvesAndRedacts(t *testing.T) {
	t.Parallel()

	const plaintext = "env-s3cret-value-must-not-leak"
	lookup := func(name string) (string, bool) {
		if name == "APP_DB_PASSWORD" {
			return plaintext, true
		}
		return "", false
	}
	provider := config.NewEnvironmentProviderWithPrefix("APP_", lookup)
	if provider.Name() != "env" {
		t.Fatalf("Provider.Name() = %q, want env", provider.Name())
	}
	secret, err := provider.Resolve(context.Background(), "db.password")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if secret.Reveal() != plaintext {
		t.Fatal("Resolve did not return the environment value")
	}
	requireRedacted(t, "resolved secret String", secret.String(), plaintext)

	missingProvider := config.NewEnvironmentProviderWithPrefix("APP_", func(string) (string, bool) {
		return "", false
	})
	_, missingErr := missingProvider.Resolve(context.Background(), "db.password")
	if missingErr == nil {
		t.Fatal("Resolve accepted a missing environment variable")
	}
	if !errors.Is(missingErr, config.ErrSecretNotFound) {
		t.Fatalf("Resolve error = %v, want ErrSecretNotFound", missingErr)
	}
	if !strings.Contains(missingErr.Error(), "env") {
		t.Fatalf("Resolve error %q does not name the provider", missingErr)
	}
	if strings.Contains(missingErr.Error(), plaintext) {
		t.Fatal("Resolve error leaked the secret value")
	}
}

func TestSecretResolverResolvesAndRedactsSnapshot(t *testing.T) {
	t.Parallel()

	const plaintext = "resolver-s3cret-value-must-not-leak"
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
		{Key: "app.name", Default: "concertalis"},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}

	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" {
			return plaintext, true
		}
		return "", false
	})
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		t.Fatalf("SecretResolver.Resolve: %v", err)
	}
	entry, ok := resolved.Lookup("db.password")
	if !ok {
		t.Fatal("db.password is missing from the resolved snapshot")
	}
	if entry.Value != plaintext || !entry.Secret {
		t.Fatal("resolved secret did not keep its real value in the snapshot")
	}
	for _, redacted := range resolved.Redacted() {
		if redacted.Key == "db.password" {
			requireRedacted(t, "Snapshot.Redacted", redacted.Value, plaintext)
		}
	}
}

func TestSecretResolverMissingSecretNamesProviderNotValue(t *testing.T) {
	t.Parallel()

	const plaintext = "never-resolved-s3cret-value"
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}

	provider := config.NewEnvironmentProvider(func(string) (string, bool) {
		return "", false
	})
	_, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err == nil {
		t.Fatal("Resolve accepted a missing secret")
	}
	if !errors.Is(err, config.ErrSecretNotFound) {
		t.Fatalf("Resolve error = %v, want ErrSecretNotFound", err)
	}
	if !strings.Contains(err.Error(), "env") {
		t.Fatalf("Resolve error %q does not name the provider", err)
	}
	for _, forbidden := range []string{plaintext, "DB_PASSWORD"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("Resolve error leaked the secret reference or value")
		}
	}

	unknownSnapshot, unknownProblems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "vault:db/password", Set: true, Source: config.BaseFile},
	}, true)
	if unknownProblems != nil {
		t.Fatalf("Resolve: %v", unknownProblems)
	}
	_, unknownErr := config.NewSecretResolver(provider).Resolve(context.Background(), schema, unknownSnapshot)
	if unknownErr == nil {
		t.Fatal("Resolve accepted an unknown provider")
	}
	if !strings.Contains(unknownErr.Error(), "vault") {
		t.Fatalf("Resolve error %q does not name the missing provider", unknownErr)
	}
	if strings.Contains(unknownErr.Error(), "db/password") {
		t.Fatal("Resolve error leaked the secret reference")
	}
}

func TestSecretResolverMalformedReferenceDoesNotLeakRawValue(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
	}}
	provider := config.NewEnvironmentProvider(func(string) (string, bool) {
		return "", false
	})
	for _, tc := range []struct {
		name      string
		value     string
		forbidden string
	}{
		{"no colon", "hunter2", "hunter2"},
		{"empty provider", ":hunter2", "hunter2"},
		{"empty reference", "env:", "env:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			snapshot, problems := config.Resolve(schema, []config.Setting{
				{Key: "db.password", Value: tc.value, Set: true, Source: config.BaseFile},
			}, true)
			if problems != nil {
				t.Fatalf("Resolve: %v", problems)
			}
			_, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
			if err == nil {
				t.Fatal("Resolve accepted a malformed secret reference")
			}
			if !errors.Is(err, config.ErrSecretNotFound) {
				t.Fatalf("Resolve error = %v, want ErrSecretNotFound", err)
			}
			if strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("Resolve error %q echoed the raw setting value %q", err, tc.forbidden)
			}
			if !strings.Contains(err.Error(), "db.password") {
				t.Fatalf("Resolve error %q does not name the key", err)
			}
		})
	}
}

func TestSecretResolverKeepsReferenceAndRedactionClearsIt(t *testing.T) {
	t.Parallel()

	const plaintext = "reference-s3cret-value-must-not-leak"
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" {
			return plaintext, true
		}
		return "", false
	})
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		t.Fatalf("SecretResolver.Resolve: %v", err)
	}
	entry, _ := resolved.Lookup("db.password")
	if entry.Reference != "env:DB_PASSWORD" {
		t.Fatalf("resolved Reference = %q, want env:DB_PASSWORD", entry.Reference)
	}
	for _, redacted := range resolved.Redacted() {
		if redacted.Key != "db.password" {
			continue
		}
		if redacted.Value != config.RedactedValue {
			t.Errorf("Redacted Value = %q, want %q", redacted.Value, config.RedactedValue)
		}
		if redacted.Reference != "" {
			t.Errorf("Redacted Reference = %q, want empty", redacted.Reference)
		}
	}
}
