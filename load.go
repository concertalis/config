package config

import (
	"sort"

	"github.com/concertalis/contracts"
)

// currentSchemaVersion is the schema version the config diagnostics and exports
// write. It is major-only, so it marshals as the number 1.
var currentSchemaVersion = contracts.SchemaVersion{Major: 1}

// Diagnostic codes Load emits when a strict or layered load fails. They are
// stable uppercase identifiers from the contracts diagnostic vocabulary.
const (
	CodeInvalidSetting   = "CONFIG_INVALID_SETTING"
	CodeUnknownKey       = "CONFIG_UNKNOWN_KEY"
	CodeMissingRequired  = "CONFIG_MISSING_REQUIRED"
	CodeDuplicateSetting = "CONFIG_DUPLICATE_SETTING"
)

// LocatedSetting is one supplied setting with the source position it was read
// from. A zero Location means the position is unknown, which is allowed for
// values that did not come from a file.
//
//nolint:govet // fieldalignment: the value fields stay together for readability
type LocatedSetting struct {
	Key      string
	Value    string
	Set      bool
	Null     bool
	Location contracts.Location
}

// LoadInput holds the parsed settings of the four non-default layers. Defaults
// come from the schema itself. Settings inside each layer are in input order;
// the loader ranks the layers and never deep-merges or overlays maps.
//
// A file format is deliberately not fixed here: the caller parses a document
// and supplies each value with its Location, so the core stays free of a codec
// and a strict-mode error can still name the file and line that offended.
type LoadInput struct {
	BaseFile        []LocatedSetting
	EnvironmentFile []LocatedSetting
	Environment     []LocatedSetting
	Overrides       []LocatedSetting
}

type locatedSetting struct {
	Setting
	Location contracts.Location
}

type locatedProblem struct {
	problem  Problem
	location contracts.Location
}

// Resolve layers the settings over the schema. Strict mode rejects a setting
// whose key the schema does not declare. It returns the snapshot and every
// problem it found; a non-nil problem list means the snapshot is not usable.
func Resolve(schema Schema, settings []Setting, strict bool) (Snapshot, Problems) {
	located := make([]locatedSetting, len(settings))
	for i, setting := range settings {
		located[i] = locatedSetting{setting, contracts.Location{}}
	}
	snapshot, problems := resolveCore(schema, located, strict)
	if len(problems) == 0 {
		return snapshot, nil
	}
	out := make(Problems, len(problems))
	for i, problem := range problems {
		out[i] = problem.problem
	}
	return Snapshot{}, out
}

// Load applies the five precedence layers in documented order: schema defaults,
// then the base file, then the environment-specific file, then explicit
// environment bindings, then CLI overrides. Each setting is ranked by its layer
// and the highest wins; two settings for one key in the same layer are a
// duplicate rather than a coin toss.
//
// On success Load returns the snapshot and nil diagnostics. On failure it
// returns an empty snapshot and every contracts diagnostic it found, ordered by
// kind and then key. An unknown key in strict mode carries the file and line of
// the offending setting when the caller supplied one.
func Load(schema Schema, input LoadInput, strict bool) (Snapshot, contracts.Diagnostics) {
	located := make([]locatedSetting, 0,
		len(input.BaseFile)+len(input.EnvironmentFile)+len(input.Environment)+len(input.Overrides))
	located = appendLayer(located, input.BaseFile, BaseFile)
	located = appendLayer(located, input.EnvironmentFile, EnvironmentFile)
	located = appendLayer(located, input.Environment, Environment)
	located = appendLayer(located, input.Overrides, Override)

	snapshot, problems := resolveCore(schema, located, strict)
	if len(problems) == 0 {
		return snapshot, nil
	}
	diagnostics := make(contracts.Diagnostics, len(problems))
	for i, problem := range problems {
		diagnostics[i] = diagnosticFromProblem(problem)
	}
	return Snapshot{}, diagnostics
}

func appendLayer(dst []locatedSetting, settings []LocatedSetting, source Source) []locatedSetting {
	for _, setting := range settings {
		dst = append(dst, locatedSetting{
			Setting{
				Key:    setting.Key,
				Value:  setting.Value,
				Set:    setting.Set,
				Null:   setting.Null,
				Source: source,
			},
			setting.Location,
		})
	}
	return dst
}

