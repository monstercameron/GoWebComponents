package logging

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"
)

type logContextDetails struct {
	correlationID string
	traceContext  TraceContext
}

type logLevelDetails struct {
	canonicalLevel string
	severityText   string
	severityNumber int
	consoleMethod  string
}

var reservedRecordKeys = map[string]struct{}{
	"attributes":      {},
	"correlation_id":  {},
	"level":           {},
	"message":         {},
	"scope":           {},
	"severity_number": {},
	"severity_text":   {},
	"span_id":         {},
	"timestamp":       {},
	"trace_id":        {},
	"traceparent":     {},
	"tracestate":      {},
}

// buildLogFields normalizes logger arguments into one structured field map.
func buildLogFields(parseLogArgs []any) map[string]any {
	var parseFields map[string]any
	for parseIndex := 0; parseIndex < len(parseLogArgs); parseIndex++ {
		parseArg := parseLogArgs[parseIndex]
		if parseArg == nil {
			continue
		}

		switch parseTyped := parseArg.(type) {
		case map[string]any:
			for parseFieldKey, parseFieldValue := range parseTyped {
				parseFields = storeLogFieldValue(parseFields, parseFieldKey, parseFieldValue)
			}
			continue
		case map[string]string:
			for parseFieldKey, parseFieldValue := range parseTyped {
				parseFields = storeLogFieldValue(parseFields, parseFieldKey, parseFieldValue)
			}
			continue
		case slog.Attr:
			parseFields = buildLogAttrFields(parseFields, parseTyped)
			continue
		case []slog.Attr:
			for _, parseAttr := range parseTyped {
				parseFields = buildLogAttrFields(parseFields, parseAttr)
			}
			continue
		case string:
			parseFieldKey := strings.TrimSpace(parseTyped)
			if parseFieldKey != "" && parseIndex+1 < len(parseLogArgs) {
				parseFields = storeLogFieldValue(parseFields, parseFieldKey, parseLogArgs[parseIndex+1])
				parseIndex++
				continue
			}
		case error:
			// Through normalizeLogValue (not parseTyped.Error()) so a typed-nil error is logged as
			// null instead of panicking on its nil receiver.
			parseFields = storeLogFieldValue(parseFields, "error", parseTyped)
			continue
		}

		parseFields = storeLogFieldValue(parseFields, buildArgumentFieldKey(parseIndex), parseArg)
	}
	return parseFields
}

// buildLogAttrFields stores one slog attribute inside the structured field map.
func buildLogAttrFields(parseFields map[string]any, parseAttr slog.Attr) map[string]any {
	parseFieldKey := strings.TrimSpace(parseAttr.Key)
	if parseFieldKey == "" {
		return parseFields
	}
	return storeLogFieldValue(parseFields, parseFieldKey, buildSlogValue(parseAttr.Value))
}

// storeLogFieldValue writes one normalized field value into the structured field map.
func storeLogFieldValue(parseFields map[string]any, parseFieldKey string, parseFieldValue any) map[string]any {
	parseStoredKey := strings.TrimSpace(parseFieldKey)
	if parseStoredKey == "" {
		return parseFields
	}
	if parseFields == nil {
		parseFields = make(map[string]any)
	}
	parseFields[parseStoredKey] = normalizeLogValue(parseFieldValue)
	return parseFields
}

// buildArgumentFieldKey returns one stable key for one positional logging argument.
func buildArgumentFieldKey(parseIndex int) string {
	return fmt.Sprintf("arg_%d", parseIndex)
}

// protectLogFieldKey prevents user-supplied fields from clobbering core record keys.
func protectLogFieldKey(parseFieldKey string) string {
	parseTrimmedKey := strings.TrimSpace(parseFieldKey)
	if parseTrimmedKey == "" {
		return ""
	}
	if _, parseReserved := reservedRecordKeys[parseTrimmedKey]; parseReserved {
		return "field_" + parseTrimmedKey
	}
	return parseTrimmedKey
}

// buildLogRecord creates one structured log record enriched with context-backed metadata.
func buildLogRecord(parseCtx context.Context, parseLogLevel, parseLogScope, parseLogMessage string, parseLogFields map[string]any) map[string]any {
	return buildLogRecordWithOptions(parseCtx, parseLogLevel, parseLogScope, parseLogMessage, parseLogFields, time.Time{}, IsInlineSecretRedactionEnabled())
}

