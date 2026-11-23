// Package config loads and validates configuration from ordered sources.
package config

// Options selects configuration sources in increasing precedence order.
type Options struct {
	// Defaults contains baseline values using dotted keys.
	Defaults map[string]any
	// YAMLFile names a required YAML file when non-empty.
	YAMLFile string
	// EnvPrefix limits environment variables considered by the loader.
	EnvPrefix string
	// Overrides contains final explicit values using dotted keys.
	Overrides map[string]any
}
