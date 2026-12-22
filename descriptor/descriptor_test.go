package descriptor_test

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/concertalis/config"
	"github.com/concertalis/config/descriptor"
	"github.com/concertalis/contracts"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func sampleRequest() descriptor.Request {
	return descriptor.Request{
		Revision: "9f2c1a",
		Declarations: []descriptor.Declaration{
			{
				Definition: config.Definition{
					Key:        "app.port",
					Default:    "8080",
					Required:   true,
					Reloadable: true,
				},
				Span: contracts.SourceSpan{
					File:        "internal/app/config.go",
					StartLine:   12,
					StartColumn: 2,
					EndLine:     12,
					EndColumn:   58,
				},
				Evidence:      descriptor.EvidenceDeclared,
				ModuleVersion: "v0.2.0",
			},
			{
				Definition: config.Definition{
					Key:      "db.password",
					Default:  "secret-default-value",
					Required: true,
					Secret:   true,
				},
				Span: contracts.SourceSpan{
					File:        "internal/app/config.go",
					StartLine:   13,
					StartColumn: 2,
					EndLine:     13,
					EndColumn:   60,
				},
				Evidence:      descriptor.EvidenceVerifiedStatic,
				ModuleVersion: "v0.2.0",
			},
		},
	}
}

func goldenBytes(t *testing.T, descriptors []descriptor.Descriptor) []byte {
	t.Helper()
	data, err := descriptor.JSON(descriptors)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	return append(data, '\n')
}

func TestSchemaVersion(t *testing.T) {
	t.Parallel()

	got := descriptor.SchemaVersion()
	want := contracts.SchemaVersion{Major: 1}
	if got != want {
		t.Fatalf("SchemaVersion() = %s, want %s", got, want)
	}
	if got.String() != "1.0.0" {
		t.Fatalf("SchemaVersion().String() = %q, want 1.0.0", got.String())
	}
}

func TestExportMatchesGolden(t *testing.T) {
	t.Parallel()

	descriptors, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	got := goldenBytes(t, descriptors)
	path := filepath.Join("testdata", "config-keys.golden.json")
	if *update {
		if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o755); mkdirErr != nil {
			t.Fatalf("create testdata: %v", mkdirErr)
		}
		if writeErr := os.WriteFile(path, got, 0o644); writeErr != nil {
			t.Fatalf("write golden: %v", writeErr)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("descriptors do not match %s\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestJSONIsByteStable(t *testing.T) {
	t.Parallel()

	first, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	second, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export again: %v", err)
	}
	firstBytes, err := descriptor.JSON(first)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	firstAgain, err := descriptor.JSON(first)
	if err != nil {
		t.Fatalf("JSON again: %v", err)
	}
	if !bytes.Equal(firstBytes, firstAgain) {
		t.Fatal("descriptor JSON is not byte-stable across two runs")
	}
	secondBytes, err := descriptor.JSON(second)
	if err != nil {
		t.Fatalf("JSON second export: %v", err)
	}
	if !bytes.Equal(firstBytes, secondBytes) {
		t.Fatal("two exports of the same request produced different JSON")
	}

	reversed := sampleRequest()
	reversed.Declarations[0], reversed.Declarations[1] = reversed.Declarations[1], reversed.Declarations[0]
	reversedDescriptors, err := descriptor.Export(reversed)
	if err != nil {
		t.Fatalf("Export reversed: %v", err)
	}
	reversedBytes, err := descriptor.JSON(reversedDescriptors)
	if err != nil {
		t.Fatalf("JSON reversed: %v", err)
	}
	if !bytes.Equal(firstBytes, reversedBytes) {
		t.Fatal("declaration order changed the exported JSON")
	}
}

func TestExportErrorsReturnNoDescriptors(t *testing.T) {
	t.Parallel()

	base := sampleRequest().Declarations[0]
	withoutSpan := base
	withoutSpan.Span = contracts.SourceSpan{}
	badKey := base
	badKey.Definition.Key = "Bad.Key"
	badSpan := base
	badSpan.Span = contracts.SourceSpan{File: "internal/app/config.go"}
	badEvidence := base
	badEvidence.Evidence = descriptor.Evidence("guessed")
	duplicateRequest := descriptor.Request{Declarations: []descriptor.Declaration{base, base}}

	//nolint:govet // fieldalignment: the table fields read in case order
	tests := []struct {
		name    string
		request descriptor.Request
		want    error
	}{
		{"empty input", descriptor.Request{}, descriptor.ErrNoDeclarations},
		{"missing span", descriptor.Request{Declarations: []descriptor.Declaration{withoutSpan}}, descriptor.ErrMissingSpan},
		{"invalid key", descriptor.Request{Declarations: []descriptor.Declaration{badKey}}, descriptor.ErrInvalid},
		{"invalid span", descriptor.Request{Declarations: []descriptor.Declaration{badSpan}}, descriptor.ErrInvalid},
		{"invalid evidence", descriptor.Request{Declarations: []descriptor.Declaration{badEvidence}}, descriptor.ErrInvalid},
		{"duplicate key", duplicateRequest, descriptor.ErrInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			descriptors, err := descriptor.Export(tc.request)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Export error = %v, want %v", err, tc.want)
			}
			if len(descriptors) != 0 {
				t.Fatalf("Export returned %d descriptors on error, want none", len(descriptors))
			}
		})
	}
}

