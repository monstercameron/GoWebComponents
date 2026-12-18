//go:build !js || !wasm

package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type memorySlogHandler struct {
	mu      sync.Mutex
	records []slog.Record
	attrs   []slog.Attr
	groups  []string
	min     slog.Level
}

func (m *memorySlogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= m.min
}

func (m *memorySlogHandler) Handle(_ context.Context, rec slog.Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, rec.Clone())
	return nil
}

func (m *memorySlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return m
}

func (m *memorySlogHandler) WithGroup(name string) slog.Handler {
	return m
}

func TestNewSlogHandlerNormalizationRedactionAndContext(t *testing.T) {
	prevPolicy := CurrentTelemetryRedaction()
	ConfigureTelemetryRedaction(RedactionPolicy{Fields: []string{"password", "token"}})
	t.Cleanup(func() { ConfigureTelemetryRedaction(prevPolicy) })

	var buf bytes.Buffer
	handler := NewSlogHandler(
		" auth-service ",
		WithSlogWriter(&buf),
		WithSlogLevel(slog.LevelDebug),
	)
	logger := slog.New(handler).WithGroup("http").With(
		slog.String("token", "hdr-secret"),
		slog.String("method", "POST"),
	)

	ctx := StoreCorrelationID(context.Background(), "corr-123")
	ctx = StoreTraceContext(ctx, TraceContext{
		TraceID:    "0123456789abcdef0123456789abcdef",
		SpanID:     "0123456789abcdef",
		Flags:      "01",
		TraceState: "vendor=1",
	})

	type credentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	logger.InfoContext(
		ctx,
		"failed Bearer secret-bearer-123 dial postgres://admin:s3cret@db.internal:5432/app?api_key=key123 jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1MSJ9.sig_xyz",
		slog.Any("creds", credentials{Username: "alice", Password: "hunter2"}),
		slog.Any("err", errors.New("bad token=raw-inline-token")),
		slog.Duration("elapsed", 25*time.Millisecond),
	)

	records := decodeOutputRecords(t, buf.String())
	if len(records) != 1 {
		t.Fatalf("expected 1 JSON record, got %d (%s)", len(records), buf.String())
	}
	rec := records[0]

	if rec["scope"] != "auth-service" {
		t.Fatalf("scope = %#v, want auth-service", rec["scope"])
	}
	if rec["correlation_id"] != "corr-123" {
		t.Fatalf("correlation_id = %#v, want corr-123", rec["correlation_id"])
	}
	if rec["trace_id"] != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("trace_id = %#v", rec["trace_id"])
	}
	if rec["span_id"] != "0123456789abcdef" {
		t.Fatalf("span_id = %#v", rec["span_id"])
	}
	if rec["tracestate"] != "vendor=1" {
		t.Fatalf("tracestate = %#v", rec["tracestate"])
	}

	msg, _ := rec["message"].(string)
	for _, leaked := range []string{"secret-bearer-123", "s3cret", "key123", "sig_xyz"} {
		if strings.Contains(msg, leaked) {
			t.Fatalf("message leaked %q: %s", leaked, msg)
		}
	}
	if !strings.Contains(msg, "Bearer "+redactedInteractionValue) {
		t.Fatalf("expected Bearer redaction in message, got %q", msg)
	}

	attrs := rec["attributes"].(map[string]any)
	httpGroup := attrs["http"].(map[string]any)
	if httpGroup["token"] != redactedInteractionValue {
		t.Fatalf("http.token = %#v, want %q", httpGroup["token"], redactedInteractionValue)
	}
	if httpGroup["method"] != "POST" {
		t.Fatalf("http.method = %#v, want POST", httpGroup["method"])
	}
	creds := httpGroup["creds"].(map[string]any)
	if creds["password"] != redactedInteractionValue || creds["username"] != "alice" {
		t.Fatalf("unexpected creds redaction: %#v", creds)
	}
	errVal, _ := httpGroup["err"].(string)
	if strings.Contains(errVal, "raw-inline-token") {
		t.Fatalf("error attribute leaked inline token: %q", errVal)
	}
	if httpGroup["elapsed"] != "25ms" {
		t.Fatalf("elapsed = %#v, want 25ms", httpGroup["elapsed"])
	}
}

type testLogValuer struct {
	Secret string `json:"secret"`
	Label  string `json:"label"`
}

func (v testLogValuer) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("secret", v.Secret),
		slog.String("label", v.Label),
	)
}

