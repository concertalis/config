package probe

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

// --- Sources -------------------------------------------------------------

// Source is one layer of the precedence chain, ordered from weakest to
// strongest.
type Source uint8

// The five layers, in precedence order.
const (
	Default Source = iota + 1
	BaseFile
	EnvironmentFile
	Environment
	Override
)

// ParseSource reads the lower-case name String renders.
func ParseSource(s string) (Source, error) {
	switch s {
	case "default":
		return Default, nil
	case "base_file":
		return BaseFile, nil
	case "environment_file":
		return EnvironmentFile, nil
	case "environment":
		return Environment, nil
	case "override":
		return Override, nil
	default:
		return 0, errors.New("config: source: want default, base_file, environment_file, environment or override")
	}
}

// String renders the lower-case name.
func (s Source) String() string {
	switch s {
	case Default:
		return "default"
	case BaseFile:
		return "base_file"
	case EnvironmentFile:
		return "environment_file"
	case Environment:
		return "environment"
	case Override:
		return "override"
	default:
		return "invalid"
	}
}

// Rank is the precedence position, highest wins.
func (s Source) Rank() int {
	return int(s)
}

// --- Schema --------------------------------------------------------------

// Definition declares one configuration key.
type Definition struct {
	Key        string
	Default    string
	Required   bool
	Secret     bool
	Reloadable bool
}

// Schema is the set of declared keys.
type Schema struct {
	Definitions []Definition
}

// Validate rejects empty keys and duplicates.
func (s Schema) Validate() error {
	seen := make(map[string]struct{}, len(s.Definitions))
	for _, definition := range s.Definitions {
		if !validKey(definition.Key) {
			return errors.New("config: schema.key: want dotted lower-case segments, got " + strconv.Quote(definition.Key))
		}
		if _, ok := seen[definition.Key]; ok {
			return errors.New("config: schema.key: duplicate " + definition.Key)
		}
		seen[definition.Key] = struct{}{}
	}
	return nil
}

// Lookup returns the definition for a key.
func (s Schema) Lookup(key string) (Definition, bool) {
	for _, definition := range s.Definitions {
		if definition.Key == key {
			return definition, true
		}
	}
	return Definition{}, false
}

// validKey reports whether key is dotted lower-case segments.
func validKey(key string) bool {
	if key == "" {
		return false
	}
	for segment := range strings.SplitSeq(key, ".") {
		if !validPart(segment) {
			return false
		}
	}
	return true
}

func validPart(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' || c == '_':
			if i == 0 || i == len(s)-1 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// --- Settings ------------------------------------------------------------

// Setting is one supplied value and where it came from.
type Setting struct {
	Key    string
	Value  string
	Set    bool
	Null   bool
	Source Source
}

// Validate keeps unset, null and zero apart.
func (s Setting) Validate() error {
	if s.Key == "" {
		return errors.New("config: setting.key: want a key")
	}
	if s.Source < Default || s.Source > Override {
		return errors.New("config: setting.source: unknown source")
	}
	if !s.Set {
		if s.Value != "" || s.Null {
			return errors.New("config: setting: an unset setting carries no value and is not null")
		}
		return nil
	}
	if s.Null && s.Value != "" {
		return errors.New("config: setting: a null setting carries no value")
	}
	return nil
}

// --- Snapshots -----------------------------------------------------------

// Entry is a resolved value with provenance.
type Entry struct {
	Key    string
	Value  string
	Set    bool
	Null   bool
	Source Source
	Secret bool
}

// Snapshot is an immutable resolved configuration.
type Snapshot struct {
	Entries []Entry
}

// Lookup returns the entry for a key.
func (s Snapshot) Lookup(key string) (Entry, bool) {
	for _, entry := range s.Entries {
		if entry.Key == key {
			return entry, true
		}
	}
	return Entry{}, false
}

// Redacted returns the entries with every secret value replaced.
func (s Snapshot) Redacted() []Entry {
	out := make([]Entry, len(s.Entries))
	for i, entry := range s.Entries {
		if entry.Secret {
			entry.Value = RedactedValue
		}
		out[i] = entry
	}
	return out
}

// --- Problems ------------------------------------------------------------

// ProblemKind names a class of resolution problem.
type ProblemKind uint8

// The problem kinds.
const (
	InvalidSetting ProblemKind = iota + 1
	UnknownKey
	MissingRequired
	DuplicateSetting
)

// String renders the human name.
func (k ProblemKind) String() string {
	switch k {
	case InvalidSetting:
		return "invalid setting"
	case UnknownKey:
		return "unknown key"
	case MissingRequired:
		return "missing required"
	case DuplicateSetting:
		return "duplicate setting"
	default:
		return "unknown problem"
	}
}

// Problem is one resolution failure.
//
// Kind, key and detail read as one sentence; the type is small and not hot.
//
//nolint:govet // fieldalignment
type Problem struct {
	Kind   ProblemKind
	Key    string
	Detail string
}

// Error renders kind, key and detail.
func (p Problem) Error() string {
	return p.Kind.String() + ": " + p.Key + ": " + p.Detail
}

// Problems is the full result of a resolution pass.
type Problems []Problem

// Error renders one problem per line.
func (p Problems) Error() string {
	if len(p) == 0 {
		return ""
	}
	lines := make([]string, 0, len(p)+1)
	lines = append(lines, strconv.Itoa(len(p))+" configuration problems:")
	for _, problem := range p {
		lines = append(lines, "  "+problem.Error())
	}
	return strings.Join(lines, "\n")
}

// --- Resolution ----------------------------------------------------------

// Resolve layers the settings over the schema. Strict mode rejects a setting
// whose key the schema does not declare. It returns the snapshot and every
// problem it found; a non-nil problem list means the snapshot is not usable.
func Resolve(schema Schema, settings []Setting, strict bool) (Snapshot, Problems) {
	var problems Problems
	if err := schema.Validate(); err != nil {
		problems = append(problems, Problem{Kind: InvalidSetting, Key: "-", Detail: err.Error()})
	}

	seen := make(map[string]map[Source]struct{}, len(settings))
	best := make(map[string]Setting, len(settings))
	for _, setting := range settings {
		if err := setting.Validate(); err != nil {
			problems = append(problems, Problem{Kind: InvalidSetting, Key: setting.Key, Detail: err.Error()})
			continue
		}
		if _, ok := schema.Lookup(setting.Key); !ok {
			if strict {
				problems = append(problems, Problem{Kind: UnknownKey, Key: setting.Key, Detail: "not declared by the schema"})
			}
			continue
		}
		if seen[setting.Key] == nil {
			seen[setting.Key] = make(map[Source]struct{}, 1)
		}
		if _, ok := seen[setting.Key][setting.Source]; ok {
			problems = append(problems, Problem{Kind: DuplicateSetting, Key: setting.Key, Detail: "two settings at " + setting.Source.String()})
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
				problems = append(problems, Problem{Kind: MissingRequired, Key: definition.Key, Detail: "declared required with no value"})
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
			problems = append(problems, Problem{Kind: MissingRequired, Key: definition.Key, Detail: "declared required but set to null"})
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
		if problems[i].Kind != problems[j].Kind {
			return problems[i].Kind < problems[j].Kind
		}
		return problems[i].Key < problems[j].Key
	})
	if len(problems) > 0 {
		return Snapshot{}, problems
	}
	return Snapshot{Entries: entries}, nil
}

// RedactedValue is the replacement Redacted writes for a secret.
const RedactedValue = "[redacted]"
