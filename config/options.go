package config

type Options struct {
	Defaults  map[string]any
	YAMLFile  string
	EnvPrefix string
	Overrides map[string]any
}