func TestValidateRejectsMalformedDescriptors(t *testing.T) {
	t.Parallel()

	exported, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	valid := exported[0]

	//nolint:govet // fieldalignment: the table fields read in case order
	cases := []struct {
		name   string
		mutate func(*descriptor.Descriptor)
	}{
		{"zero schema version", func(d *descriptor.Descriptor) {
			d.SchemaVersion = contracts.SchemaVersion{}
		}},
		{"zero id", func(d *descriptor.Descriptor) { d.ID = "" }},
		{"wrong kind", func(d *descriptor.Descriptor) { d.Kind = descriptor.NodeKind("service") }},
		{"wrong id prefix", func(d *descriptor.Descriptor) { d.ID = "config:" + d.Name }},
		{"id subject mismatch", func(d *descriptor.Descriptor) { d.ID = "config-key:other" }},
		{"zero source span", func(d *descriptor.Descriptor) { d.SourceSpan = contracts.SourceSpan{} }},
		{"invalid source span", func(d *descriptor.Descriptor) {
			d.SourceSpan = contracts.SourceSpan{File: "internal/app/config.go"}
		}},
		{"unknown evidence", func(d *descriptor.Descriptor) { d.Evidence = descriptor.Evidence("guessed") }},
		{"unredacted secret default", func(d *descriptor.Descriptor) {
			d.Secret = true
			d.Default = "plaintext"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			record := valid
			tc.mutate(&record)
			err := record.Validate()
			if err == nil {
				t.Fatal("Validate accepted a malformed descriptor")
			}
			if !errors.Is(err, descriptor.ErrInvalid) {
				t.Fatalf("Validate error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestExportIDsAndSecretRedaction(t *testing.T) {
	t.Parallel()

	descriptors, err := descriptor.Export(sampleRequest())
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	wantIDs := []string{"config-key:app.port", "config-key:db.password"}
	if len(descriptors) != len(wantIDs) {
		t.Fatalf("descriptors = %d, want %d", len(descriptors), len(wantIDs))
	}
	for i, record := range descriptors {
		if record.ID != wantIDs[i] {
			t.Errorf("descriptors[%d].ID = %q, want %q", i, record.ID, wantIDs[i])
		}
		prefix, subject, ok := strings.Cut(record.ID, ":")
		if !ok || prefix != "config-key" {
			t.Errorf("descriptor %q does not use the config-key prefix", record.ID)
		}
		if subject != record.Name {
			t.Errorf("descriptor %q subject = %q, name = %q", record.ID, subject, record.Name)
		}
		if record.Kind != descriptor.NodeConfigKey {
			t.Errorf("descriptor %q kind = %q, want %q", record.ID, record.Kind, descriptor.NodeConfigKey)
		}
		if record.SchemaVersion != descriptor.SchemaVersion() {
			t.Errorf("descriptor %q schema_version = %s, want %s", record.ID, record.SchemaVersion, descriptor.SchemaVersion())
		}
		if record.SourceSpan.IsZero() {
			t.Errorf("descriptor %q has no source span", record.ID)
		}
		if record.Revision != "9f2c1a" {
			t.Errorf("descriptor %q revision = %q, want 9f2c1a", record.ID, record.Revision)
		}
		if record.ModuleVersion != "v0.2.0" {
			t.Errorf("descriptor %q module_version = %q, want v0.2.0", record.ID, record.ModuleVersion)
		}
	}
	secret := descriptors[1]
	if secret.Default != config.RedactedValue {
		t.Errorf("secret default = %q, want %q", secret.Default, config.RedactedValue)
	}
	encoded := goldenBytes(t, descriptors)
	if strings.Contains(string(encoded), "secret-default-value") {
		t.Fatal("descriptor JSON leaked the secret default")
	}
}

func TestNodeKindMatchesIntelligenceADR(t *testing.T) {
	t.Parallel()

	if descriptor.NodeConfigKey != "config key" {
		t.Fatalf("NodeConfigKey = %q, want config key", descriptor.NodeConfigKey)
	}
	if got := strings.ReplaceAll(strings.ToLower(string(descriptor.NodeConfigKey)), " ", "-"); got != "config-key" {
		t.Fatalf("kind prefix = %q, want config-key", got)
	}

	path := filepath.Join("..", "..", "intelligence", "docs", "adr", "0001-public-contract.md")
	adr, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("%s is not checked out; the cross-repo kind check needs the sibling", path)
	}
	if err != nil {
		t.Fatalf("read intelligence ADR: %v", err)
	}
	for _, want := range []string{
		"NodeConfigKey",
		"`NodeConfigKey` is `config-key:`",
		"`NodeConfigKey` is `\"config key\"`",
		"twenty-six node kinds",
	} {
		if !bytes.Contains(adr, []byte(want)) {
			t.Errorf("intelligence ADR does not state %q", want)
		}
	}
}

func TestExportAllowsEmptyModuleVersion(t *testing.T) {
	t.Parallel()

	request := sampleRequest()
	for i := range request.Declarations {
		request.Declarations[i].ModuleVersion = ""
	}
	descriptors, err := descriptor.Export(request)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, record := range descriptors {
		if record.ModuleVersion != "" {
			t.Errorf("descriptor %q module_version = %q, want empty", record.ID, record.ModuleVersion)
		}
		if err := record.Validate(); err != nil {
			t.Errorf("Validate rejected an empty module_version: %v", err)
		}
	}
}
