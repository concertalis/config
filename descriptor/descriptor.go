// Package descriptor exports the configuration nodes the intelligence graph
// ingests.
//
// Each schema definition becomes a config key node carrying the schema version,
// kind-prefixed ID, source span, evidence category, revision and the definition
// metadata. Export reads declarations and never resolves a value, calls a
// constructor or opens a connection. The node kind literal is copied from
// intelligence ADR 0001 as pinned string constants rather than imported from
// that module, which this package must not depend on; a cross-check test keeps
// the copy honest. The wire form is byte-stable so a stored graph can be
// compared with a fresh export.
package descriptor

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/concertalis/config"
	"github.com/concertalis/contracts"
)

// SchemaVersion is the schema version this package writes. A major-only version
// marshals as the number 1.
func SchemaVersion() contracts.SchemaVersion {
	return contracts.SchemaVersion{Major: 1}
}

// NodeKind is an intelligence node kind.
type NodeKind string

// NodeConfigKey is the config key node kind from specification §12.1. It is the
// literal intelligence declares as NodeConfigKey.
const NodeConfigKey NodeKind = "config key"

// Evidence is an intelligence confidence category.
type Evidence string

// The confidence categories in specification §12.1 order.
const (
	EvidenceVerifiedStatic  Evidence = "verified static"
	EvidenceDeclared        Evidence = "declared"
	EvidenceObservedRuntime Evidence = "observed runtime"
	EvidenceInferred        Evidence = "inferred"
	EvidenceUnknown         Evidence = "unknown"
)

// Validate rejects a category outside the specification vocabulary.
func (e Evidence) Validate() error {
	switch e {
	case EvidenceVerifiedStatic, EvidenceDeclared, EvidenceObservedRuntime, EvidenceInferred, EvidenceUnknown:
		return nil
	default:
		return fmt.Errorf("%w: evidence %q is not a confidence category", ErrInvalid, string(e))
	}
}

// Descriptor is one exported config key node. ModuleVersion names the module
// that declared the key; an empty value means the caller did not know it, which
// is allowed and mirrors the container descriptor.
//
//nolint:govet // fieldalignment: the wire order is the contract
type Descriptor struct {
	ID            string                  `json:"id"`
	Kind          NodeKind                `json:"kind"`
	Name          string                  `json:"name"`
	SchemaVersion contracts.SchemaVersion `json:"schema_version"`
	SourceSpan    contracts.SourceSpan    `json:"source_span"`
	ModuleVersion string                  `json:"module_version"`
	Evidence      Evidence                `json:"evidence"`
	Revision      contracts.Revision      `json:"revision"`
	Default       string                  `json:"default"`
	Required      bool                    `json:"required"`
	Secret        bool                    `json:"secret"`
	Reloadable    bool                    `json:"reloadable"`
}

// Declaration is one schema definition together with the source site that
// declared it, the evidence category for the claim and the declaring module's
// version. ModuleVersion may be empty when the caller did not know it.
//
//nolint:govet // fieldalignment: the field order mirrors the container declaration
type Declaration struct {
	Definition    config.Definition
	Span          contracts.SourceSpan
	Evidence      Evidence
	ModuleVersion string
}

// Request is one export run.
type Request struct {
	Revision     contracts.Revision
	Declarations []Declaration
}

var (
	// ErrNoDeclarations reports an empty request.
	ErrNoDeclarations = errors.New("config/descriptor: no declarations")
	// ErrMissingSpan reports a declaration without its source span.
	ErrMissingSpan = errors.New("config/descriptor: declaration has no source span")
	// ErrInvalid wraps every malformed declaration or descriptor.
	ErrInvalid = errors.New("config/descriptor: invalid descriptor")
)

