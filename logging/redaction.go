package logging

import (
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/monstercameron/GoWebComponents/v8/internal/telemetryredaction"
)

const redactedInteractionValue = telemetryredaction.RedactedValue

var inlineSecretRedaction atomic.Bool

var (
	inlineBearerPattern = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+\b`)
	inlineCookiePattern = regexp.MustCompile(`(?i)\b(?:set-)?cookie["']?\s*[:=][^\r\n]+`)
	inlinePairPattern   = regexp.MustCompile(`(?i)\b[\w-]*(?:password|passwd|passphrase|secret|token|authorization|session|api[_-]?key|jwt|credential|access[_-]?key|private[_-]?key)[\w-]*["']?\s*[:=]\s*["']?(?:(?:basic|digest|negotiate|bearer)\s+)?[^&\s,;"'}]+["']?`)
	inlineJWTPattern    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\b`)
	inlineURLPattern    = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)
)

// RedactionContext describes one telemetry field being filtered.
type RedactionContext = telemetryredaction.Context

// RedactionPolicy configures opt-in telemetry redaction for logs, panic
// reports, and devtools exports. Field names are matched case-insensitively
// against the final path segment. When Redact returns an error the field is
// dropped to fail closed.
type RedactionPolicy = telemetryredaction.Policy

// EnableInlineSecretRedaction enables or disables pattern-based secret
// scrubbing for free-text log messages and string values.
func EnableInlineSecretRedaction(enabled bool) {
	inlineSecretRedaction.Store(enabled)
}

// IsInlineSecretRedactionEnabled reports whether inline secret scrubbing is
// enabled for free-text log messages.
func IsInlineSecretRedactionEnabled() bool {
	return inlineSecretRedaction.Load()
}

// ConfigureTelemetryRedaction installs the current process-wide telemetry
// redaction policy. Passing the zero value disables policy-based redaction.
func ConfigureTelemetryRedaction(parsePolicy RedactionPolicy) {
	telemetryredaction.Configure(parsePolicy)
}

// CurrentTelemetryRedaction returns a copy of the active redaction policy.
func CurrentTelemetryRedaction() RedactionPolicy {
	return telemetryredaction.Current()
}

// RedactTelemetryField applies the active redaction policy to one field.
// The boolean return is false when the field must be dropped.
func RedactTelemetryField(parsePath string, parseField string, parseValue any) (any, bool) {
	return telemetryredaction.Field(parsePath, parseField, parseValue)
}

// RedactTelemetryValue recursively redacts JSON-like telemetry values.
func RedactTelemetryValue(parsePath string, parseValue any) any {
	return telemetryredaction.Value(parsePath, parseValue)
}

// RedactStringMap applies telemetry redaction to a string map and drops fields
// whose redactor fails.
func RedactStringMap(parsePath string, parseValues map[string]string) map[string]string {
	return telemetryredaction.StringMap(parsePath, parseValues)
}

func redactInteractionValue(parseInputKind string, parseInputValue string) string {
	if strings.EqualFold(strings.TrimSpace(parseInputKind), "password") {
		return redactedInteractionValue
	}
	return parseInputValue
}

// scrubInlineSecrets masks Bearer tokens, JWTs, DSN credentials, Cookie
// headers, and sensitive key=value pairs in free-text log strings.
func scrubInlineSecrets(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return value
	}

	if strings.ContainsAny(trimmed, "?#") || strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, "//") {
		if redactedURL, ok := redactLoggingURL(trimmed); ok {
			return redactedURL
		}
	}

	redacted := value
	if strings.Contains(redacted, "://") {
		redacted = inlineURLPattern.ReplaceAllStringFunc(redacted, func(match string) string {
			core := strings.TrimRight(match, ",.;:)")
			suffix := match[len(core):]
			if redactedURL, ok := redactLoggingURL(core); ok {
				return redactedURL + suffix
			}
			return match
		})
	}

	if strings.Contains(redacted, "eyJ") && strings.Contains(redacted, ".") {
		redacted = inlineJWTPattern.ReplaceAllString(redacted, redactedInteractionValue)
	}

	if !strings.ContainsAny(redacted, ":=") && !strings.Contains(strings.ToLower(redacted), "bearer") {
		return redacted
	}

	redacted = inlineBearerPattern.ReplaceAllString(redacted, "Bearer "+redactedInteractionValue)
	redacted = inlineCookiePattern.ReplaceAllStringFunc(redacted, func(match string) string {
		idx := strings.IndexAny(match, ":=")
		if idx == -1 {
			return redactedInteractionValue
		}
		return match[:idx+1] + " " + redactedInteractionValue
	})
	redacted = inlinePairPattern.ReplaceAllStringFunc(redacted, func(match string) string {
		idx := strings.IndexAny(match, ":=")
		if idx == -1 {
			return redactedInteractionValue
		}
		return match[:idx+1] + " " + redactedInteractionValue
	})
	return redacted
}

// scrubInlineValue recursively applies scrubInlineSecrets to string leaves.
func scrubInlineValue(value any) any {
	switch typed := value.(type) {
	case string:
		return scrubInlineSecrets(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = scrubInlineValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[k] = scrubInlineValue(v)
		}
		return out
	default:
		return value
	}
}

func redactLoggingURL(raw string) (string, bool) {
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if parsed.Opaque != "" {
		return "", false
	}
	if parsed.Host == "" && !strings.Contains(raw, "?") && !strings.Contains(raw, "#") {
		return "", false
	}
	changed := false
	if parsed.User != nil {
		parsed.User = url.User("redacted")
		changed = true
	}
	if strings.Contains(parsed.Fragment, "=") {
		if fragmentValues, fragErr := url.ParseQuery(parsed.Fragment); fragErr == nil {
			fragmentChanged := false
			for key, values := range fragmentValues {
				if !isSensitiveQueryKey(key) {
					continue
				}
				for i := range values {
					values[i] = redactedInteractionValue
				}
				fragmentChanged = true
			}
			if fragmentChanged {
				parsed.Fragment = fragmentValues.Encode()
				parsed.RawFragment = ""
				changed = true
			}
		}
	}
	query := parsed.Query()
	queryChanged := false
	for key, values := range query {
		if !isSensitiveQueryKey(key) {
			continue
		}
		for i := range values {
			values[i] = redactedInteractionValue
		}
		query[key] = values
		changed = true
		queryChanged = true
	}
	if !changed {
		return raw, true
	}
	if queryChanged {
		parsed.RawQuery = query.Encode()
	}
	return parsed.String(), true
}

func isSensitiveQueryKey(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(key)))
	switch {
	case normalized == "":
		return false
	case strings.Contains(normalized, "password"),
		strings.Contains(normalized, "passwd"),
		strings.Contains(normalized, "passphrase"),
		strings.Contains(normalized, "secret"),
		strings.Contains(normalized, "token"),
		strings.Contains(normalized, "auth"),
		strings.Contains(normalized, "cookie"),
		strings.Contains(normalized, "session"),
		strings.Contains(normalized, "apikey"),
		strings.Contains(normalized, "jwt"),
		strings.Contains(normalized, "credential"),
		strings.Contains(normalized, "privatekey"),
		strings.Contains(normalized, "accesskey"),
		strings.Contains(normalized, "bearer"),
		strings.Contains(normalized, "csrf"),
		strings.Contains(normalized, "xsrf"):
		return true
	default:
		return false
	}
}
