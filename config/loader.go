package config

import (
	"fmt"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// Load merges configured sources into target and validates the decoded value.
func Load(target any, opts Options) error {
	if target == nil {
		return fmt.Errorf("configuration target must not be nil")
	}

	k := koanf.New(".")
	if len(opts.Defaults) > 0 {
		if err := k.Load(confmap.Provider(opts.Defaults, "."), nil); err != nil {
			return fmt.Errorf("load defaults: %w", err)
		}
	}
	if opts.YAMLFile != "" {
		if err := k.Load(file.Provider(opts.YAMLFile), yaml.Parser()); err != nil {
			return fmt.Errorf("load YAML %q: %w", opts.YAMLFile, err)
		}
	}
	if opts.EnvPrefix != "" {
		provider := env.Provider(opts.EnvPrefix, ".", func(key string) string {
			key = strings.TrimPrefix(key, opts.EnvPrefix)
			return strings.ToLower(strings.ReplaceAll(key, "__", "."))
		})
		if err := k.Load(provider, nil); err != nil {
			return fmt.Errorf("load environment: %w", err)
		}
	}
	if len(opts.Overrides) > 0 {
		if err := k.Load(confmap.Provider(opts.Overrides, "."), nil); err != nil {
			return fmt.Errorf("load overrides: %w", err)
		}
	}
	if err := k.Unmarshal("", target); err != nil {
		return fmt.Errorf("decode configuration: %s", redactConfigError(err.Error(), k.All()))
	}
	validate := validator.New(validator.WithRequiredStructEnabled())
	if err := validate.Struct(target); err != nil {
		return fmt.Errorf("validate configuration: %s", redactConfigError(err.Error(), k.All()))
	}
	return nil
}

func redactConfigError(message string, values map[string]any) string {
	for key, value := range values {
		if !isSensitiveKey(key) {
			continue
		}
		var secret string
		switch typed := value.(type) {
		case string:
			secret = typed
		case []byte:
			secret = string(typed)
		}
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	return message
}

func isSensitiveKey(key string) bool {
	for _, segment := range strings.Split(strings.ToLower(key), ".") {
		segment = strings.ReplaceAll(segment, "-", "_")
		if segment == "authorization" || segment == "api_key" || segment == "private_key" ||
			strings.Contains(segment, "password") || strings.Contains(segment, "secret") ||
			segment == "token" || strings.HasSuffix(segment, "_token") {
			return true
		}
	}
	return false
}
