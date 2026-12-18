package logging

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	sinkMu     sync.RWMutex
	activeSink slog.Handler
)

// SetSinks configures the process-wide slog handlers used by logging.Log,
// logging.LogContext, and Logger methods. When more than one non-nil handler is
// supplied, they are combined with slog.NewMultiHandler. Passing zero non-nil
// handlers restores the default logging backend behavior.
func SetSinks(handlers ...slog.Handler) {
	filtered := make([]slog.Handler, 0, len(handlers))
	for _, handler := range handlers {
		if handler != nil {
			filtered = append(filtered, handler)
		}
	}

	var combined slog.Handler
	switch len(filtered) {
	case 0:
		combined = nil
	case 1:
		combined = filtered[0]
	default:
		combined = slog.NewMultiHandler(filtered...)
	}

	sinkMu.Lock()
	activeSink = combined
	sinkMu.Unlock()
}

// ResetSinks clears any handlers installed via SetSinks and restores the
// default structured logging output behavior.
func ResetSinks() {
	sinkMu.Lock()
	activeSink = nil
	sinkMu.Unlock()
}

func currentActiveSink() slog.Handler {
	sinkMu.RLock()
	sink := activeSink
	sinkMu.RUnlock()
	return sink
}

// SlogHandlerOption configures a slog.Handler created by NewSlogHandler.
type SlogHandlerOption func(*slogHandlerConfig)

type slogHandlerConfig struct {
	level       slog.Leveler
	writer      io.Writer
	sink        slog.Handler
	scrubInline bool
}

// WithSlogLevel sets the minimum log level accepted by the handler.
func WithSlogLevel(level slog.Leveler) SlogHandlerOption {
	return func(cfg *slogHandlerConfig) {
		if level != nil {
			cfg.level = level
		}
	}
}

// WithSlogWriter writes JSON-encoded structured records to writer.
func WithSlogWriter(writer io.Writer) SlogHandlerOption {
	return func(cfg *slogHandlerConfig) {
		cfg.writer = writer
	}
}

// WithSlogSink forwards normalized, redacted, and context-enriched records to
// a downstream slog.Handler instead of serializing JSON directly.
func WithSlogSink(sink slog.Handler) SlogHandlerOption {
	return func(cfg *slogHandlerConfig) {
		cfg.sink = sink
	}
}

// WithSlogInlineSecretRedaction controls pattern-based secret scrubbing for
// message text and string attribute values on the handler. Enabled by default.
func WithSlogInlineSecretRedaction(enabled bool) SlogHandlerOption {
	return func(cfg *slogHandlerConfig) {
		cfg.scrubInline = enabled
	}
}

type scopedSlogAttr struct {
	groups []string
	attr   slog.Attr
}

type slogHandler struct {
	scope       string
	level       slog.Leveler
	writer      io.Writer
	sink        slog.Handler
	scrubInline bool
	mu          *sync.Mutex
	groups      []string
	preAttrs    []scopedSlogAttr
}

