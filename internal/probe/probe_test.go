package probe

import (
	"strings"
	"testing"
)

func testSchema() Schema {
	return Schema{Definitions: []Definition{
		{Key: "app.name", Default: "concertalis"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
		{Key: "app.debug"},
	}}
}

func TestSource(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		want Source
	}{
		{"default", Default},
		{"base_file", BaseFile},
		{"environment_file", EnvironmentFile},
		{"environment", Environment},
		{"override", Override},
	} {
		got, err := ParseSource(tc.name)
		if err != nil {
			t.Fatalf("ParseSource(%q): %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("ParseSource(%q): got %v, want %v", tc.name, got, tc.want)
		}
		if got.String() != tc.name {
			t.Errorf("String: got %q, want %q", got.String(), tc.name)
		}
	}
	if _, err := ParseSource("cli"); err == nil {
		t.Error("ParseSource(cli): got nil, want an error")
	}
	if Override.Rank() <= BaseFile.Rank() {
		t.Error("Rank: override must outrank the base file")
	}
}

func TestSchema(t *testing.T) {
	t.Parallel()

	schema := testSchema()
	if err := schema.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if definition, ok := schema.Lookup("app.port"); !ok || !definition.Required {
		t.Errorf("Lookup(app.port): got %v, %t", definition, ok)
	}
	if _, ok := schema.Lookup("app.missing"); ok {
		t.Error("Lookup on an undeclared key: got true, want false")
	}

	for _, tc := range []struct {
		name string
		key  string
	}{
		{"empty", ""},
		{"uppercase", "App.Port"},
		{"leading dot", ".app"},
		{"double dot", "app..port"},
	} {
		bad := Schema{Definitions: []Definition{{Key: tc.key}}}
		if err := bad.Validate(); err == nil {
			t.Errorf("%s: got nil, want an error", tc.name)
		}
	}
	if err := (Schema{Definitions: []Definition{{Key: "a.b"}, {Key: "a.b"}}}).Validate(); err == nil {
		t.Error("duplicate key: got nil, want an error")
	}
}

func TestSettingValidate(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		setting Setting
		wantErr bool
	}{
		{"unset", Setting{Key: "a.b", Source: BaseFile}, false},
		{"zero value", Setting{Key: "a.b", Set: true, Source: BaseFile}, false},
		{"null", Setting{Key: "a.b", Set: true, Null: true, Source: Environment}, false},
		{"unset with a value", Setting{Key: "a.b", Value: "x", Source: BaseFile}, true},
		{"null with a value", Setting{Key: "a.b", Value: "x", Set: true, Null: true, Source: BaseFile}, true},
		{"missing key", Setting{Source: BaseFile}, true},
		{"unknown source", Setting{Key: "a.b", Source: 9}, true},
	} {
		err := tc.setting.Validate()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: got %v, wantErr %t", tc.name, err, tc.wantErr)
		}
	}
}

func TestResolvePrecedence(t *testing.T) {
	t.Parallel()

	settings := []Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: Environment},
		{Key: "db.password", Value: "s3cret", Set: true, Source: Environment},
	}
	snapshot, problems := Resolve(testSchema(), settings, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}

	port, ok := snapshot.Lookup("app.port")
	if !ok {
		t.Fatal("Lookup(app.port): not found")
	}
	if port.Value != "9090" || port.Source != Environment {
		t.Errorf("app.port: got %q from %v, want 9090 from environment", port.Value, port.Source)
	}

	name, _ := snapshot.Lookup("app.name")
	if name.Value != "concertalis" || name.Source != Default {
		t.Errorf("app.name: got %q from %v, want the default", name.Value, name.Source)
	}

	debug, _ := snapshot.Lookup("app.debug")
	if debug.Set || debug.Null {
		t.Errorf("app.debug: got set=%t null=%t, want an unset entry", debug.Set, debug.Null)
	}

	password, _ := snapshot.Lookup("db.password")
	if password.Value != "s3cret" {
		t.Errorf("db.password: got %q, want the real value in the snapshot", password.Value)
	}
	for _, entry := range snapshot.Redacted() {
		if entry.Key == "db.password" && entry.Value != RedactedValue {
			t.Errorf("Redacted: got %q, want %q", entry.Value, RedactedValue)
		}
	}
}

