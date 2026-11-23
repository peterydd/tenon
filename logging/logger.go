package logging

import (
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"time"
)

// Format selects the structured log encoding.
type Format string

const (
	// FormatJSON emits one JSON object per log record.
	FormatJSON Format = "json"
	// FormatText emits slog's key-value text representation.
	FormatText Format = "text"
)

// Options controls logger encoding, severity, source reporting, and redaction.
type Options struct {
	// Format selects JSON or text output and defaults to JSON.
	Format Format
	// Level sets the minimum enabled severity and defaults to Info.
	Level slog.Leveler
	// AddSource includes source file information when true.
	AddSource bool
	// RedactKeys extends the default case-insensitive sensitive key set.
	RedactKeys []string
}

var defaultRedactKeys = []string{"authorization", "password", "secret", "token", "refresh_token"}

// New constructs an independent slog logger that redacts sensitive attributes.
func New(writer io.Writer, opts Options) (*slog.Logger, error) {
	if writer == nil {
		return nil, fmt.Errorf("log writer must not be nil")
	}
	if opts.Format == "" {
		opts.Format = FormatJSON
	}

	keys := append(append([]string{}, defaultRedactKeys...), opts.RedactKeys...)
	redacted := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		redacted[strings.ToLower(key)] = struct{}{}
	}
	handlerOptions := &slog.HandlerOptions{
		Level:     opts.Level,
		AddSource: opts.AddSource,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if isRedactedKey(attr.Key, redacted) {
				return slog.String(attr.Key, "[REDACTED]")
			}
			if attr.Value.Kind() == slog.KindAny {
				return slog.Any(attr.Key, sanitizeNestedValue(attr.Value.Any(), redacted, 0))
			}
			return attr
		},
	}

	var handler slog.Handler
	switch opts.Format {
	case FormatJSON:
		handler = slog.NewJSONHandler(writer, handlerOptions)
	case FormatText:
		handler = slog.NewTextHandler(writer, handlerOptions)
	default:
		return nil, fmt.Errorf("unsupported log format %q", opts.Format)
	}
	return slog.New(handler), nil
}

func isRedactedKey(key string, redacted map[string]struct{}) bool {
	_, ok := redacted[strings.ToLower(key)]
	return ok
}

func sanitizeNestedValue(value any, redacted map[string]struct{}, depth int) any {
	if value == nil {
		return nil
	}
	if depth >= 32 {
		return "[MAX_DEPTH]"
	}
	return sanitizeReflectValue(reflect.ValueOf(value), redacted, depth)
}

func sanitizeReflectValue(value reflect.Value, redacted map[string]struct{}, depth int) any {
	if !value.IsValid() {
		return nil
	}
	if depth >= 32 {
		return "[MAX_DEPTH]"
	}

	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if value.IsNil() {
			return nil
		}
		return sanitizeReflectValue(value.Elem(), redacted, depth+1)
	case reflect.Map:
		if value.Type().Key().Kind() != reflect.String {
			return value.Interface()
		}
		result := make(map[string]any, value.Len())
		iterator := value.MapRange()
		for iterator.Next() {
			key := iterator.Key().String()
			if isRedactedKey(key, redacted) {
				result[key] = "[REDACTED]"
				continue
			}
			result[key] = sanitizeReflectValue(iterator.Value(), redacted, depth+1)
		}
		return result
	case reflect.Slice, reflect.Array:
		result := make([]any, value.Len())
		for index := 0; index < value.Len(); index++ {
			result[index] = sanitizeReflectValue(value.Index(index), redacted, depth+1)
		}
		return result
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			return value.Interface()
		}
		result := make(map[string]any)
		typeInfo := value.Type()
		for index := 0; index < value.NumField(); index++ {
			fieldInfo := typeInfo.Field(index)
			if !fieldInfo.IsExported() {
				continue
			}
			name := fieldInfo.Name
			if tag, ok := fieldInfo.Tag.Lookup("json"); ok {
				tagName := strings.Split(tag, ",")[0]
				if tagName == "-" {
					continue
				}
				if tagName != "" {
					name = tagName
				}
			}
			if isRedactedKey(name, redacted) {
				result[name] = "[REDACTED]"
				continue
			}
			result[name] = sanitizeReflectValue(value.Field(index), redacted, depth+1)
		}
		if len(result) > 0 {
			return result
		}
	}
	if value.CanInterface() {
		return value.Interface()
	}
	return nil
}
