package config

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
)

// ErrSecretNotFound reports that no provider had a secret for the requested
// key. A failure names the provider, never the secret value.
var ErrSecretNotFound = errors.New("config: secret not found")

// Secret wraps a resolved secret value. Its string, formatting, JSON, text and
// slog forms all redact, so printing or encoding it cannot leak the value.
// Reach the real value only through the explicit Reveal method.
type Secret struct {
	value string
}

// NewSecret wraps value in a Secret.
func NewSecret(value string) Secret {
	return Secret{value: value}
}

// Reveal returns the resolved secret value. Callers that need the plaintext
// must call it deliberately.
func (s Secret) Reveal() string {
	return s.value
}

// IsZero reports whether the secret has no value.
func (s Secret) IsZero() bool {
	return s.value == ""
}

// String always returns RedactedValue.
func (s Secret) String() string {
	return RedactedValue
}

// GoString always returns a redacted representation.
func (s Secret) GoString() string {
	return "config.Secret(" + strconv.Quote(RedactedValue) + ")"
}

// Format implements fmt.Formatter so every verb, including %#v and %q,
// redacts the value.
func (s Secret) Format(f fmt.State, _ rune) {
	_, _ = f.Write([]byte(RedactedValue))
}

// MarshalText implements encoding.TextMarshaler by redacting the value.
func (s Secret) MarshalText() ([]byte, error) {
	return []byte(RedactedValue), nil
}

// MarshalJSON implements json.Marshaler by redacting the value.
func (s Secret) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(RedactedValue)), nil
}

// LogValue implements slog.LogValuer by redacting the value.
func (s Secret) LogValue() slog.Value {
	return slog.StringValue(RedactedValue)
}

// Provider resolves a secret for a configuration key. Implementations name
// themselves in diagnostics and must return ErrSecretNotFound when they do not
// hold a value for the key.
type Provider interface {
	Name() string
	Resolve(ctx context.Context, key string) (Secret, error)
}

// EnvironmentProvider resolves secrets from an injected environment lookup.
// The lookup is caller-supplied rather than hidden global I/O; pass os.LookupEnv
// in an application or a map lookup in a test.
type EnvironmentProvider struct {
	lookup func(string) (string, bool)
	name   string
	prefix string
}

// NewEnvironmentProvider builds an environment provider with no variable-name
// prefix. A config key such as db.password becomes DB_PASSWORD.
func NewEnvironmentProvider(lookup func(string) (string, bool)) *EnvironmentProvider {
	return &EnvironmentProvider{name: "env", lookup: lookup}
}

// NewEnvironmentProviderWithPrefix builds an environment provider that prepends
// prefix to every derived variable name.
func NewEnvironmentProviderWithPrefix(prefix string, lookup func(string) (string, bool)) *EnvironmentProvider {
	return &EnvironmentProvider{name: "env", prefix: prefix, lookup: lookup}
}

// Name returns the provider name used in diagnostics.
func (p *EnvironmentProvider) Name() string {
	if p == nil || p.name == "" {
		return "env"
	}
	return p.name
}

// Resolve reads the environment variable derived from key. A missing variable
// returns ErrSecretNotFound wrapped with the provider name; the error never
// carries a value.
func (p *EnvironmentProvider) Resolve(ctx context.Context, key string) (Secret, error) {
	name := p.Name()
	if err := ctx.Err(); err != nil {
		return Secret{}, fmt.Errorf("config: secret provider %s: %w", name, err)
	}
	if p == nil || p.lookup == nil {
		return Secret{}, fmt.Errorf("config: secret provider %s: no environment lookup", name)
	}
	variable := p.variableName(key)
	value, ok := p.lookup(variable)
	if !ok {
		return Secret{}, fmt.Errorf("config: secret provider %s: %w", name, ErrSecretNotFound)
	}
	return NewSecret(value), nil
}

// variableName turns a dotted configuration key into an upper-case environment
// variable, applying the configured prefix.
func (p *EnvironmentProvider) variableName(key string) string {
	var builder strings.Builder
	builder.Grow(len(p.prefix) + len(key))
	builder.WriteString(p.prefix)
	for i := 0; i < len(key); i++ {
		switch c := key[i]; {
		case c >= 'a' && c <= 'z':
			builder.WriteByte(c - 'a' + 'A')
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
			builder.WriteByte(c)
		default:
			builder.WriteByte('_')
		}
	}
	return builder.String()
}

// SecretError reports that a provider could not resolve a secret. It carries
// the provider name and the configuration key, never the secret value or its
// reference.
type SecretError struct {
	Provider string
	Key      string
}

// Error renders the provider and key without any secret value.
func (e *SecretError) Error() string {
	provider := e.Provider
	if provider == "" {
		provider = "unknown"
	}
	return "config: secret provider " + provider + ": missing secret for " + e.Key
}

// Unwrap exposes ErrSecretNotFound to errors.Is.
func (e *SecretError) Unwrap() error {
	return ErrSecretNotFound
}

// SecretResolver resolves secret references through an ordered list of
// providers. A secret setting value is a reference of the form
// "provider:reference": the provider named before the first colon receives the
// rest verbatim.
type SecretResolver struct {
	providers []Provider
}

// NewSecretResolver builds a resolver over the given providers. The slice is
// copied so later caller mutation does not change the resolver.
func NewSecretResolver(providers ...Provider) SecretResolver {
	return SecretResolver{providers: slices.Clone(providers)}
}

// Resolve returns a copy of snapshot with every declared secret entry that is
// set and not null resolved through its provider. The snapshot holds the real
// value, as ADR 0001 requires, and the Entry.Reference keeps the original
// provider:reference so a reload can compare references without exposing the
// value. Use Snapshot.Redacted for anything that leaves the process. On failure
// no partial snapshot is returned and the error names a well-formed provider,
// never the value, the reference or a malformed setting value.
func (r SecretResolver) Resolve(ctx context.Context, schema Schema, snapshot Snapshot) (Snapshot, error) {
	if err := schema.Validate(); err != nil {
		return Snapshot{}, err
	}
	entries := slices.Clone(snapshot.Entries)
	for i := range entries {
		definition, ok := schema.Lookup(entries[i].Key)
		if !ok {
			return Snapshot{}, fmt.Errorf("config: snapshot entry %s is not declared by the schema", entries[i].Key)
		}
		if !definition.Secret {
			continue
		}
		entries[i].Secret = true
		if !entries[i].Set || entries[i].Null {
			continue
		}
		raw := entries[i].Value
		providerName, reference, ok := strings.Cut(raw, ":")
		if !ok || providerName == "" || reference == "" {
			// A malformed reference may be a raw secret value placed where a
			// provider:reference belongs, so never echo any part of it.
			return Snapshot{}, &SecretError{Key: entries[i].Key}
		}
		provider, found := r.provider(providerName)
		if !found {
			return Snapshot{}, &SecretError{Provider: providerName, Key: entries[i].Key}
		}
		secret, err := provider.Resolve(ctx, reference)
		if err != nil {
			if errors.Is(err, ErrSecretNotFound) {
				return Snapshot{}, &SecretError{Provider: providerName, Key: entries[i].Key}
			}
			return Snapshot{}, fmt.Errorf("config: secret provider %s for %s: %w", providerName, entries[i].Key, err)
		}
		entries[i].Value = secret.Reveal()
		entries[i].Reference = raw
	}
	return Snapshot{Entries: entries}, nil
}

func (r SecretResolver) provider(name string) (Provider, bool) {
	for _, provider := range r.providers {
		if provider != nil && provider.Name() == name {
			return provider, true
		}
	}
	return nil, false
}
