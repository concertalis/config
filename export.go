package config

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/concertalis/contracts"
)

// ErrInvalidSnapshot reports a snapshot that does not match the schema it is
// exported or reloaded against.
var ErrInvalidSnapshot = errors.New("config: invalid snapshot")

// ExportedDefinition is one schema definition in the redacted effective
// configuration export. A secret default is redacted, never shown.
type ExportedDefinition struct {
	Key        string `json:"key"`
	Default    string `json:"default"`
	Required   bool   `json:"required"`
	Secret     bool   `json:"secret"`
	Reloadable bool   `json:"reloadable"`
}

// ExportedEntry is one resolved entry in the redacted effective configuration.
// Every entry names the layer it came from and a secret value is always
// replaced by RedactedValue.
//
//nolint:govet // fieldalignment: the wire order is the contract
type ExportedEntry struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Set    bool   `json:"set"`
	Null   bool   `json:"null"`
	Source string `json:"source"`
	Secret bool   `json:"secret"`
}

// ExportedConfig is the schema and redacted effective configuration with
// provenance for every key.
//
//nolint:govet // fieldalignment: the wire order is the contract
type ExportedConfig struct {
	SchemaVersion contracts.SchemaVersion `json:"schema_version"`
	Schema        []ExportedDefinition    `json:"schema"`
	Entries       []ExportedEntry         `json:"entries"`
}

// Export produces a redacted effective configuration with provenance. Every
// schema key appears in both the schema list and the entry list in sorted key
// order, and every entry names its source layer. A secret definition's default
// and value are replaced by RedactedValue, so no secret value can leave through
// the export.
func Export(schema Schema, snapshot Snapshot) (ExportedConfig, error) {
	if err := validateSnapshot(schema, snapshot); err != nil {
		return ExportedConfig{}, err
	}

	definitions := slices.Clone(schema.Definitions)
	slices.SortFunc(definitions, func(a, b Definition) int {
		return strings.Compare(a.Key, b.Key)
	})
	entries := slices.Clone(snapshot.Entries)
	slices.SortFunc(entries, func(a, b Entry) int {
		return strings.Compare(a.Key, b.Key)
	})

	exported := ExportedConfig{
		SchemaVersion: currentSchemaVersion,
		Schema:        make([]ExportedDefinition, 0, len(definitions)),
		Entries:       make([]ExportedEntry, 0, len(entries)),
	}
	for _, definition := range definitions {
		defaultValue := definition.Default
		if definition.Secret && defaultValue != "" {
			defaultValue = RedactedValue
		}
		exported.Schema = append(exported.Schema, ExportedDefinition{
			Key:        definition.Key,
			Default:    defaultValue,
			Required:   definition.Required,
			Secret:     definition.Secret,
			Reloadable: definition.Reloadable,
		})
	}
	for _, entry := range entries {
		definition, _ := schema.Lookup(entry.Key)
		secret := definition.Secret || entry.Secret
		value := entry.Value
		if secret {
			value = RedactedValue
		}
		exported.Entries = append(exported.Entries, ExportedEntry{
			Key:    entry.Key,
			Value:  value,
			Set:    entry.Set,
			Null:   entry.Null,
			Source: entry.Source.String(),
			Secret: secret,
		})
	}
	return exported, nil
}

// JSON renders the export as indented JSON with a trailing newline. The output
// is byte-stable: every list is in sorted key order and no map is encoded.
func (e ExportedConfig) JSON() ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	if err := json.MarshalWrite(&buffer, e, jsontext.WithIndent("  ")); err != nil {
		return nil, fmt.Errorf("config: marshal export: %w", err)
	}
	buffer.WriteByte('\n')
	return buffer.Bytes(), nil
}

func (e ExportedConfig) validate() error {
	if err := e.SchemaVersion.Validate(); err != nil {
		return fmt.Errorf("config: export schema_version: %w", err)
	}
	definitions := make([]Definition, len(e.Schema))
	definitionByKey := make(map[string]ExportedDefinition, len(e.Schema))
	for i, definition := range e.Schema {
		definitions[i] = Definition(definition)
		definitionByKey[definition.Key] = definition
	}
	if err := (Schema{Definitions: definitions}).Validate(); err != nil {
		return fmt.Errorf("config: export schema: %w", err)
	}
	seen := make(map[string]struct{}, len(e.Entries))
	for _, entry := range e.Entries {
		definition, ok := definitionByKey[entry.Key]
		if !ok {
			return fmt.Errorf("config: export entry %s is not declared by the export schema", entry.Key)
		}
		if _, duplicate := seen[entry.Key]; duplicate {
			return fmt.Errorf("config: export has duplicate entry %s", entry.Key)
		}
		seen[entry.Key] = struct{}{}
		if _, err := ParseSource(entry.Source); err != nil {
			return fmt.Errorf("config: export entry %s source: %w", entry.Key, err)
		}
		if (definition.Secret || entry.Secret) && entry.Value != RedactedValue {
			return fmt.Errorf("config: export entry %s is secret but not redacted", entry.Key)
		}
	}
	for _, definition := range e.Schema {
		if _, ok := seen[definition.Key]; !ok {
			return fmt.Errorf("config: export is missing entry %s", definition.Key)
		}
	}
	return nil
}

// validateSnapshot checks that snapshot carries exactly one entry for every key
// the schema declares, with no undeclared or duplicate entries and a valid
// source on every entry.
func validateSnapshot(schema Schema, snapshot Snapshot) error {
	if err := schema.Validate(); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if _, ok := schema.Lookup(entry.Key); !ok {
			return fmt.Errorf("%w: entry %s is not declared by the schema", ErrInvalidSnapshot, entry.Key)
		}
		if _, duplicate := seen[entry.Key]; duplicate {
			return fmt.Errorf("%w: duplicate entry %s", ErrInvalidSnapshot, entry.Key)
		}
		seen[entry.Key] = struct{}{}
		if entry.Source < Default || entry.Source > Override {
			return fmt.Errorf("%w: entry %s has unknown source %d", ErrInvalidSnapshot, entry.Key, entry.Source)
		}
	}
	for _, definition := range schema.Definitions {
		if _, ok := seen[definition.Key]; !ok {
			return fmt.Errorf("%w: missing entry %s", ErrInvalidSnapshot, definition.Key)
		}
	}
	return nil
}