func TestNewSlogHandlerWithSinkAndLevelFiltering(t *testing.T) {
	prevPolicy := CurrentTelemetryRedaction()
	ConfigureTelemetryRedaction(RedactionPolicy{Fields: []string{"secret"}})
	t.Cleanup(func() { ConfigureTelemetryRedaction(prevPolicy) })

	var downstreamBuf bytes.Buffer
	downstream := slog.NewJSONHandler(&downstreamBuf, &slog.HandlerOptions{Level: slog.LevelWarn})
	handler := NewSlogHandler("worker", WithSlogSink(downstream), WithSlogLevel(slog.LevelInfo))

	logger := slog.New(handler)
	logger.Info("ignored by downstream level")
	logger.Warn("kept", slog.Any("payload", testLogValuer{Secret: "top-secret", Label: "ok"}))

	lines := strings.Split(strings.TrimSpace(downstreamBuf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 line forwarded to downstream sink, got %d: %s", len(lines), downstreamBuf.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &decoded); err != nil {
		t.Fatalf("unmarshal downstream record: %v", err)
	}
	if decoded["scope"] != "worker" {
		t.Fatalf("downstream scope = %#v, want worker", decoded["scope"])
	}
	payload := decoded["payload"].(map[string]any)
	if payload["secret"] != redactedInteractionValue || payload["label"] != "ok" {
		t.Fatalf("unexpected downstream payload: %#v", payload)
	}
}

func TestSetSinksAndResetSinksFanOut(t *testing.T) {
	prevPolicy := CurrentTelemetryRedaction()
	ConfigureTelemetryRedaction(RedactionPolicy{Fields: []string{"token"}})
	t.Cleanup(func() { ConfigureTelemetryRedaction(prevPolicy) })
	t.Cleanup(ResetSinks)

	var jsonBuf bytes.Buffer
	jsonSink := NewSlogHandler("fallback", WithSlogWriter(&jsonBuf), WithSlogLevel(slog.LevelDebug))
	memSink := &memorySlogHandler{min: slog.LevelDebug}

	SetSinks(nil, jsonSink, memSink)

	ctx := StoreCorrelationID(context.Background(), "corr-fanout")
	NewContext(ctx, "router").Warn("redirect", "token", "tok-999", "path", "/home")

	records := decodeOutputRecords(t, jsonBuf.String())
	if len(records) != 1 {
		t.Fatalf("expected 1 record in jsonSink, got %d", len(records))
	}
	if records[0]["scope"] != "router" || records[0]["correlation_id"] != "corr-fanout" {
		t.Fatalf("unexpected jsonSink record: %#v", records[0])
	}
	if _, duplicated := records[0]["field_correlation_id"]; duplicated {
		t.Fatalf("expected no duplicate field_correlation_id, got %#v", records[0])
	}
	attrs := records[0]["attributes"].(map[string]any)
	if attrs["token"] != redactedInteractionValue || attrs["path"] != "/home" {
		t.Fatalf("unexpected jsonSink attrs: %#v", attrs)
	}

	memSink.mu.Lock()
	memCount := len(memSink.records)
	memSink.mu.Unlock()
	if memCount != 1 {
		t.Fatalf("expected 1 record in memSink, got %d", memCount)
	}

	ResetSinks()
	stdoutOut := captureStdout(t, func() {
		New("stdout-scope").Info("back to default")
	})
	stdoutRecords := decodeOutputRecords(t, stdoutOut)
	if len(stdoutRecords) != 1 || stdoutRecords[0]["scope"] != "stdout-scope" {
		t.Fatalf("expected default stdout output after ResetSinks, got %q", stdoutOut)
	}
}

func TestEnableInlineSecretRedaction(t *testing.T) {
	prev := IsInlineSecretRedactionEnabled()
	t.Cleanup(func() { EnableInlineSecretRedaction(prev) })

	EnableInlineSecretRedaction(false)
	outOff := captureStdout(t, func() {
		New("auth").Info("url:https://user:pw@example.com/cb?token=abc")
	})
	recordsOff := decodeOutputRecords(t, outOff)
	if recordsOff[0]["message"] != "url:https://user:pw@example.com/cb?token=abc" {
		t.Fatalf("expected verbatim message when disabled, got %#v", recordsOff[0]["message"])
	}

	EnableInlineSecretRedaction(true)
	outOn := captureStdout(t, func() {
		New("auth").Info(
			"url:https://user:pw@example.com/cb?token=abc Authorization: Bearer my-secret-jwt Cookie: sid=xyz123",
			"detail", "postgres://dbuser:dbpass@localhost:5432/prod",
			"safe", "user logged in count=42",
		)
	})
	recordsOn := decodeOutputRecords(t, outOn)
	msg := recordsOn[0]["message"].(string)
	for _, secret := range []string{"user:pw", "token=abc", "my-secret-jwt", "sid=xyz123"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("message leaked %q: %s", secret, msg)
		}
	}
	attrs := recordsOn[0]["attributes"].(map[string]any)
	detail := attrs["detail"].(string)
	if strings.Contains(detail, "dbpass") {
		t.Fatalf("detail attribute leaked DSN password: %s", detail)
	}
	if attrs["safe"] != "user logged in count=42" {
		t.Fatalf("safe string altered unexpectedly: %#v", attrs["safe"])
	}
}