func TestResolveProblems(t *testing.T) {
	t.Parallel()

	schema := testSchema()
	settings := []Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: BaseFile},
		{Key: "app.unknown", Value: "x", Set: true, Source: Override},
		{Key: "db.password", Value: "x", Set: true, Null: true, Source: Environment},
	}
	_, problems := Resolve(schema, settings, true)
	if problems == nil {
		t.Fatal("Resolve: got nil problems, want several")
	}

	kinds := make(map[ProblemKind]int, 3)
	for _, problem := range problems {
		kinds[problem.Kind]++
	}
	for _, kind := range []ProblemKind{DuplicateSetting, UnknownKey, InvalidSetting, MissingRequired} {
		if kinds[kind] == 0 {
			t.Errorf("missing %s in %v", kind, problems)
		}
	}
	if !strings.Contains(problems.Error(), "configuration problems:") {
		t.Errorf("Error: got %q", problems.Error())
	}
}

func TestResolveNonStrictIgnoresUnknown(t *testing.T) {
	t.Parallel()

	schema := Schema{Definitions: []Definition{{Key: "app.name"}}}
	settings := []Setting{
		{Key: "app.name", Value: "x", Set: true, Source: BaseFile},
		{Key: "app.unknown", Value: "y", Set: true, Source: BaseFile},
	}
	snapshot, problems := Resolve(schema, settings, false)
	if problems != nil {
		t.Fatalf("Resolve in non-strict mode: %v", problems)
	}
	if _, ok := snapshot.Lookup("app.unknown"); ok {
		t.Error("Lookup(app.unknown): undeclared keys must not appear in the snapshot")
	}
}

func TestResolveMissingRequired(t *testing.T) {
	t.Parallel()

	_, problems := Resolve(testSchema(), nil, true)
	if problems == nil {
		t.Fatal("Resolve with no settings: got nil, want missing required problems")
	}
	if !strings.Contains(problems.Error(), "missing required: app.port") {
		t.Errorf("Error: got %q", problems.Error())
	}
}

func TestResolveDeterministic(t *testing.T) {
	t.Parallel()

	settings := []Setting{
		{Key: "app.port", Value: "1", Set: true, Source: BaseFile},
		{Key: "db.password", Value: "p", Set: true, Source: Environment},
	}
	first, firstProblems := Resolve(testSchema(), settings, true)
	second, secondProblems := Resolve(testSchema(), settings, true)
	if firstProblems != nil || secondProblems != nil {
		t.Fatalf("Resolve: %v / %v", firstProblems, secondProblems)
	}
	for i := range first.Entries {
		if first.Entries[i] != second.Entries[i] {
			t.Errorf("entry %d differs between runs", i)
		}
	}
}

func TestResolveUnsetOverrideKeepsLowerValue(t *testing.T) {
	t.Parallel()

	schema := Schema{Definitions: []Definition{{Key: "app.port", Required: true}}}
	snapshot, problems := Resolve(schema, []Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: BaseFile},
		{Key: "app.port", Source: Override},
	}, true)
	if problems != nil {
		t.Fatalf("Resolve: %v", problems)
	}
	port, ok := snapshot.Lookup("app.port")
	if !ok {
		t.Fatal("Lookup(app.port): not found")
	}
	if port.Value != "8080" || port.Source != BaseFile {
		t.Errorf("app.port = %+v, want 8080 from base file", port)
	}
}

func TestResolveRequiredUnsetOrNullIsMissing(t *testing.T) {
	t.Parallel()

	schema := Schema{Definitions: []Definition{{Key: "app.port", Required: true}}}
	for _, tc := range []struct {
		name    string
		setting Setting
	}{
		{"unset", Setting{Key: "app.port", Source: Override}},
		{"null", Setting{Key: "app.port", Set: true, Null: true, Source: Override}},
	} {
		snapshot, problems := Resolve(schema, []Setting{tc.setting}, true)
		if len(snapshot.Entries) != 0 {
			t.Errorf("%s: snapshot entries = %d, want none on error", tc.name, len(snapshot.Entries))
		}
		if len(problems) != 1 || problems[0].Kind != MissingRequired {
			t.Errorf("%s: problems = %v, want one MissingRequired", tc.name, problems)
		}
	}
}