// buildLogRecordWithOptions creates one structured log record with explicit timestamp and inline-scrubbing control.
func buildLogRecordWithOptions(ctx context.Context, logLevel, logScope, logMessage string, logFields map[string]any, recordTime time.Time, scrubInline bool) map[string]any {
	levelDetails := buildLogLevelDetails(logLevel)
	contextDetails := resolveLogContextDetails(ctx)
	attributes := buildLogAttributesWithOptions(logFields, scrubInline)

	message := strings.TrimSpace(logMessage)
	if scrubInline {
		message = scrubInlineSecrets(message)
	}
	if recordTime.IsZero() {
		recordTime = time.Now()
	}

	record := map[string]any{
		"attributes":      attributes,
		"level":           levelDetails.canonicalLevel,
		"message":         message,
		"scope":           strings.TrimSpace(logScope),
		"severity_number": levelDetails.severityNumber,
		"severity_text":   levelDetails.severityText,
		"timestamp":       recordTime.UTC().Format(time.RFC3339Nano),
	}
	if contextDetails.correlationID != "" {
		record["correlation_id"] = contextDetails.correlationID
	}
	if traceID := strings.TrimSpace(contextDetails.traceContext.TraceID); traceID != "" {
		record["trace_id"] = traceID
	}
	if spanID := strings.TrimSpace(contextDetails.traceContext.SpanID); spanID != "" {
		record["span_id"] = spanID
	}
	if traceparent := contextDetails.traceContext.Traceparent(); traceparent != "" {
		record["traceparent"] = traceparent
	}
	if tracestate := strings.TrimSpace(contextDetails.traceContext.TraceState); tracestate != "" {
		record["tracestate"] = tracestate
	}
	for fieldKey, fieldValue := range attributes {
		storedKey := protectLogFieldKey(fieldKey)
		if storedKey == "" {
			continue
		}
		record[storedKey] = fieldValue
	}
	return record
}

// buildLogLevelDetails normalizes one free-form log level into record metadata.
func buildLogLevelDetails(parseLogLevel string) logLevelDetails {
	parseNormalizedLevel := strings.ToLower(strings.TrimSpace(parseLogLevel))
	switch parseNormalizedLevel {
	case "trace":
		return logLevelDetails{canonicalLevel: "trace", severityText: "TRACE", severityNumber: 1, consoleMethod: "trace"}
	case "debug":
		return logLevelDetails{canonicalLevel: "debug", severityText: "DEBUG", severityNumber: 5, consoleMethod: "debug"}
	case "", "info", "log":
		return logLevelDetails{canonicalLevel: "info", severityText: "INFO", severityNumber: 9, consoleMethod: "info"}
	case "warn", "warning":
		return logLevelDetails{canonicalLevel: "warn", severityText: "WARN", severityNumber: 13, consoleMethod: "warn"}
	case "error":
		return logLevelDetails{canonicalLevel: "error", severityText: "ERROR", severityNumber: 17, consoleMethod: "error"}
	default:
		return logLevelDetails{
			canonicalLevel: parseNormalizedLevel,
			severityText:   strings.ToUpper(parseNormalizedLevel),
			severityNumber: 9,
			consoleMethod:  "log",
		}
	}
}

// resolveLogContextDetails merges logging-owned and framework-provided context metadata.
func resolveLogContextDetails(parseCtx context.Context) logContextDetails {
	if parseCtx == nil {
		return logContextDetails{}
	}

	parseDetails := logContextDetails{
		correlationID: GetCorrelationID(parseCtx),
	}
	if parseTraceContext, parseOk := GetTraceContext(parseCtx); parseOk {
		parseDetails.traceContext = parseTraceContext
	}

	parseExternalDetails := resolveExternalContextDetails(parseCtx)
	if parseDetails.correlationID == "" {
		parseDetails.correlationID = parseExternalDetails.correlationID
	}
	parseDetails.traceContext = buildMergedTraceContext(parseDetails.traceContext, parseExternalDetails.traceContext)
	if parseDetails.correlationID == "" {
		parseDetails.correlationID = strings.TrimSpace(parseDetails.traceContext.TraceID)
	}
	return parseDetails
}

// buildMergedTraceContext fills missing trace fields from one fallback context.
func buildMergedTraceContext(parseTraceContext TraceContext, parseFallback TraceContext) TraceContext {
	if strings.TrimSpace(parseTraceContext.TraceID) == "" {
		parseTraceContext.TraceID = strings.TrimSpace(parseFallback.TraceID)
	}
	if strings.TrimSpace(parseTraceContext.ParentSpanID) == "" {
		parseTraceContext.ParentSpanID = strings.TrimSpace(parseFallback.ParentSpanID)
	}
	if strings.TrimSpace(parseTraceContext.SpanID) == "" {
		parseTraceContext.SpanID = strings.TrimSpace(parseFallback.SpanID)
	}
	if strings.TrimSpace(parseTraceContext.Flags) == "" {
		parseTraceContext.Flags = strings.TrimSpace(parseFallback.Flags)
	}
	if strings.TrimSpace(parseTraceContext.TraceState) == "" {
		parseTraceContext.TraceState = strings.TrimSpace(parseFallback.TraceState)
	}
	return parseTraceContext
}

