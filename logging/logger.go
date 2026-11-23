package logging

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

type Format string

const (
	FormatJSON Format = "json"
	FormatText Format = "text"
)

type Options struct {
	Format     Format
	Level      slog.Leveler
	AddSource  bool
	RedactKeys []string
}

var defaultRedactKeys = []string{"authorization", "password", "secret", "token", "refresh_token"}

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
			if _, ok := redacted[strings.ToLower(attr.Key)]; ok {
				return slog.String(attr.Key, "[REDACTED]")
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