// NewSlogHandler returns a first-class slog.Handler adapter that applies
// logging normalization, telemetryredaction, inline secret scrubbing, and
// context correlation/trace metadata enrichment.
func NewSlogHandler(scope string, opts ...SlogHandlerOption) slog.Handler {
	cfg := slogHandlerConfig{
		level:       slog.LevelInfo,
		scrubInline: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.level == nil {
		cfg.level = slog.LevelInfo
	}
	return &slogHandler{
		scope:       strings.TrimSpace(scope),
		level:       cfg.level,
		writer:      cfg.writer,
		sink:        cfg.sink,
		scrubInline: cfg.scrubInline,
		mu:          &sync.Mutex{},
	}
}

// Enabled reports whether the handler handles records at the given level.
func (h *slogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if level < h.level.Level() {
		return false
	}
	if h.sink != nil {
		return h.sink.Enabled(ctx, level)
	}
	return true
}

// WithAttrs returns a new handler with attrs appended under the current group path.
func (h *slogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if h == nil || len(attrs) == 0 {
		return h
	}
	next := h.clone()
	groupSnapshot := slices.Clone(h.groups)
	for _, attr := range attrs {
		next.preAttrs = append(next.preAttrs, scopedSlogAttr{
			groups: groupSnapshot,
			attr:   attr,
		})
	}
	return next
}

// WithGroup returns a new handler with name appended to the active group path.
func (h *slogHandler) WithGroup(name string) slog.Handler {
	trimmed := strings.TrimSpace(name)
	if h == nil || trimmed == "" {
		return h
	}
	next := h.clone()
	next.groups = append(next.groups, trimmed)
	return next
}

// Handle normalizes, redacts, enriches, and emits one slog.Record.
func (h *slogHandler) Handle(ctx context.Context, rec slog.Record) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	rawFields := make(map[string]any)
	for _, item := range h.preAttrs {
		insertSlogAttr(rawFields, item.groups, item.attr)
	}
	rec.Attrs(func(attr slog.Attr) bool {
		insertSlogAttr(rawFields, h.groups, attr)
		return true
	})

	effectiveScope := h.scope
	if incomingScope, hasScope := rawFields["scope"].(string); hasScope && strings.TrimSpace(incomingScope) != "" {
		effectiveScope = strings.TrimSpace(incomingScope)
		delete(rawFields, "scope")
	}

	contextDetails := resolveLogContextDetails(ctx)
	stripRedundantContextFields(rawFields, contextDetails)

	levelName := slogLevelToString(rec.Level)
	if h.sink != nil {
		attributes := buildLogAttributesWithOptions(rawFields, h.scrubInline)
		message := strings.TrimSpace(rec.Message)
		if h.scrubInline {
			message = scrubInlineSecrets(message)
		}
		outRec := slog.NewRecord(rec.Time, rec.Level, message, rec.PC)
		appendContextAttrs(&outRec, effectiveScope, contextDetails)
		if len(attributes) > 0 {
			outRec.AddAttrs(mapToSlogAttrs(attributes)...)
		}
		return h.sink.Handle(ctx, outRec)
	}

	record := buildLogRecordWithOptions(ctx, levelName, effectiveScope, rec.Message, rawFields, rec.Time, h.scrubInline)
	if h.writer != nil {
		encoded, err := json.Marshal(record)
		if err != nil {
			return err
		}
		line := append(encoded, '\n')
		h.mu.Lock()
		_, writeErr := h.writer.Write(line)
		h.mu.Unlock()
		return writeErr
	}

	scrubbedMsg, _ := record["message"].(string)
	h.mu.Lock()
	emitDefaultStructuredRecord(record, levelName, scrubbedMsg)
	h.mu.Unlock()
	return nil
}

func (h *slogHandler) clone() *slogHandler {
	return &slogHandler{
		scope:       h.scope,
		level:       h.level,
		writer:      h.writer,
		sink:        h.sink,
		scrubInline: h.scrubInline,
		mu:          h.mu,
		groups:      slices.Clone(h.groups),
		preAttrs:    slices.Clone(h.preAttrs),
	}
}

func insertSlogAttr(target map[string]any, groups []string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	dest := ensureGroupMap(target, groups)
	key := strings.TrimSpace(attr.Key)
	if attr.Value.Kind() == slog.KindGroup {
		groupAttrs := attr.Value.Group()
		if key == "" {
			for _, child := range groupAttrs {
				insertSlogAttr(dest, nil, child)
			}
			return
		}
		childMap := ensureGroupMap(dest, []string{key})
		for _, child := range groupAttrs {
			insertSlogAttr(childMap, nil, child)
		}
		return
	}
	if key == "" {
		return
	}
	dest[key] = buildSlogValue(attr.Value)
}

func ensureGroupMap(root map[string]any, groups []string) map[string]any {
	current := root
	for _, group := range groups {
		name := strings.TrimSpace(group)
		if name == "" {
			continue
		}
		existing, ok := current[name].(map[string]any)
		if !ok {
			existing = make(map[string]any)
			current[name] = existing
		}
		current = existing
	}
	return current
}