// buildLogAttributes normalizes user-supplied logging fields into one JSON-safe attribute map.
func buildLogAttributes(parseLogFields map[string]any) map[string]any {
	return buildLogAttributesWithOptions(parseLogFields, IsInlineSecretRedactionEnabled())
}

// buildLogAttributesWithOptions normalizes and redacts logging fields with optional inline secret scrubbing.
func buildLogAttributesWithOptions(logFields map[string]any, scrubInline bool) map[string]any {
	attributes := make(map[string]any, len(logFields))
	for fieldKey, fieldValue := range logFields {
		storedKey := strings.TrimSpace(fieldKey)
		if storedKey == "" {
			continue
		}
		normalized := normalizeLogValue(fieldValue)
		redacted, keep := RedactTelemetryField("log.attributes."+storedKey, storedKey, normalized)
		if !keep {
			continue
		}
		resolved := RedactTelemetryValue("log.attributes."+storedKey, redacted)
		if scrubInline {
			resolved = scrubInlineValue(resolved)
		}
		attributes[storedKey] = resolved
	}
	return attributes
}

// buildSlogValue resolves one slog value into one JSON-safe logging value.
func buildSlogValue(parseValue slog.Value) any {
	parseResolvedValue := parseValue.Resolve()
	switch parseResolvedValue.Kind() {
	case slog.KindBool:
		return parseResolvedValue.Bool()
	case slog.KindDuration:
		return parseResolvedValue.Duration().String()
	case slog.KindFloat64:
		return parseResolvedValue.Float64()
	case slog.KindInt64:
		return parseResolvedValue.Int64()
	case slog.KindString:
		return parseResolvedValue.String()
	case slog.KindTime:
		return parseResolvedValue.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindUint64:
		return parseResolvedValue.Uint64()
	case slog.KindGroup:
		parseGroupFields := make(map[string]any, len(parseResolvedValue.Group()))
		for _, parseAttr := range parseResolvedValue.Group() {
			parseFieldKey := strings.TrimSpace(parseAttr.Key)
			if parseFieldKey == "" {
				continue
			}
			parseGroupFields[parseFieldKey] = buildSlogValue(parseAttr.Value)
		}
		return parseGroupFields
	case slog.KindAny:
		return normalizeLogValue(parseResolvedValue.Any())
	default:
		return normalizeLogValue(parseResolvedValue.Any())
	}
}

// normalizeLogValue converts one arbitrary value into one JSON-safe logging value.
// maxLogValueDepth bounds the recursive normalization walk so a cyclic value
// (e.g. a struct with a parent/self pointer — now that structs are walked) cannot
// infinite-loop and crash the logger.
const maxLogValueDepth = 32

// maxDepthPlaceholder replaces any value nested deeper than maxLogValueDepth.
const maxDepthPlaceholder = "[max depth exceeded]"

func normalizeLogValue(parseValue any) any {
	return normalizeLogValueDepth(parseValue, 0)
}

func normalizeLogValueDepth(parseValue any, parseDepth int) any {
	if parseDepth > maxLogValueDepth {
		// A placeholder, not fmt.Sprint(parseValue): stringifying the remaining subtree would hand
		// every nested secret to the sink as opaque text the key-based redaction cannot see.
		return maxDepthPlaceholder
	}
	switch parseTyped := parseValue.(type) {
	case nil:
		return nil
	case string:
		return parseTyped
	case bool:
		return parseTyped
	case int:
		return parseTyped
	case int8:
		return parseTyped
	case int16:
		return parseTyped
	case int32:
		return parseTyped
	case int64:
		return parseTyped
	case uint:
		return parseTyped
	case uint8:
		return parseTyped
	case uint16:
		return parseTyped
	case uint32:
		return parseTyped
	case uint64:
		return parseTyped
	case float32:
		return parseTyped
	case float64:
		return parseTyped
	case time.Time:
		return parseTyped.UTC().Format(time.RFC3339Nano)
	case time.Duration:
		return parseTyped.String()
	case error:
		if isTypedNilPointer(parseValue) {
			return nil
		}
		return parseTyped.Error()
	// slog.Attr implements fmt.Stringer, so it must be matched before the
	// Stringer case or Attrs collapse to their string form.
	case slog.Attr:
		return map[string]any{strings.TrimSpace(parseTyped.Key): buildSlogValue(parseTyped.Value)}
	case fmt.Stringer:
		if isTypedNilPointer(parseValue) {
			return nil
		}
		return parseTyped.String()
	case []any:
		parseSlice := make([]any, 0, len(parseTyped))
		for _, parseItem := range parseTyped {
			parseSlice = append(parseSlice, normalizeLogValueDepth(parseItem, parseDepth+1))
		}
		return parseSlice
	case map[string]any:
		parseMap := make(map[string]any, len(parseTyped))
		for parseFieldKey, parseFieldValue := range parseTyped {
			parseMap[strings.TrimSpace(parseFieldKey)] = normalizeLogValueDepth(parseFieldValue, parseDepth+1)
		}
		return parseMap
	case map[string]string:
		parseMap := make(map[string]any, len(parseTyped))
		for parseFieldKey, parseFieldValue := range parseTyped {
			parseMap[strings.TrimSpace(parseFieldKey)] = parseFieldValue
		}
		return parseMap
	}

	parseValueReflect := reflect.ValueOf(parseValue)
	if !parseValueReflect.IsValid() {
		return nil
	}
	switch parseValueReflect.Kind() {
	case reflect.Interface, reflect.Pointer:
		if parseValueReflect.IsNil() {
			return nil
		}
		return normalizeLogValueDepth(parseValueReflect.Elem().Interface(), parseDepth+1)
	case reflect.Map:
		return buildMapValue(parseValueReflect, parseDepth)
	case reflect.Slice, reflect.Array:
		return buildSliceValue(parseValueReflect, parseDepth)
	case reflect.Struct:
		return buildStructValue(parseValueReflect, parseDepth)
	default:
		return fmt.Sprint(parseValue)
	}
}