// resolveCore is the single resolution implementation shared by Resolve and
// Load. It keeps each problem's source location so Load can turn it into a
// contracts diagnostic without losing where the offending setting came from.
func resolveCore(schema Schema, settings []locatedSetting, strict bool) (Snapshot, []locatedProblem) {
	var problems []locatedProblem
	if err := schema.Validate(); err != nil {
		problems = append(problems, locatedProblem{problem: Problem{
			Kind:   InvalidSetting,
			Key:    "-",
			Detail: err.Error(),
		}})
	}

	seen := make(map[string]map[Source]struct{}, len(settings))
	best := make(map[string]locatedSetting, len(settings))
	for _, setting := range settings {
		if err := setting.Validate(); err != nil {
			problems = append(problems, locatedProblem{
				problem: Problem{
					Kind:   InvalidSetting,
					Key:    setting.Key,
					Detail: err.Error(),
				},
				location: setting.Location,
			})
			continue
		}
		if _, ok := schema.Lookup(setting.Key); !ok {
			if strict {
				problems = append(problems, locatedProblem{
					problem: Problem{
						Kind:   UnknownKey,
						Key:    setting.Key,
						Detail: "not declared by the schema",
					},
					location: setting.Location,
				})
			}
			continue
		}
		if seen[setting.Key] == nil {
			seen[setting.Key] = make(map[Source]struct{}, 1)
		}
		if _, ok := seen[setting.Key][setting.Source]; ok {
			problems = append(problems, locatedProblem{
				problem: Problem{
					Kind:   DuplicateSetting,
					Key:    setting.Key,
					Detail: "two settings at " + setting.Source.String(),
				},
				location: setting.Location,
			})
			continue
		}
		seen[setting.Key][setting.Source] = struct{}{}
		if !setting.Set {
			// An unset setting carries no value, so it does not outrank a real
			// lower-layer value and is not a winning state for the key.
			continue
		}
		if current, ok := best[setting.Key]; !ok || setting.Source.Rank() > current.Source.Rank() {
			best[setting.Key] = setting
		}
	}

	entries := make([]Entry, 0, len(schema.Definitions))
	for _, definition := range schema.Definitions {
		setting, ok := best[definition.Key]
		if !ok {
			if definition.Required {
				problems = append(problems, locatedProblem{problem: Problem{
					Kind:   MissingRequired,
					Key:    definition.Key,
					Detail: "declared required with no value",
				}})
				continue
			}
			entries = append(entries, Entry{
				Key:    definition.Key,
				Value:  definition.Default,
				Set:    definition.Default != "",
				Source: Default,
				Secret: definition.Secret,
			})
			continue
		}
		if definition.Required && setting.Null {
			problems = append(problems, locatedProblem{
				problem: Problem{
					Kind:   MissingRequired,
					Key:    definition.Key,
					Detail: "declared required but set to null",
				},
				location: setting.Location,
			})
			continue
		}
		entries = append(entries, Entry{
			Key:    definition.Key,
			Value:  setting.Value,
			Set:    setting.Set,
			Null:   setting.Null,
			Source: setting.Source,
			Secret: definition.Secret,
		})
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].problem.Kind != problems[j].problem.Kind {
			return problems[i].problem.Kind < problems[j].problem.Kind
		}
		return problems[i].problem.Key < problems[j].problem.Key
	})
	if len(problems) > 0 {
		return Snapshot{}, problems
	}
	return Snapshot{Entries: entries}, nil
}

func diagnosticFromProblem(problem locatedProblem) contracts.Diagnostic {
	code := CodeInvalidSetting
	switch problem.problem.Kind {
	case InvalidSetting:
		code = CodeInvalidSetting
	case UnknownKey:
		code = CodeUnknownKey
	case MissingRequired:
		code = CodeMissingRequired
	case DuplicateSetting:
		code = CodeDuplicateSetting
	}
	symbol := problem.problem.Key
	if symbol == "" {
		symbol = "-"
	}
	related := []contracts.Related{}
	if problem.problem.Detail != "" {
		related = append(related, contracts.Related{Symbol: symbol, Message: problem.problem.Detail})
	}
	return contracts.Diagnostic{
		SchemaVersion: currentSchemaVersion,
		Code:          code,
		Severity:      contracts.SeverityError,
		Symbol:        symbol,
		Location:      problem.location,
		Related:       related,
		Suggestions:   []contracts.Suggestion{},
	}
}
