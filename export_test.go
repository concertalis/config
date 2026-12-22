package config_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/concertalis/config"
)

func exportFixture(t *testing.T) (config.Schema, config.Snapshot) {
	t.Helper()
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "api.token", Default: "default-secret-value", Secret: true},
		{Key: "app.endpoint", Default: "http://default"},
		{Key: "app.host", Default: "localhost"},
		{Key: "app.log", Default: "info", Reloadable: true},
		{Key: "app.mode", Default: "dev"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
	}}
	settings := []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "app.mode", Value: "prod", Set: true, Source: config.EnvironmentFile},
		{Key: "app.log", Value: "debug", Set: true, Source: config.Environment},
		{Key: "db.password", Value: "export-s3cret-value", Set: true, Source: config.Environment},
		{Key: "app.endpoint", Value: "https://override", Set: true, Source: config.Override},
	}
	snapshot, problems := config.Resolve(schema, settings, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	return schema, snapshot
}

func TestExportNamesLayerForEveryKey(t *testing.T) {
	t.Parallel()

	schema, snapshot := exportFixture(t)
	exported, err := config.Export(schema, snapshot)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if len(exported.Entries) != len(schema.Definitions) {
		t.Fatalf("exported entries = %d, want %d", len(exported.Entries), len(schema.Definitions))
	}
	if len(exported.Schema) != len(schema.Definitions) {
		t.Fatalf("exported schema definitions = %d, want %d", len(exported.Schema), len(schema.Definitions))
	}

	wantSources := map[string]string{
		"api.token":    "default",
		"app.endpoint": "override",
		"app.host":     "default",
		"app.log":      "environment",
		"app.mode":     "environment_file",
		"app.port":     "base_file",
		"db.password":  "environment",
	}
	for _, entry := range exported.Entries {
		want, ok := wantSources[entry.Key]
		if !ok {
			t.Errorf("unexpected exported key %q", entry.Key)
			continue
		}
		if entry.Source != want {
			t.Errorf("%s source = %q, want %q", entry.Key, entry.Source, want)
		}
		if _, err := config.ParseSource(entry.Source); err != nil {
			t.Errorf("%s source %q is not parseable: %v", entry.Key, entry.Source, err)
		}
	}
	for _, definition := range exported.Schema {
		if definition.Key == "api.token" && definition.Default != config.RedactedValue {
			t.Errorf("secret default = %q, want %q", definition.Default, config.RedactedValue)
		}
	}
}

func TestExportRedactsSecretsAndJSONIsStable(t *testing.T) {
	t.Parallel()

	schema, snapshot := exportFixture(t)
	exported, err := config.Export(schema, snapshot)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, entry := range exported.Entries {
		if entry.Key == "db.password" || entry.Key == "api.token" {
			if entry.Value != config.RedactedValue || !entry.Secret {
				t.Errorf("%s = %+v, want a redacted secret entry", entry.Key, entry)
			}
		}
	}

	first, err := exported.JSON()
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	second, err := exported.JSON()
	if err != nil {
		t.Fatalf("JSON again: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("export JSON is not byte-stable across two runs")
	}
	text := string(first)
	for _, forbidden := range []string{"export-s3cret-value", "default-secret-value"} {
		if strings.Contains(text, forbidden) {
			t.Fatal("export JSON leaked a secret value")
		}
	}
	if !strings.Contains(text, config.RedactedValue) {
		t.Fatal("export JSON did not carry the redaction marker")
	}
	if !bytes.HasSuffix(first, []byte("\n")) {
		t.Fatal("export JSON does not end with a newline")
	}

	again, err := config.Export(schema, snapshot)
	if err != nil {
		t.Fatalf("Export again: %v", err)
	}
	repeated, err := again.JSON()
	if err != nil {
		t.Fatalf("JSON repeated export: %v", err)
	}
	if !bytes.Equal(first, repeated) {
		t.Fatal("two exports of the same snapshot produced different JSON")
	}
}

func TestExportRejectsInvalidSchemaOrSnapshot(t *testing.T) {
	t.Parallel()

	invalidSchema := config.Schema{Definitions: []config.Definition{{Key: "Bad.Key"}}}
	exported, err := config.Export(invalidSchema, config.Snapshot{})
	if err == nil {
		t.Fatal("Export accepted an invalid schema")
	}
	if len(exported.Entries) != 0 || len(exported.Schema) != 0 {
		t.Fatalf("Export returned a non-zero config on error: %+v", exported)
	}

	schema, snapshot := exportFixture(t)
	missing := config.Snapshot{Entries: snapshot.Entries[1:]}
	if _, err := config.Export(schema, missing); !errors.Is(err, config.ErrInvalidSnapshot) {
		t.Fatalf("Export missing entry error = %v, want ErrInvalidSnapshot", err)
	}
	extra := config.Snapshot{Entries: append(append([]config.Entry{}, snapshot.Entries...), config.Entry{
		Key: "app.unknown", Source: config.BaseFile,
	})}
	if _, err := config.Export(schema, extra); !errors.Is(err, config.ErrInvalidSnapshot) {
		t.Fatalf("Export extra entry error = %v, want ErrInvalidSnapshot", err)
	}
}

func TestExportedConfigJSONRejectsUnredactedSecret(t *testing.T) {
	t.Parallel()

	schema, snapshot := exportFixture(t)
	exported, err := config.Export(schema, snapshot)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for i := range exported.Entries {
		if exported.Entries[i].Key == "db.password" {
			exported.Entries[i].Value = "unredacted"
		}
	}
	if _, err := exported.JSON(); err == nil {
		t.Fatal("JSON accepted a secret entry that was not redacted")
	}
}