// isTypedNilPointer reports whether parseValue is a nil pointer wrapped in a non-nil interface
// (the "var err *MyErr" case), whose Error/String method would dereference a nil receiver.
func isTypedNilPointer(parseValue any) bool {
	parseReflected := reflect.ValueOf(parseValue)
	return parseReflected.Kind() == reflect.Pointer && parseReflected.IsNil()
}

// buildMapValue converts one reflected map into one JSON-safe logging object.
func buildMapValue(parseValue reflect.Value, parseDepth int) map[string]any {
	if parseValue.Kind() != reflect.Map || (parseValue.Kind() == reflect.Map && parseValue.IsNil()) {
		return nil
	}
	parseMap := make(map[string]any, parseValue.Len())
	for _, parseMapKey := range parseValue.MapKeys() {
		parseFieldKey := strings.TrimSpace(fmt.Sprint(parseMapKey.Interface()))
		if parseFieldKey == "" {
			continue
		}
		parseMap[parseFieldKey] = normalizeLogValueDepth(parseValue.MapIndex(parseMapKey).Interface(), parseDepth+1)
	}
	return parseMap
}

// buildSliceValue converts one reflected slice or array into one JSON-safe logging array.
func buildSliceValue(parseValue reflect.Value, parseDepth int) []any {
	if (parseValue.Kind() != reflect.Slice && parseValue.Kind() != reflect.Array) || (parseValue.Kind() == reflect.Slice && parseValue.IsNil()) {
		return nil
	}
	parseSlice := make([]any, 0, parseValue.Len())
	for parseIndex := 0; parseIndex < parseValue.Len(); parseIndex++ {
		parseSlice = append(parseSlice, normalizeLogValueDepth(parseValue.Index(parseIndex).Interface(), parseDepth+1))
	}
	return parseSlice
}

// buildStructValue walks a struct's EXPORTED fields into a JSON-safe object so
// downstream telemetry redaction can match sensitive field names (password, token,
// …). Previously a struct value fell through to fmt.Sprint, which dumped every
// field value (including unexported ones) into one string that redaction could not
// decompose — a redaction blind spot AND leakier than this. Unexported fields are
// skipped (unreadable), json:"-" opts a field out, and the json tag name is honored
// so keys match how the struct serializes. time.Time/error/fmt.Stringer are handled
// earlier in normalizeLogValueDepth, so only plain structs reach here.
func buildStructValue(parseValue reflect.Value, parseDepth int) map[string]any {
	parseType := parseValue.Type()
	parseObject := make(map[string]any, parseValue.NumField())
	for parseIndex := 0; parseIndex < parseValue.NumField(); parseIndex++ {
		parseField := parseType.Field(parseIndex)
		if parseField.PkgPath != "" { // unexported field
			continue
		}
		parseName := structFieldLogName(parseField)
		if parseName == "-" {
			continue // json:"-" opt-out
		}
		parseFieldValue := parseValue.Field(parseIndex)
		if !parseFieldValue.CanInterface() {
			continue
		}
		parseObject[parseName] = normalizeLogValueDepth(parseFieldValue.Interface(), parseDepth+1)
	}
	return parseObject
}

// structFieldLogName returns the json tag name for a struct field when present,
// else the Go field name. A tag of "-" is returned verbatim so the caller can skip it.
func structFieldLogName(parseField reflect.StructField) string {
	parseTag := strings.TrimSpace(parseField.Tag.Get("json"))
	if parseTag == "" {
		return parseField.Name
	}
	parseName := strings.TrimSpace(strings.Split(parseTag, ",")[0])
	if parseName == "" {
		return parseField.Name
	}
	return parseName
}