func stripRedundantContextFields(rawFields map[string]any, details logContextDetails) {
	if details.correlationID != "" {
		if value, ok := rawFields["correlation_id"].(string); ok && strings.TrimSpace(value) == details.correlationID {
			delete(rawFields, "correlation_id")
		}
	}
	if traceID := strings.TrimSpace(details.traceContext.TraceID); traceID != "" {
		if value, ok := rawFields["trace_id"].(string); ok && strings.TrimSpace(value) == traceID {
			delete(rawFields, "trace_id")
		}
	}
	if spanID := strings.TrimSpace(details.traceContext.SpanID); spanID != "" {
		if value, ok := rawFields["span_id"].(string); ok && strings.TrimSpace(value) == spanID {
			delete(rawFields, "span_id")
		}
	}
	if traceparent := details.traceContext.Traceparent(); traceparent != "" {
		if value, ok := rawFields["traceparent"].(string); ok && strings.TrimSpace(value) == traceparent {
			delete(rawFields, "traceparent")
		}
	}
	if tracestate := strings.TrimSpace(details.traceContext.TraceState); tracestate != "" {
		if value, ok := rawFields["tracestate"].(string); ok && strings.TrimSpace(value) == tracestate {
			delete(rawFields, "tracestate")
		}
	}
}

func appendContextAttrs(rec *slog.Record, scope string, details logContextDetails) {
	if trimmed := strings.TrimSpace(scope); trimmed != "" {
		rec.AddAttrs(slog.String("scope", trimmed))
	}
	if details.correlationID != "" {
		rec.AddAttrs(slog.String("correlation_id", details.correlationID))
	}
	if traceID := strings.TrimSpace(details.traceContext.TraceID); traceID != "" {
		rec.AddAttrs(slog.String("trace_id", traceID))
	}
	if spanID := strings.TrimSpace(details.traceContext.SpanID); spanID != "" {
		rec.AddAttrs(slog.String("span_id", spanID))
	}
	if traceparent := details.traceContext.Traceparent(); traceparent != "" {
		rec.AddAttrs(slog.String("traceparent", traceparent))
	}
	if tracestate := strings.TrimSpace(details.traceContext.TraceState); tracestate != "" {
		rec.AddAttrs(slog.String("tracestate", tracestate))
	}
}

func mapToSlogAttrs(fields map[string]any) []slog.Attr {
	if len(fields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	attrs := make([]slog.Attr, 0, len(keys))
	for _, k := range keys {
		v := fields[k]
		if nested, ok := v.(map[string]any); ok {
			nestedAttrs := mapToSlogAttrs(nested)
			anyAttrs := make([]any, len(nestedAttrs))
			for i, a := range nestedAttrs {
				anyAttrs[i] = a
			}
			attrs = append(attrs, slog.Group(k, anyAttrs...))
			continue
		}
		attrs = append(attrs, slog.Any(k, v))
	}
	return attrs
}

func slogLevelToString(level slog.Level) string {
	switch {
	case level < slog.LevelDebug:
		return "trace"
	case level < slog.LevelInfo:
		return "debug"
	case level < slog.LevelWarn:
		return "info"
	case level < slog.LevelError:
		return "warn"
	default:
		return "error"
	}
}

func stringToSlogLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace":
		return slog.LevelDebug - 4
	case "debug":
		return slog.LevelDebug
	case "", "info", "log":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func emitToActiveSink(ctx context.Context, logLevel, logScope, logMessage string, logFields map[string]any) bool {
	sink := currentActiveSink()
	if sink == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	level := stringToSlogLevel(logLevel)
	if !sink.Enabled(ctx, level) {
		return true
	}

	scrubInline := IsInlineSecretRedactionEnabled()
	message := strings.TrimSpace(logMessage)
	if scrubInline {
		message = scrubInlineSecrets(message)
	}
	attributes := buildLogAttributesWithOptions(logFields, scrubInline)
	contextDetails := resolveLogContextDetails(ctx)

	rec := slog.NewRecord(time.Now().UTC(), level, message, 0)
	appendContextAttrs(&rec, logScope, contextDetails)
	if len(attributes) > 0 {
		rec.AddAttrs(mapToSlogAttrs(attributes)...)
	}
	_ = sink.Handle(ctx, rec)
	return true
}
