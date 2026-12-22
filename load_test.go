package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/concertalis/config"
	"github.com/concertalis/contracts"
)

func readFixture(t *testing.T, name string) []config.LocatedSetting {
	t.Helper()
	path := filepath.Join("testdata", "config", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	lines := strings.Split(string(data), "\n")
	settings := make([]config.LocatedSetting, 0, len(lines))
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("fixture %s line %d has no '='", path, i+1)
		}
		settings = append(settings, config.LocatedSetting{
			Key:      strings.TrimSpace(key),
			Value:    strings.TrimSpace(value),
			Set:      true,
			Location: contracts.Location{File: path, Line: uint32(i + 1)},
		})
	}
	return settings
}

func TestParseSourceRoundTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want config.Source
	}{
		{"default", config.Default},
		{"base_file", config.BaseFile},
		{"environment_file", config.EnvironmentFile},
		{"environment", config.Environment},
		{"override", config.Override},
	} {
		got, err := config.ParseSource(tc.name)
		if err != nil {
			t.Fatalf("ParseSource(%q): %v", tc.name, err)
		}
		if got != tc.want || got.String() != tc.name {
			t.Errorf("ParseSource(%q) = %v (%q), want %v", tc.name, got, got.String(), tc.want)
		}
	}
	if _, err := config.ParseSource("property"); err == nil {
		t.Error("ParseSource(property): got nil, want an error")
	}
	if config.Override.Rank() <= config.Environment.Rank() {
		t.Error("Override must outrank Environment")
	}
}

func TestSchemaValidateAndLookup(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.name", Default: "concertalis"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Secret: true},
	}}
	if err := schema.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	definition, ok := schema.Lookup("app.port")
	if !ok || !definition.Required {
		t.Errorf("Lookup(app.port) = %+v, %t, want required definition", definition, ok)
	}
	if _, ok := schema.Lookup("app.missing"); ok {
		t.Error("Lookup(app.missing): got true, want false")
	}

	for _, key := range []string{"", "App.Port", ".app", "app..port", "app.port-"} {
		bad := config.Schema{Definitions: []config.Definition{{Key: key}}}
		if err := bad.Validate(); err == nil {
			t.Errorf("Validate accepted malformed key %q", key)
		}
	}
	duplicate := config.Schema{Definitions: []config.Definition{{Key: "a.b"}, {Key: "a.b"}}}
	if err := duplicate.Validate(); err == nil {
		t.Error("Validate accepted a duplicate key")
	}
}

func TestSettingValidateStates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		setting config.Setting
		wantErr bool
	}{
		{"unset", config.Setting{Key: "a.b", Source: config.BaseFile}, false},
		{"zero", config.Setting{Key: "a.b", Set: true, Source: config.BaseFile}, false},
		{"null", config.Setting{Key: "a.b", Set: true, Null: true, Source: config.Environment}, false},
		{"unset with a value", config.Setting{Key: "a.b", Value: "x", Source: config.BaseFile}, true},
		{"null with a value", config.Setting{Key: "a.b", Value: "x", Set: true, Null: true, Source: config.BaseFile}, true},
		{"missing key", config.Setting{Source: config.BaseFile}, true},
		{"unknown source", config.Setting{Key: "a.b", Source: 9}, true},
	} {
		err := tc.setting.Validate()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: got %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}

