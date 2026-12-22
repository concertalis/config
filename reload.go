package config

import (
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

// Reloader owns an immutable snapshot and swaps it atomically only when every
// changed key is declared reloadable in the schema.
//
//nolint:govet // fieldalignment: the mutex stays beside the pointer it guards
type Reloader struct {
	current atomic.Pointer[Snapshot]
	mu      sync.Mutex
	schema  Schema
}

// NewReloader validates the schema and initial snapshot and returns a reloader
// holding a private copy of the snapshot.
func NewReloader(schema Schema, initial Snapshot) (*Reloader, error) {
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
	reloader := &Reloader{schema: schema}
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
		if !present || old != entry {
			return fmt.Errorf("%w: %s", ErrNotReloadable, entry.Key)
		}
	}

	nextEntries := make([]Entry, 0, len(current.Entries))
	for _, entry := range current.Entries {
		definition, _ := r.schema.Lookup(entry.Key)
		if definition.Reloadable {
			entry = candidateByKey[entry.Key]
		}
		nextEntries = append(nextEntries, entry)
	}
	slices.SortFunc(nextEntries, func(a, b Entry) int {
		return strings.Compare(a.Key, b.Key)
	})
	next := Snapshot{Entries: nextEntries}
	r.current.Store(&next)
	return nil
}
