package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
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
	if _, ok := value.(error); ok {
		if _, marshalsJSON := value.(json.Marshaler); !marshalsJSON {
			return value
		}
	}
	if logValuer, ok := value.(slog.LogValuer); ok {
		return sanitizeLogValue(logValuer.LogValue(), redacted, depth)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "[UNSUPPORTED]"
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var normalized any
	if err := decoder.Decode(&normalized); err != nil {
		return "[UNSUPPORTED]"
	}
	return sanitizeJSONValue(normalized, redacted, depth)
}

func sanitizeJSONValue(value any, redacted map[string]struct{}, depth int) any {
	if depth >= 32 {
		return "[MAX_DEPTH]"
	}
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			if isRedactedKey(key, redacted) {
				result[key] = "[REDACTED]"
				continue
			}
			result[key] = sanitizeJSONValue(item, redacted, depth+1)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = sanitizeJSONValue(item, redacted, depth+1)
		}
		return result
	}
	return value
}

func sanitizeLogValue(value slog.Value, redacted map[string]struct{}, depth int) any {
	value = value.Resolve()
	if value.Kind() != slog.KindGroup {
		if value.Kind() == slog.KindAny {
			return sanitizeNestedValue(value.Any(), redacted, depth+1)
		}
		return value.Any()
	}
	group := value.Group()
	result := make(map[string]any, len(group))
	for _, attr := range group {
		if isRedactedKey(attr.Key, redacted) {
			result[attr.Key] = "[REDACTED]"
			continue
		}
		if attr.Value.Kind() == slog.KindAny {
			result[attr.Key] = sanitizeNestedValue(attr.Value.Any(), redacted, depth+1)
			continue
		}
		result[attr.Key] = attr.Value.Any()
	}
	return result
}