func TestLoadOneCasePerLayer(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.value", Default: "from-default"},
	}}
	base := []config.LocatedSetting{{Key: "app.value", Value: "from-base", Set: true, Location: contracts.Location{File: "base.conf", Line: 2}}}
	environmentFile := []config.LocatedSetting{{Key: "app.value", Value: "from-environment-file", Set: true, Location: contracts.Location{File: "environment.conf", Line: 2}}}

	//nolint:govet // fieldalignment: the table fields read in case order
	for _, tc := range []struct {
		name  string
		input config.LoadInput
		want  string
		from  config.Source
	}{
		{"default", config.LoadInput{}, "from-default", config.Default},
		{"base file", config.LoadInput{BaseFile: base}, "from-base", config.BaseFile},
		{"environment file", config.LoadInput{BaseFile: base, EnvironmentFile: environmentFile}, "from-environment-file", config.EnvironmentFile},
		{"environment binding", config.LoadInput{
			BaseFile:        base,
			EnvironmentFile: environmentFile,
			Environment:     []config.LocatedSetting{{Key: "app.value", Value: "from-environment", Set: true}},
		}, "from-environment", config.Environment},
		{"cli override", config.LoadInput{
			BaseFile:        base,
			EnvironmentFile: environmentFile,
			Environment:     []config.LocatedSetting{{Key: "app.value", Value: "from-environment", Set: true}},
			Overrides:       []config.LocatedSetting{{Key: "app.value", Value: "from-override", Set: true}},
		}, "from-override", config.Override},
	} {
		snapshot, diagnostics := config.Load(schema, tc.input, true)
		if len(diagnostics) != 0 {
			t.Errorf("%s: unexpected diagnostics: %v", tc.name, diagnostics)
			continue
		}
		entry, ok := snapshot.Lookup("app.value")
		if !ok {
			t.Errorf("%s: app.value is missing", tc.name)
			continue
		}
		if entry.Value != tc.want || entry.Source != tc.from {
			t.Errorf("%s: got %q from %s, want %q from %s", tc.name, entry.Value, entry.Source, tc.want, tc.from)
		}
	}
}

func TestLoadOverrideBeatsEveryLayer(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{{Key: "app.endpoint", Default: "default"}}}
	snapshot, diagnostics := config.Load(schema, config.LoadInput{
		BaseFile:        []config.LocatedSetting{{Key: "app.endpoint", Value: "base", Set: true}},
		EnvironmentFile: []config.LocatedSetting{{Key: "app.endpoint", Value: "environment-file", Set: true}},
		Environment:     []config.LocatedSetting{{Key: "app.endpoint", Value: "environment", Set: true}},
		Overrides:       []config.LocatedSetting{{Key: "app.endpoint", Value: "override", Set: true}},
	}, true)
	if len(diagnostics) != 0 {
		t.Fatalf("Load: %v", diagnostics)
	}
	entry, ok := snapshot.Lookup("app.endpoint")
	if !ok {
		t.Fatal("app.endpoint is missing")
	}
	if entry.Value != "override" || entry.Source != config.Override {
		t.Errorf("got %q from %s, want override from %s", entry.Value, entry.Source, config.Override)
	}
}

func TestLoadStrictUnknownKeyNamesFileAndLine(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.host", Default: "localhost"},
		{Key: "app.port"},
	}}
	base := readFixture(t, "base.conf")

	snapshot, diagnostics := config.Load(schema, config.LoadInput{BaseFile: base}, true)
	if len(snapshot.Entries) != 0 {
		t.Errorf("snapshot entries = %d, want none on error", len(snapshot.Entries))
	}
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %v, want one unknown-key diagnostic", diagnostics)
	}
	diagnostic := diagnostics[0]
	if diagnostic.Code != config.CodeUnknownKey {
		t.Errorf("Code = %q, want %q", diagnostic.Code, config.CodeUnknownKey)
	}
	if diagnostic.Severity != contracts.SeverityError {
		t.Errorf("Severity = %s, want error", diagnostic.Severity)
	}
	if diagnostic.Symbol != "app.unknown" {
		t.Errorf("Symbol = %q, want app.unknown", diagnostic.Symbol)
	}
	if diagnostic.Location.File != filepath.Join("testdata", "config", "base.conf") || diagnostic.Location.Line != 4 {
		t.Errorf("Location = %+v, want base.conf line 4", diagnostic.Location)
	}
	if err := diagnostic.Validate(); err != nil {
		t.Errorf("diagnostic.Validate: %v", err)
	}

	nonStrict, nonStrictDiagnostics := config.Load(schema, config.LoadInput{BaseFile: base}, false)
	if len(nonStrictDiagnostics) != 0 {
		t.Fatalf("non-strict Load: %v", nonStrictDiagnostics)
	}
	if _, ok := nonStrict.Lookup("app.unknown"); ok {
		t.Error("non-strict Load included the undeclared key")
	}
}

