package config_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/concertalis/config"
	"github.com/concertalis/contracts"
)

func ExampleParseSource() {
	source, err := config.ParseSource("environment")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(source, source.Rank())
	// Output:
	// environment 4
}

func ExampleSchema_Validate() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.port", Default: "8080"},
	}}
	fmt.Println(schema.Validate())
	definition, ok := schema.Lookup("app.port")
	fmt.Println(definition.Key, definition.Default, ok)
	// Output:
	// <nil>
	// app.port 8080 true
}

func ExampleSetting_Validate() {
	zero := config.Setting{Key: "app.port", Value: "", Set: true, Source: config.BaseFile}
	null := config.Setting{Key: "app.port", Set: true, Null: true, Source: config.Environment}
	bad := config.Setting{Key: "app.port", Value: "x", Set: true, Null: true, Source: config.BaseFile}
	fmt.Println(zero.Validate())
	fmt.Println(null.Validate())
	fmt.Println(bad.Validate())
	// Output:
	// <nil>
	// <nil>
	// config: setting: a null setting carries no value
}

func ExampleResolve() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.host", Default: "localhost"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
	}}
	settings := []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "app.port", Value: "9090", Set: true, Source: config.Environment},
		{Key: "db.password", Value: "s3cret", Set: true, Source: config.Environment},
	}
	snapshot, problems := config.Resolve(schema, settings, true)
	fmt.Println(problems == nil)
	port, _ := snapshot.Lookup("app.port")
	fmt.Println(port.Value, port.Source)
	for _, entry := range snapshot.Redacted() {
		if entry.Key == "db.password" {
			fmt.Println(entry.Key, entry.Value)
		}
	}
	// Output:
	// true
	// 9090 environment
	// db.password [redacted]
}

func ExampleSnapshot_Redacted() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "s3cret", Set: true, Source: config.Environment},
	}, true)
	if problems != nil {
		fmt.Println(problems)
		return
	}
	for _, entry := range snapshot.Redacted() {
		fmt.Println(entry.Key, entry.Value, entry.Source, entry.Secret)
	}
	// Output:
	// db.password [redacted] environment true
}

func ExampleLoad() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.host", Default: "localhost"},
		{Key: "app.port"},
	}}
	input := config.LoadInput{
		BaseFile: []config.LocatedSetting{
			{Key: "app.host", Value: "base.example", Set: true, Location: contracts.Location{File: "config/base.conf", Line: 2}},
			{Key: "app.port", Value: "8080", Set: true, Location: contracts.Location{File: "config/base.conf", Line: 3}},
		},
		Overrides: []config.LocatedSetting{
			{Key: "app.port", Value: "9090", Set: true},
		},
	}
	snapshot, diagnostics := config.Load(schema, input, true)
	fmt.Println(len(diagnostics))
	port, _ := snapshot.Lookup("app.port")
	fmt.Println(port.Value, port.Source)

	_, diagnostics = config.Load(schema, config.LoadInput{
		BaseFile: []config.LocatedSetting{
			{Key: "app.unknown", Value: "x", Set: true, Location: contracts.Location{File: "config/base.conf", Line: 4}},
		},
	}, true)
	fmt.Println(diagnostics[0].Code, diagnostics[0].Location.File, diagnostics[0].Location.Line)
	// Output:
	// 0
	// 9090 override
	// CONFIG_UNKNOWN_KEY config/base.conf 4
}

func ExampleSecret() {
	secret := config.NewSecret("plaintext-value")
	fmt.Println(secret)
	encoded, err := json.Marshal(struct {
		Token config.Secret `json:"token"`
	}{Token: secret})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(encoded))
	// Output:
	// [redacted]
	// {"token":"[redacted]"}
}

func ExampleEnvironmentProvider() {
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" {
			return "s3cret", true
		}
		return "", false
	})
	secret, err := provider.Resolve(context.Background(), "db.password")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(secret, secret.Reveal() == "s3cret")
	// Output:
	// [redacted] true
}

func ExampleSecretResolver_Resolve() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "db.password", Required: true, Secret: true},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "db.password", Value: "env:DB_PASSWORD", Set: true, Source: config.BaseFile},
	}, true)
	fmt.Println(problems == nil)
	provider := config.NewEnvironmentProvider(func(name string) (string, bool) {
		if name == "DB_PASSWORD" {
			return "s3cret", true
		}
		return "", false
	})
	resolved, err := config.NewSecretResolver(provider).Resolve(context.Background(), schema, snapshot)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, entry := range resolved.Redacted() {
		fmt.Println(entry.Key, entry.Value, entry.Source)
	}
	// Output:
	// true
	// db.password [redacted] base_file
}

func ExampleExport() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.host", Default: "localhost"},
		{Key: "app.port", Required: true},
		{Key: "db.password", Required: true, Secret: true},
	}}
	snapshot, problems := config.Resolve(schema, []config.Setting{
		{Key: "app.port", Value: "8080", Set: true, Source: config.BaseFile},
		{Key: "db.password", Value: "s3cret", Set: true, Source: config.Environment},
	}, true)
	fmt.Println(problems == nil)
	exported, err := config.Export(schema, snapshot)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, entry := range exported.Entries {
		fmt.Println(entry.Key, entry.Value, entry.Source)
	}
	encoded, err := exported.JSON()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(exported.SchemaVersion, len(encoded) > 0)
	// Output:
	// true
	// app.host localhost default
	// app.port 8080 base_file
	// db.password [redacted] environment
	// 1.0.0 true
}

func ExampleNewReloader() {
	schema := config.Schema{Definitions: []config.Definition{
		{Key: "app.name", Required: true},
		{Key: "app.log", Default: "info", Reloadable: true},
	}}
	initial, problems := config.Resolve(schema, []config.Setting{
		{Key: "app.name", Value: "api", Set: true, Source: config.BaseFile},
	}, true)
	fmt.Println(problems == nil)
	reloader, err := config.NewReloader(schema, initial)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(reloader.Reload(context.Background(), []config.Setting{
		{Key: "app.name", Value: "api", Set: true, Source: config.BaseFile},
		{Key: "app.log", Value: "debug", Set: true, Source: config.BaseFile},
	}, true))
	logLevel, _ := reloader.Snapshot().Lookup("app.log")
	fmt.Println(logLevel.Value, logLevel.Source)

	err = reloader.Reload(context.Background(), []config.Setting{
		{Key: "app.name", Value: "changed", Set: true, Source: config.BaseFile},
		{Key: "app.log", Value: "trace", Set: true, Source: config.BaseFile},
	}, true)
	fmt.Println(errors.Is(err, config.ErrNotReloadable))
	logLevel, _ = reloader.Snapshot().Lookup("app.log")
	fmt.Println(logLevel.Value)
	// Output:
	// true
	// <nil>
	// debug base_file
	// true
	// debug
}
