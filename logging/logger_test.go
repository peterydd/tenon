package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/peterydd/tenon/logging"
)

type customPayload struct{}

func (customPayload) MarshalJSON() ([]byte, error) {
	return []byte(`{"password":"custom-private","visible":"ok"}`), nil
}

type marshalingError struct{}

func (marshalingError) Error() string { return "safe error" }

func (marshalingError) MarshalJSON() ([]byte, error) {
	return []byte(`{"password":"error-private","message":"safe error"}`), nil
}

func decodeLine(t *testing.T, buffer *bytes.Buffer) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(buffer.Bytes(), &got); err != nil {
		t.Fatalf("decode log: %v; output=%q", err, buffer.String())
	}
	return got
}

func TestFromContextAddsCorrelationFields(t *testing.T) {
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ctx = logging.WithRequestID(ctx, "req-1")
	ctx = logging.WithTraceID(ctx, "trace-1")
	ctx = logging.WithUserID(ctx, "user-1")
	logging.FromContext(ctx, logger).Info("handled")
	got := decodeLine(t, &output)
	for key, want := range map[string]string{"request_id": "req-1", "trace_id": "trace-1", "user_id": "user-1"} {
		if got[key] != want {
			t.Fatalf("%s = %v, want %q", key, got[key], want)
		}
	}
}

func TestNewRedactsDefaultSensitiveKeysCaseInsensitively(t *testing.T) {
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("login", slog.String("Authorization", "Bearer private"), slog.String("password", "private"))
	got := decodeLine(t, &output)
	if got["Authorization"] != "[REDACTED]" || got["password"] != "[REDACTED]" {
		t.Fatalf("sensitive fields were not redacted: %#v", got)
	}
}

func TestNewRedactsSensitiveKeysInsideNestedValues(t *testing.T) {
	type credentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("login", slog.Any("payload", map[string]any{
		"password": "map-private",
		"profile":  credentials{Username: "peter", Password: "struct-private"},
	}))
	got := decodeLine(t, &output)
	payload, ok := got["payload"].(map[string]any)
	if !ok {
		t.Fatalf("payload = %#v", got["payload"])
	}
	if payload["password"] != "[REDACTED]" {
		t.Fatalf("nested map password = %v", payload["password"])
	}
	profile, ok := payload["profile"].(map[string]any)
	if !ok {
		t.Fatalf("profile = %#v", payload["profile"])
	}
	if profile["password"] != "[REDACTED]" || profile["username"] != "peter" {
		t.Fatalf("nested struct = %#v", profile)
	}
}

func TestNewPreservesStandardAnySemanticsWhileRedacting(t *testing.T) {
	type credentials struct {
		Password string `json:"password"`
	}
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("values",
		slog.Any("error", errors.New("boom")),
		slog.Any("bytes", []byte{1, 2, 3}),
		slog.Any("indexed", map[int]credentials{7: {Password: "indexed-private"}}),
		slog.Any("custom", customPayload{}),
	)
	got := decodeLine(t, &output)
	if got["error"] != "boom" {
		t.Fatalf("error = %#v, want boom", got["error"])
	}
	if got["bytes"] != "AQID" {
		t.Fatalf("bytes = %#v, want base64 string", got["bytes"])
	}
	indexed := got["indexed"].(map[string]any)
	entry := indexed["7"].(map[string]any)
	if entry["password"] != "[REDACTED]" {
		t.Fatalf("indexed map = %#v", indexed)
	}
	custom := got["custom"].(map[string]any)
	if custom["password"] != "[REDACTED]" || custom["visible"] != "ok" {
		t.Fatalf("custom marshaler = %#v", custom)
	}
}

func TestNewRedactsErrorsWithCustomJSON(t *testing.T) {
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("failure", slog.Any("error", marshalingError{}))
	got := decodeLine(t, &output)
	errorValue, ok := got["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %#v", got["error"])
	}
	if errorValue["password"] != "[REDACTED]" || errorValue["message"] != "safe error" {
		t.Fatalf("error = %#v", errorValue)
	}
}

func TestNewRejectsUnknownFormat(t *testing.T) {
	if _, err := logging.New(&bytes.Buffer{}, logging.Options{Format: "xml"}); err == nil {
		t.Fatal("New() error = nil")
	}
}
