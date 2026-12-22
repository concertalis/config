package config

import (
	"errors"
	"strconv"
	"strings"
)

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

// Definition declares one configuration key, its default and its flags.
//
// Values are strings in v0.1.0; typed decoding belongs to the caller, which is
// what keeps zero and unset apart and refuses silent coercion.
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

// Validate rejects empty or malformed keys and duplicates.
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

// Setting is one supplied value together with its source.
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

// Entry is a resolved value with provenance. For a secret entry that
// SecretResolver resolved, Reference holds the original provider:reference and
// Value holds the real secret; Redacted clears both the value and the
// reference. An unresolved secret entry has an empty Reference and its Value is
// the supplied setting text.
//
//nolint:govet // fieldalignment: the field order keeps the ADR 0001 contract fields and appends Reference
type Entry struct {
	Key    string
	Value  string
	Set    bool
	Null   bool
	Source Source
	Secret bool
	// Reference is the original provider:reference a secret was resolved from.
	Reference string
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

// RedactedValue is the replacement Redacted writes for a secret.
const RedactedValue = "[redacted]"

// Redacted returns the entries with every secret value replaced.
func (s Snapshot) Redacted() []Entry {
	out := make([]Entry, len(s.Entries))
	for i, entry := range s.Entries {
		if entry.Secret {
			entry.Value = RedactedValue
			entry.Reference = ""
		}
		out[i] = entry
	}
	return out
}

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
//nolint:govet // fieldalignment: the field order is the ADR 0001 public contract
type Problem struct {
	Kind   ProblemKind
	Key    string
	Detail string
}

// Error renders kind, key and detail on one line.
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
