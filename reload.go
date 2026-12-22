package config

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// ErrNotReloadable reports an attempt to reload a key whose schema definition
// does not declare it reloadable.
var ErrNotReloadable = errors.New("config: key is not reloadable")

// ErrSecretResolutionRequired reports a reload of a reloadable secret whose
// reference changed while the reloader has no resolver to resolve it. The
// reloader refuses rather than installing the reference text as the value.
var ErrSecretResolutionRequired = errors.New("config: reloadable secret reference changed without a resolver")

// Reloader owns an immutable snapshot and swaps it atomically only when every
// changed key is declared reloadable in the schema.
//
// A secret entry is compared with the candidate by its original reference, not
// by its resolved value. An unchanged reference keeps the resolved value; a
// changed reference on a reloadable secret is resolved through the configured
// SecretResolver, if any, and otherwise refused with
// ErrSecretResolutionRequired. Non-reloadable secret references are compared
// the same way, so an unchanged reference does not look like a change and a
// changed one is refused with ErrNotReloadable.
//
//nolint:govet // fieldalignment: the mutex stays beside the pointer it guards
type Reloader struct {
	current  atomic.Pointer[Snapshot]
	mu       sync.Mutex
	resolver *SecretResolver
	schema   Schema
}

// NewReloader validates the schema and initial snapshot and returns a reloader
// holding a private copy of the snapshot. It has no secret resolver, so a
// reload that changes a reloadable secret reference fails with
// ErrSecretResolutionRequired.
func NewReloader(schema Schema, initial Snapshot) (*Reloader, error) {
	return newReloader(schema, initial, nil)
}

// NewReloaderWithResolver is NewReloader with a secret resolver for reloads
// that change a reloadable secret reference. The resolver resolves only the
// changed reloadable secret entries; unchanged references keep their resolved
// values and non-reloadable entries are never re-resolved.
func NewReloaderWithResolver(schema Schema, initial Snapshot, resolver SecretResolver) (*Reloader, error) {
	return newReloader(schema, initial, &resolver)
}

func newReloader(schema Schema, initial Snapshot, resolver *SecretResolver) (*Reloader, error) {
	if err := validateSnapshot(schema, initial); err != nil {
		return nil, err
	}
	entries := slices.Clone(initial.Entries)
	for i := range entries {
		definition, _ := schema.Lookup(entries[i].Key)
		entries[i].Secret = definition.Secret
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return strings.Compare(a.Key, b.Key)
	})
	reloader := &Reloader{schema: schema, resolver: resolver}
	reloader.current.Store(&Snapshot{Entries: entries})
	return reloader, nil
}

// Snapshot returns the current immutable snapshot. The returned entries are a
// copy, so a caller mutating the slice cannot alter the reloader.
func (r *Reloader) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{}
	}
	current := r.current.Load()
	if current == nil {
		return Snapshot{}
	}
	return Snapshot{Entries: slices.Clone(current.Entries)}
}

// Reload validates the new settings, rejects any change to a key whose
// definition is not reloadable and atomically replaces the snapshot with one
// carrying the new reloadable values. On any error the snapshot is unchanged.
//
// A non-reloadable secret whose reference is unchanged is not treated as a
// change even when the current snapshot holds the resolved value. For a
// reloadable secret, an unchanged reference keeps the current resolved value
// and reference; a changed reference is resolved through the reloader's
// resolver, or refused with ErrSecretResolutionRequired when none is set.
func (r *Reloader) Reload(settings []Setting, strict bool) error {
	if r == nil {
		return errors.New("config: nil reloader")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	current := r.current.Load()
	if current == nil {
		return errors.New("config: reloader has no snapshot")
	}
	candidate, problems := Resolve(r.schema, settings, strict)
	if problems != nil {
		return problems
	}

	candidateByKey := make(map[string]Entry, len(candidate.Entries))
	for _, entry := range candidate.Entries {
		candidateByKey[entry.Key] = entry
	}
	for _, entry := range candidate.Entries {
		definition, ok := r.schema.Lookup(entry.Key)
		if !ok {
			return fmt.Errorf("%w: %s", ErrNotReloadable, entry.Key)
		}
		if definition.Reloadable {
			continue
		}
		old, present := current.Lookup(entry.Key)
		if !present || !sameNonReloadable(old, entry, definition.Secret) {
			return fmt.Errorf("%w: %s", ErrNotReloadable, entry.Key)
		}
	}

	nextEntries := make([]Entry, 0, len(current.Entries))
	var pending []Entry
	for _, entry := range current.Entries {
		definition, _ := r.schema.Lookup(entry.Key)
		if !definition.Reloadable {
			nextEntries = append(nextEntries, entry)
			continue
		}
		candidateEntry := candidateByKey[entry.Key]
		if !definition.Secret || !candidateEntry.Set || candidateEntry.Null {
			nextEntries = append(nextEntries, candidateEntry)
			continue
		}
		candidateReference := entryReference(candidateEntry)
		if candidateReference == entryReference(entry) {
			if entry.Reference != "" {
				resolved := candidateEntry
				resolved.Value = entry.Value
				resolved.Reference = entry.Reference
				candidateEntry = resolved
			}
			nextEntries = append(nextEntries, candidateEntry)
			continue
		}
		if r.resolver == nil {
			return fmt.Errorf("%w: %s", ErrSecretResolutionRequired, entry.Key)
		}
		pending = append(pending, candidateEntry)
		nextEntries = append(nextEntries, candidateEntry)
	}

	if len(pending) > 0 {
		resolvedSnapshot, err := r.resolver.Resolve(context.Background(), r.schema, Snapshot{Entries: pending})
		if err != nil {
			return fmt.Errorf("config: reload: %w", err)
		}
		resolvedByKey := make(map[string]Entry, len(resolvedSnapshot.Entries))
		for _, entry := range resolvedSnapshot.Entries {
			resolvedByKey[entry.Key] = entry
		}
		for i := range nextEntries {
			if resolved, ok := resolvedByKey[nextEntries[i].Key]; ok {
				nextEntries[i] = resolved
			}
		}
	}

	slices.SortFunc(nextEntries, func(a, b Entry) int {
		return strings.Compare(a.Key, b.Key)
	})
	next := Snapshot{Entries: nextEntries}
	r.current.Store(&next)
	return nil
}

// sameNonReloadable reports whether candidate is the same setting as old for a
// non-reloadable key. Secret entries compare by reference so a resolved value
// does not look like a change; other entries compare by value.
func sameNonReloadable(old, candidate Entry, secret bool) bool {
	if old.Key != candidate.Key || old.Set != candidate.Set || old.Null != candidate.Null ||
		old.Source != candidate.Source || old.Secret != candidate.Secret {
		return false
	}
	if secret {
		return entryReference(old) == entryReference(candidate)
	}
	return old.Value == candidate.Value
}

// entryReference is the reference a secret entry stands for: Reference when the
// entry was resolved, otherwise the supplied setting text in Value.
func entryReference(entry Entry) string {
	if entry.Reference != "" {
		return entry.Reference
	}
	return entry.Value
}