func TestLoadUnsetNullAndZeroDiffer(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.zero"},
		{Key: "app.null"},
		{Key: "app.unset"},
	}}
	snapshot, diagnostics := config.Load(schema, config.LoadInput{
		BaseFile:  []config.LocatedSetting{{Key: "app.zero", Set: true}},
		Overrides: []config.LocatedSetting{{Key: "app.null", Set: true, Null: true}},
	}, true)
	if len(diagnostics) != 0 {
		t.Fatalf("Load: %v", diagnostics)
	}

	zero, _ := snapshot.Lookup("app.zero")
	if !zero.Set || zero.Null || zero.Value != "" || zero.Source != config.BaseFile {
		t.Errorf("zero = %+v, want set, not null, empty value, from base file", zero)
	}
	null, _ := snapshot.Lookup("app.null")
	if !null.Set || !null.Null || null.Value != "" || null.Source != config.Override {
		t.Errorf("null = %+v, want set, null, empty value, from override", null)
	}
	unset, _ := snapshot.Lookup("app.unset")
	if unset.Set || unset.Null || unset.Value != "" || unset.Source != config.Default {
		t.Errorf("unset = %+v, want unset, not null, empty value, from default", unset)
	}
}

func TestResolvePreservesADRContract(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.name", Default: "concertalis"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
		{Key: "app.debug"},
	}}
	settings := []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: config.Environment},
		{Key: "db.password", Value: "s3cret", Set: true, Source: config.Environment},
	}
	snapshot, problems := config.Resolve(schema, settings, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	port, _ := snapshot.Lookup("app.port")
	if port.Value != "9090" || port.Source != config.Environment {
		t.Errorf("app.port = %+v, want 9090 from environment", port)
	}
	debug, _ := snapshot.Lookup("app.debug")
	if debug.Set || debug.Null {
		t.Errorf("app.debug = %+v, want unset", debug)
	}
	password, _ := snapshot.Lookup("db.password")
	if password.Value != "s3cret" {
		t.Error("db.password did not keep the real value in the snapshot")
	}
	for _, entry := range snapshot.Redacted() {
		if entry.Key == "db.password" && entry.Value != config.RedactedValue {
			t.Errorf("Redacted left %q in db.password", entry.Value)
		}
	}

	badSettings := []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: config.BaseFile},
		{Key: "app.unknown", Value: "x", Set: true, Source: config.Override},
		{Key: "db.password", Value: "x", Set: true, Null: true, Source: config.Environment},
	}
	_, badProblems := config.Resolve(schema, badSettings, true)
	if badProblems == nil {
		t.Fatal("Resolve accepted invalid settings")
	}
	kinds := make(map[config.ProblemKind]int, 4)
	for _, problem := range badProblems {
		kinds[problem.Kind]++
	}
	for _, kind := range []config.ProblemKind{config.DuplicateSetting, config.UnknownKey, config.InvalidSetting, config.MissingRequired} {
		if kinds[kind] == 0 {
			t.Errorf("missing problem kind %s in %v", kind, badProblems)
		}
	}
}

func TestLoadDuplicateAndMissingRequiredDiagnostics(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.port"},
		{Key: "app.token", Required: true},
	}}
	_, diagnostics := config.Load(schema, config.LoadInput{
		BaseFile: []config.LocatedSetting{
			{Key: "app.port", Value: "1", Set: true, Location: contracts.Location{File: "base.conf", Line: 1}},
			{Key: "app.port", Value: "2", Set: true, Location: contracts.Location{File: "base.conf", Line: 2}},
		},
	}, true)
	if len(diagnostics) != 2 {
		t.Fatalf("diagnostics = %v, want duplicate and missing-required", diagnostics)
	}
	codes := make(map[string]int, 2)
	for _, diagnostic := range diagnostics {
		if err := diagnostic.Validate(); err != nil {
			t.Errorf("diagnostic.Validate: %v", err)
		}
		codes[diagnostic.Code]++
	}
	if codes[config.CodeDuplicateSetting] != 1 || codes[config.CodeMissingRequired] != 1 {
		t.Errorf("codes = %v, want one duplicate and one missing required", codes)
	}
}

