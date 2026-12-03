# Glossary

## Schema

The list of definitions a configuration is allowed to contain, which declares every key, its default, and whether it is required, secret or reloadable.

## Definition

One entry in a schema: a dotted lower-case key, a default value and the required, secret and reloadable flags that apply to it.

## Setting

A supplied value together with its source, valid only when it is unset, explicitly null or a real value, never a combination of those.

## Source

One of the five ranks a value can come from — default, base file, environment file, environment binding or command-line override.

## Precedence

The total order over sources that decides which setting wins for a key, with no deep merge and no per-key overlay of maps.

## Snapshot

The resolved set of entries a caller receives, sorted by key, immutable by default and carrying the source of every value.

## Provenance

The record on each resolved entry of the source it came from, so a surprising value can be traced without a debugger.

## Redaction

The operation that returns the same entries with every secret value replaced, which is the form a log line, diagnostic or graph export may carry.

## Strict mode

The resolving flag that turns a setting for a key the schema does not declare into an error instead of ignoring it.