// Export projects the declarations onto config key descriptors, sorted by ID.
//
// The request must be non-empty, every declaration needs a valid definition key
// and a non-zero valid source span, and two declarations may not name the same
// key. An empty evidence category defaults to declared. On any error Export
// returns nil descriptors.
func Export(req Request) ([]Descriptor, error) {
	if len(req.Declarations) == 0 {
		return nil, ErrNoDeclarations
	}

	version := SchemaVersion()
	prefix := kindPrefix(NodeConfigKey)
	descriptors := make([]Descriptor, 0, len(req.Declarations))
	seen := make(map[string]struct{}, len(req.Declarations))

	for i, declaration := range req.Declarations {
		definition := declaration.Definition
		if err := (config.Schema{Definitions: []config.Definition{definition}}).Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}
		if declaration.Span.IsZero() {
			return nil, fmt.Errorf("%w (declaration %d)", ErrMissingSpan, i)
		}
		if err := declaration.Span.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: invalid source span: %w", ErrInvalid, i, err)
		}
		evidence := declaration.Evidence
		if evidence == "" {
			evidence = EvidenceDeclared
		}
		if err := evidence.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}

		id := prefix + ":" + definition.Key
		if _, duplicate := seen[id]; duplicate {
			return nil, fmt.Errorf("%w: duplicate id %q", ErrInvalid, id)
		}
		seen[id] = struct{}{}

		defaultValue := definition.Default
		if definition.Secret && defaultValue != "" {
			defaultValue = config.RedactedValue
		}
		descriptor := Descriptor{
			ID:            id,
			Kind:          NodeConfigKey,
			Name:          definition.Key,
			SchemaVersion: version,
			SourceSpan:    declaration.Span,
			ModuleVersion: declaration.ModuleVersion,
			Evidence:      evidence,
			Revision:      req.Revision,
			Default:       defaultValue,
			Required:      definition.Required,
			Secret:        definition.Secret,
			Reloadable:    definition.Reloadable,
		}
		if err := descriptor.Validate(); err != nil {
			return nil, fmt.Errorf("%w: declaration %d: %w", ErrInvalid, i, err)
		}
		descriptors = append(descriptors, descriptor)
	}

	slices.SortFunc(descriptors, func(a, b Descriptor) int {
		return strings.Compare(a.ID, b.ID)
	})
	return descriptors, nil
}

// Validate checks that a descriptor carries its schema version, well-formed
// kind-prefixed identifier, matching name, source span, evidence category and
// redacted secret default. ModuleVersion is optional: an empty value means the
// caller did not know the declaring module's version.
func (d Descriptor) Validate() error {
	if err := d.SchemaVersion.Validate(); err != nil {
		return fmt.Errorf("%w: schema_version: %w", ErrInvalid, err)
	}
	if d.Kind != NodeConfigKey {
		return fmt.Errorf("%w: kind %q is not %q", ErrInvalid, d.Kind, NodeConfigKey)
	}
	if err := validateID(d.ID, d.Name); err != nil {
		return fmt.Errorf("%w: id: %w", ErrInvalid, err)
	}
	if d.SourceSpan.IsZero() {
		return fmt.Errorf("%w: %s has no source span", ErrInvalid, d.ID)
	}
	if err := d.SourceSpan.Validate(); err != nil {
		return fmt.Errorf("%w: source_span: %w", ErrInvalid, err)
	}
	if err := d.Evidence.Validate(); err != nil {
		return err
	}
	if d.Secret && d.Default != "" && d.Default != config.RedactedValue {
		return fmt.Errorf("%w: %s is secret but its default is not redacted", ErrInvalid, d.ID)
	}
	return nil
}

// JSON renders descriptors as indented JSON with a fixed field order and the
// caller's order. No map is encoded, so the same descriptors produce the same
// bytes on every run.
func JSON(descriptors []Descriptor) ([]byte, error) {
	for _, descriptor := range descriptors {
		if err := descriptor.Validate(); err != nil {
			return nil, err
		}
	}
	var buffer bytes.Buffer
	if err := json.MarshalWrite(&buffer, descriptors, jsontext.WithIndent("  ")); err != nil {
		return nil, fmt.Errorf("config/descriptor: marshal: %w", err)
	}
	return buffer.Bytes(), nil
}

// kindPrefix derives the ID prefix from the kind literal: lowercased, with
// spaces replaced by hyphens, so "config key" becomes "config-key".
func kindPrefix(kind NodeKind) string {
	return strings.ReplaceAll(strings.ToLower(string(kind)), " ", "-")
}

// validateID checks that the ID names the config key kind, splits at the first
// colon and carries a non-empty subject equal to the key verbatim.
func validateID(id, name string) error {
	prefix, subject, ok := strings.Cut(id, ":")
	if !ok {
		return errors.New("want <kind>:<subject>")
	}
	if want := kindPrefix(NodeConfigKey); prefix != want {
		return fmt.Errorf("prefix %q is not %q", prefix, want)
	}
	if strings.TrimSpace(subject) == "" {
		return errors.New("want a non-empty subject after the kind prefix")
	}
	if name == "" || strings.TrimSpace(name) != name {
		return errors.New("want a config key name without surrounding whitespace")
	}
	if subject != name {
		return fmt.Errorf("subject %q does not match name %q", subject, name)
	}
	return nil
}