func TestLoadUnsetOverrideDoesNotHideLowerValue(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.port", Required: true},
		{Key: "app.unset", Default: "from-default"},
	}}
	input := config.LoadInput{
		BaseFile: []config.LocatedSetting{
			{Key: "app.port", Value: "8080", Set: true},
			{Key: "app.unset", Value: "from-base", Set: true},
		},
		Overrides: []config.LocatedSetting{
			{Key: "app.port"},
			{Key: "app.unset"},
		},
	}
	snapshot, diagnostics := config.Load(schema, input, true)
	if len(diagnostics) != 0 {
		t.Fatalf("Load: %v", diagnostics)
	}
	port, _ := snapshot.Lookup("app.port")
	if port.Value != "8080" || port.Source != config.BaseFile || !port.Set || port.Null {
		t.Errorf("app.port = %+v, want 8080 from base file", port)
	}
	unset, _ := snapshot.Lookup("app.unset")
	if unset.Value != "from-base" || unset.Source != config.BaseFile {
		t.Errorf("app.unset = %+v, want from-base from base file", unset)
	}

	resolved, problems := config.Resolve(schema, []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "app.port", Source: config.Override},
		{Key: "app.unset", Value: "from-base", Set: true, Source: config.BaseFile},
		{Key: "app.unset", Source: config.Override},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	if !entriesEqualSnapshot(snapshot, resolved) {
		t.Fatal("Load and Resolve disagreed about unset settings")
	}
}

func entriesEqualSnapshot(a, b config.Snapshot) bool {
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

func TestLoadRequiredUnsetOrNullIsMissing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		key   string
		input config.LoadInput
	}{
		{"unset override", "app.unset", config.LoadInput{
			Overrides: []config.LocatedSetting{{Key: "app.unset"}},
		}},
		{"unset base", "app.base", config.LoadInput{
			BaseFile: []config.LocatedSetting{{Key: "app.base"}},
		}},
		{"null override", "app.null", config.LoadInput{
			Overrides: []config.LocatedSetting{{Key: "app.null", Set: true, Null: true}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			schema := config.Schema{Definitions: []config.Definition{{Key: tc.key, Required: true}}}
			snapshot, diagnostics := config.Load(schema, tc.input, true)
			if len(snapshot.Entries) != 0 {
				t.Errorf("snapshot entries = %d, want none on error", len(snapshot.Entries))
			}
			if len(diagnostics) != 1 {
				t.Fatalf("diagnostics = %v, want one missing-required diagnostic", diagnostics)
			}
			if diagnostics[0].Code != config.CodeMissingRequired {
				t.Errorf("Code = %q, want %q", diagnostics[0].Code, config.CodeMissingRequired)
			}
			if diagnostics[0].Symbol != tc.key {
				t.Errorf("Symbol = %q, want %q", diagnostics[0].Symbol, tc.key)
			}
		})
	}
}

func TestResolveRequiredUnsetOrNullIsMissing(t *testing.T) {
	t.Parallel()

	schema := config.Schema{Definitions: []config.Definition{{Key: "app.port", Required: true}}}
	for _, tc := range []struct {
		name   string
		value  string
		set    bool
		isNull bool
	}{
		{"unset", "", false, false},
		{"null", "", true, true},
	} {
		snapshot, problems := config.Resolve(schema, []config.Setting{
			{Key: "app.port", Value: tc.value, Set: tc.set, Null: tc.isNull, Source: config.Override},
		}, true)
		if len(snapshot.Entries) != 0 {
			t.Errorf("%s: snapshot entries = %d, want none on error", tc.name, len(snapshot.Entries))
		}
		if len(problems) != 1 || problems[0].Kind != config.MissingRequired {
			t.Errorf("%s: problems = %v, want one MissingRequired", tc.name, problems)
		}
	}
}
