// Package serverfn is the runtime for GoWebComponents server functions — the //gwc:server
// keystone. A server function is an ordinary, type-safe Go function
//
//	func(context.Context, Req) (Resp, error)
//
// that runs only on the server. `gwc server gen` generates a server registration (which
// wires the function into an HTTP mux via Handle) and a matching client stub (which calls
// it via Call). The two sides share one Go signature, so a server function is invoked from
// the browser with full compile-time type safety and no hand-written fetch/JSON glue.
//
// Both Handle and Call use net/http + encoding/json with no build tags: on the server they
// use real sockets, and in the browser Go's net/http transport is backed by the Fetch API,
// so the exact same code path is exercised — and the whole package is unit-testable
// natively with httptest.
package serverfn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/internal/errcode"
	"github.com/monstercameron/GoWebComponents/v8/internal/jsoncodec"
	"github.com/monstercameron/GoWebComponents/v8/internal/telemetryredaction"
)

const (
	// maxErrorBodyBytes caps how much of a failed server-function response Call reads.
	maxErrorBodyBytes = 1 << 20
	// defaultMaxRequestBytes caps request bodies when no custom limit is set.
	defaultMaxRequestBytes int64 = 10 << 20
	// maxResponseBodyBytes caps how much of a 200 OK response Call reads by default.
	maxResponseBodyBytes int64 = 10 << 20
)

// RoutePrefix is the URL path prefix every server function is served under.
const RoutePrefix = "/_gwc/fn/"

// Endpoint returns the URL path a server function with the given name is served at.
func Endpoint(name string) string {
	return RoutePrefix + name
}

var (
	configMu      sync.RWMutex
	clientBaseURL string
	httpClient    = http.DefaultClient
	// maxRequestBytes caps the request body Handle will read. Server functions
	// are the trust boundary — request bodies are attacker-controlled — so an
	// uncapped read is a trivial memory-exhaustion DoS. Configurable via
	// SetMaxRequestBytes or WithMaxRequestBytes; default 10 MiB.
	maxRequestBytes = defaultMaxRequestBytes
	// csrfProtection, when true (the default), makes Handle require a JSON
	// Content-Type and enforce http.CrossOriginProtection checks.
	csrfProtection        = true
	crossOriginProtection = http.NewCrossOriginProtection()
	requestTimeout        time.Duration
)

// errorLoggerMu guards errorLogger and contextErrorLogger independently of configMu
// so logging a server error never contends with request-path config reads.
var (
	errorLoggerMu sync.RWMutex
	// errorLogger receives the REAL (un-sanitized) error behind every 5xx — the
	// error a server function returned or a recovered panic — so operators keep
	// full diagnostics server-side even though the client only ever sees a generic
	// "internal server error". Defaults to a stderr line; set to nil to silence,
	// or override to route into a structured logger. The name is the server
	// function's registered name.
	errorLogger = func(name string, err error) {
		fmt.Fprintf(os.Stderr, "serverfn: %s failed: %v\n", name, err)
	}
	contextErrorLogger func(ctx context.Context, name string, err error, stack []byte)
)

// SetErrorLogger overrides the sink for the real server-side error behind a 5xx.
// Passing nil disables server-side error logging (the client still only sees a
// generic message). Enterprise deployments should route this into their logger.
func SetErrorLogger(logger func(name string, err error)) {
	errorLoggerMu.Lock()
	defer errorLoggerMu.Unlock()
	errorLogger = logger
	contextErrorLogger = nil
}

// SetContextErrorLogger overrides the context-aware sink for server-side errors
// and recovered panics. When installed, it receives the request context, function
// name, error (redacted on panic), and stack trace (non-nil on panic). Passing
// nil disables server-side error logging.
func SetContextErrorLogger(logger func(ctx context.Context, name string, err error, stack []byte)) {
	errorLoggerMu.Lock()
	defer errorLoggerMu.Unlock()
	contextErrorLogger = logger
	if logger == nil {
		errorLogger = nil
	}
}

// logServerError surfaces the real error to the configured sink (if any).
func logServerError(name string, err error) {
	logServerErrorWithContext(context.Background(), name, err, nil)
}

// logServerErrorWithContext surfaces a 5xx error or recovered panic to the configured logger.
func logServerErrorWithContext(ctx context.Context, name string, err error, stack []byte) {
	errorLoggerMu.RLock()
	ctxLogger := contextErrorLogger
	legacyLogger := errorLogger
	errorLoggerMu.RUnlock()
	if ctxLogger != nil {
		ctxLogger(ctx, name, err, stack)
		return
	}
	if legacyLogger != nil {
		legacyLogger(name, err)
	}
}

// SetCSRFProtection toggles Handle's cross-site-request defenses (default on).
//
// When enabled, Handle requires the request's Content-Type to be application/json
// and validates requests with http.CrossOriginProtection (checking Sec-Fetch-Site
// and Origin vs Host against trusted origins).
//
// The generated client always sends application/json, so this is transparent to
// generated code. Disable ONLY if you must accept raw non-JSON callers and have
// another CSRF defense in place.
func SetCSRFProtection(enabled bool) {
	configMu.Lock()
	defer configMu.Unlock()
	csrfProtection = enabled
}

func currentCSRFProtection() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return csrfProtection
}

// AddTrustedOrigin allows cross-origin requests whose Origin header matches origin
// (of the form "scheme://host[:port]") on the default CSRF protection used by
// Handle and Handler.
func AddTrustedOrigin(origin string) error {
	return currentCrossOriginProtection().AddTrustedOrigin(origin)
}

func currentCrossOriginProtection() *http.CrossOriginProtection {
	configMu.RLock()
	defer configMu.RUnlock()
	return crossOriginProtection
}

// SetMaxRequestBytes sets the maximum server-function request body size in bytes.
// A non-positive value restores the 10 MiB default. Applies to subsequently
// served requests.
func SetMaxRequestBytes(limit int64) {
	configMu.Lock()
	defer configMu.Unlock()
	if limit <= 0 {
		limit = defaultMaxRequestBytes
	}
	maxRequestBytes = limit
}

func currentMaxRequestBytes() int64 {
	configMu.RLock()
	defer configMu.RUnlock()
	return maxRequestBytes
}

// SetRequestTimeout sets the default per-request timeout applied to the context
// passed into server functions. A non-positive duration disables the default
// timeout.
func SetRequestTimeout(d time.Duration) {
	configMu.Lock()
	defer configMu.Unlock()
	if d < 0 {
		d = 0
	}
	requestTimeout = d
}

func currentRequestTimeout() time.Duration {
	configMu.RLock()
	defer configMu.RUnlock()
	return requestTimeout
}

// Configure sets the base URL the client uses to reach server functions (e.g. an httptest
// server URL in tests, or an absolute origin for a cross-origin API). An empty base URL —
// the default — targets the same origin, which is what a browser-hosted app wants.
func Configure(baseURL string) {
	configMu.Lock()
	defer configMu.Unlock()
	clientBaseURL = baseURL
}

// SetClient overrides the *http.Client used by Call (for custom timeouts, auth transports,
// or a test double). Passing nil restores http.DefaultClient.
func SetClient(client *http.Client) {
	configMu.Lock()
	defer configMu.Unlock()
	if client == nil {
		client = http.DefaultClient
	}
	httpClient = client
}

func currentClient() (*http.Client, string) {
	configMu.RLock()
	defer configMu.RUnlock()
	return httpClient, clientBaseURL
}

// errorEnvelope is the JSON body returned for a failed server function.
type errorEnvelope struct {
	Error string `json:"error"`
}

// ServerError is returned by Call when the server function failed: it carries the HTTP
// status and the server-provided message, so the client sees a typed error with the real
// reason rather than a bare transport failure.
type ServerError struct {
	Status  int
	Message string
}

// Error implements error.
func (parseE *ServerError) Error() string {
	return fmt.Sprintf("server function failed (%d): %s", parseE.Status, parseE.Message)
}

// StatusError is an error a server function returns to control the HTTP status of the failure.
// A plain error still maps to 500; returning a *StatusError (or wrapping one) makes Handle reply
// with the chosen status and message. The status round-trips to the caller as ServerError.Status,
// so the client can branch on 401/404/409/… instead of treating every failure as a 500.
//
//	func getUser(ctx context.Context, req Req) (User, error) {
//	    u, ok := store.Find(req.ID)
//	    if !ok { return User{}, serverfn.NotFound("no such user") }
//	    return u, nil
//	}
type StatusError struct {
	Status  int
	Message string
}

// Error implements error. It is nil-safe so a mistakenly-returned nil *StatusError cannot panic.
func (parseE *StatusError) Error() string {
	if parseE == nil {
		return "internal server error"
	}
	return parseE.Message
}

// NewStatusError builds a StatusError with an explicit HTTP status code.
func NewStatusError(parseStatus int, parseMessage string) *StatusError {
	return &StatusError{Status: parseStatus, Message: parseMessage}
}

// Convenience constructors for the common client-error statuses.
func BadRequest(parseMessage string) *StatusError {
	return NewStatusError(http.StatusBadRequest, parseMessage)
}
func Unauthorized(parseMessage string) *StatusError {
	return NewStatusError(http.StatusUnauthorized, parseMessage)
}
func Forbidden(parseMessage string) *StatusError {
	return NewStatusError(http.StatusForbidden, parseMessage)
}
func NotFound(parseMessage string) *StatusError {
	return NewStatusError(http.StatusNotFound, parseMessage)
}
func Conflict(parseMessage string) *StatusError {
	return NewStatusError(http.StatusConflict, parseMessage)
}
func UnprocessableEntity(parseMessage string) *StatusError {
	return NewStatusError(http.StatusUnprocessableEntity, parseMessage)
}

// statusForError maps a server-function error to an HTTP status and the
// CLIENT-FACING message. A *StatusError anywhere in the error chain selects its
// status and its (author-chosen, safe-to-expose) message. ANY OTHER error maps
// to a generic 500: a plain fmt.Errorf can wrap a DSN, SQL fragment, or
// filesystem path, so its text must never reach the caller — the real error is
// surfaced to operators via the ErrorLogger sink instead.
func statusForError(parseErr error) (int, string) {
	parseStatusErr, parseOk := errors.AsType[*StatusError](parseErr)
	if parseOk {
		// errors.As reports true even for a nil *StatusError wrapped in the error interface; treat
		// that (and a zero status) as a plain 500 rather than dereferencing nil or emitting status 0.
		if parseStatusErr == nil {
			return http.StatusInternalServerError, "internal server error"
		}
		parseStatus := parseStatusErr.Status
		// Only 4xx/5xx are failures. Call treats 200 as success and net/http
		// panics on codes outside 100-999, so any other status would either turn
		// a failure into a zero-value success or be mangled; treat it as a
		// server fault and withhold the message.
		if parseStatus < http.StatusBadRequest || parseStatus > 599 {
			return http.StatusInternalServerError, "internal server error"
		}
		return parseStatus, parseStatusErr.Message
	}
	return http.StatusInternalServerError, "internal server error"
}

// Middleware wraps an http.Handler to apply cross-cutting request/response logic.
type Middleware func(http.Handler) http.Handler

type handlerConfig struct {
	middlewares              []Middleware
	hasMaxRequestBytes       bool
	maxRequestBytes          int64
	hasTimeout               bool
	timeout                  time.Duration
	rejectUnknownMembers     bool
	hasCSRF                  bool
	isCSRFEnabled            bool
	trustedOrigins           []string
	crossOriginProtection    *http.CrossOriginProtection
	hasCrossOriginProtection bool
}

// HandlerOption configures a server-function http.Handler created by Handler.
type HandlerOption func(*handlerConfig)

// WithMiddleware wraps the server function handler with one or more Middleware
// values. Middlewares execute in the order provided (first is outermost).
func WithMiddleware(middlewares ...Middleware) HandlerOption {
	return func(cfg *handlerConfig) {
		for _, mw := range middlewares {
			if mw != nil {
				cfg.middlewares = append(cfg.middlewares, mw)
			}
		}
	}
}

// WithMaxRequestBytes sets the maximum request body size in bytes for this
// handler. A non-positive value restores the 10 MiB default.
func WithMaxRequestBytes(limit int64) HandlerOption {
	return func(cfg *handlerConfig) {
		if limit <= 0 {
			limit = defaultMaxRequestBytes
		}
		cfg.hasMaxRequestBytes = true
		cfg.maxRequestBytes = limit
	}
}

// WithTimeout sets the per-request context timeout for this handler. A
// non-positive duration disables the timeout for this handler even if a global
// timeout was configured with SetRequestTimeout.
func WithTimeout(d time.Duration) HandlerOption {
	return func(cfg *handlerConfig) {
		if d < 0 {
			d = 0
		}
		cfg.hasTimeout = true
		cfg.timeout = d
	}
}

// WithRejectUnknownMembers controls whether request JSON decoding rejects object
// members that do not map to fields on Req. Defaults to true.
func WithRejectUnknownMembers(reject bool) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.rejectUnknownMembers = reject
	}
}

// WithCSRF enables or disables CSRF checks (JSON Content-Type and
// http.CrossOriginProtection) for this handler.
func WithCSRF(enabled bool) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.hasCSRF = true
		cfg.isCSRFEnabled = enabled
	}
}

// WithTrustedOrigins adds trusted origins (of the form "scheme://host[:port]")
// to this handler's CrossOriginProtection policy. Invalid origins cause Handler
// to panic at registration time.
func WithTrustedOrigins(origins ...string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.trustedOrigins = append(cfg.trustedOrigins, origins...)
	}
}

// WithCrossOriginProtection overrides the *http.CrossOriginProtection instance
// used by this handler when CSRF protection is enabled.
func WithCrossOriginProtection(protection *http.CrossOriginProtection) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.crossOriginProtection = protection
		cfg.hasCrossOriginProtection = true
	}
}

// Handler builds an http.Handler for the server function fn without mutating
// global mux or configuration state. It enforces POST, CSRF protection (JSON
// Content-Type + http.CrossOriginProtection), bounded streaming JSON v2
// request decoding, optional request timeout, panic recovery, and response
// encoding.
func Handler[Req, Resp any](name string, fn func(context.Context, Req) (Resp, error), opts ...HandlerOption) http.Handler {
	cfg := handlerConfig{
		rejectUnknownMembers: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if len(cfg.trustedOrigins) > 0 {
		if cfg.crossOriginProtection == nil {
			cfg.crossOriginProtection = http.NewCrossOriginProtection()
		}
		for _, origin := range cfg.trustedOrigins {
			if err := cfg.crossOriginProtection.AddTrustedOrigin(origin); err != nil {
				panic(errcode.New(errcode.FrameworkUsage, fmt.Sprintf("serverfn: trusted origin %q: %v", origin, err), err))
			}
		}
	}

	core := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Registered before the recover defer so it runs after it and sees the
		// 500 and error recorded for a recovered panic.
		span := beginServerSpan(&w, &r, name)
		defer span.end()

		// A server function is arbitrary user code invoked with attacker-shaped
		// input; a nil-deref/index panic inside it would otherwise reset the
		// connection with no clean error. Recover into a generic 500 so every
		// failure has a uniform JSON surface and the process/connection is not disturbed.
		defer func() {
			if rec := recover(); rec != nil {
				stack := debug.Stack()
				err := sanitizePanicError(rec)
				span.noteError(err)
				logServerErrorWithContext(r.Context(), name, err, stack)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()

		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "server functions require POST")
			return
		}

		// CSRF defense: require a JSON Content-Type and validate with
		// http.CrossOriginProtection before reading the body.
		isCSRF := currentCSRFProtection()
		if cfg.hasCSRF {
			isCSRF = cfg.isCSRFEnabled
		}
		if isCSRF {
			if !isJSONContentType(r.Header.Get("Content-Type")) {
				writeError(w, http.StatusUnsupportedMediaType, "server functions require Content-Type: application/json")
				return
			}
			protection := cfg.crossOriginProtection
			if protection == nil {
				protection = currentCrossOriginProtection()
			}
			if err := protection.Check(r); err != nil {
				writeError(w, http.StatusForbidden, "cross-site request rejected")
				return
			}
		}

		maxBytes := currentMaxRequestBytes()
		if cfg.hasMaxRequestBytes {
			maxBytes = cfg.maxRequestBytes
		}
		body := r.Body
		if body == nil {
			body = http.NoBody
		}
		// Cap the body at the trust boundary; MaxBytesReader also aborts chunked streams.
		r.Body = http.MaxBytesReader(w, body, maxBytes)

		var req Req
		if _, err := jsoncodec.UnmarshalSingleStream(r.Body, &req, cfg.rejectUnknownMembers); err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		timeout := currentRequestTimeout()
		if cfg.hasTimeout {
			timeout = cfg.timeout
		}
		resp, err := invokeServerFn(r.Context(), timeout, fn, req)
		if err != nil {
			span.noteError(err)
			status, message := statusForError(err)
			// A 5xx means either a plain (message-suppressed) error or an explicit
			// server-fault StatusError: log the real error so it is not lost.
			if status >= http.StatusInternalServerError {
				logServerErrorWithContext(r.Context(), name, err, nil)
			}
			writeError(w, status, message)
			return
		}

		// Marshal BEFORE writing: json.Encoder writes the header implicitly on its
		// first byte, so a marshal failure mid-stream would leave a misleading
		// empty 200. Buffer first so an encode error becomes a real 500.
		out, marshalErr := json.Marshal(resp)
		if marshalErr != nil {
			span.noteError(marshalErr)
			logServerErrorWithContext(r.Context(), name, errcode.New(errcode.FrameworkUsage, "encode response", marshalErr), nil)
			writeError(w, http.StatusInternalServerError, "encode response")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	})

	var handler http.Handler = core
	for _, v := range slices.Backward(cfg.middlewares) {
		handler = v(handler)
	}
	return handler
}

// invokeServerFn runs fn with an optional per-request timeout, cancelling the
// derived context as soon as fn returns or panics.
func invokeServerFn[Req, Resp any](ctx context.Context, timeout time.Duration, fn func(context.Context, Req) (Resp, error), req Req) (Resp, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return fn(ctx, req)
}

// Handle registers fn as a JSON POST endpoint at Endpoint(name) on mux. It decodes the
// request body into Req, invokes fn with the request's context, and writes fn's Resp as
// JSON (200) or, on error, a {"error":...} body with a 4xx/5xx status. A non-POST method
// is rejected with 405 and a malformed body with 400.
func Handle[Req, Resp any](mux *http.ServeMux, name string, fn func(context.Context, Req) (Resp, error)) {
	mux.Handle(Endpoint(name), Handler(name, fn))
}

// Client invokes server functions over HTTP without relying on package-level
// Configure or SetClient globals.
type Client struct {
	baseURL          string
	httpClient       *http.Client
	maxResponseBytes int64
}

type clientConfig struct {
	baseURL          string
	httpClient       *http.Client
	maxResponseBytes int64
}

// ClientOption configures a Client created by NewClient.
type ClientOption func(*clientConfig)

// WithBaseURL sets the base URL (e.g. "https://api.example.com" or an httptest
// server URL) used by a Client. An empty base URL targets the same origin.
func WithBaseURL(baseURL string) ClientOption {
	return func(cfg *clientConfig) {
		cfg.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient sets the *http.Client used by a Client. Passing nil uses
// http.DefaultClient.
func WithHTTPClient(client *http.Client) ClientOption {
	return func(cfg *clientConfig) {
		if client == nil {
			client = http.DefaultClient
		}
		cfg.httpClient = client
	}
}

// WithMaxResponseBytes caps how many bytes a Client reads from a 200 OK
// response body. A non-positive value restores the 10 MiB default.
func WithMaxResponseBytes(limit int64) ClientOption {
	return func(cfg *clientConfig) {
		if limit <= 0 {
			limit = maxResponseBodyBytes
		}
		cfg.maxResponseBytes = limit
	}
}

// NewClient constructs a Client with the given options, defaulting to same-origin
// requests, http.DefaultClient, and a 10 MiB response body bound.
func NewClient(opts ...ClientOption) *Client {
	cfg := clientConfig{
		httpClient:       http.DefaultClient,
		maxResponseBytes: maxResponseBodyBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Client{
		baseURL:          cfg.baseURL,
		httpClient:       cfg.httpClient,
		maxResponseBytes: cfg.maxResponseBytes,
	}
}

// Call invokes the named server function over HTTP, encoding req as JSON and
// decoding a 200 OK response into resp (which should be a non-nil pointer when
// a response payload is expected).
func (c *Client) Call(ctx context.Context, name string, req any, resp any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}

	var httpClient *http.Client
	var baseURL string
	maxRespBytes := maxResponseBodyBytes
	if c != nil {
		httpClient = c.httpClient
		baseURL = c.baseURL
		if c.maxResponseBytes > 0 {
			maxRespBytes = c.maxResponseBytes
		}
	} else {
		httpClient, baseURL = currentClient()
	}
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+Endpoint(name), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	injectTraceHeaders(ctx, httpReq.Header)

	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("call %q: %w", name, err)
	}
	defer func() {
		if closeErr := httpResp.Body.Close(); closeErr != nil {
			return
		}
	}()

	if httpResp.StatusCode != http.StatusOK {
		return decodeServerError(httpResp)
	}
	if resp != nil {
		limited := io.LimitReader(httpResp.Body, maxRespBytes)
		if err := jsoncodec.UnmarshalRead(limited, resp, false); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// CallWith invokes the named server function using client (or the global client
// configuration if client is nil) and returns the decoded Resp.
func CallWith[Req, Resp any](ctx context.Context, client *Client, name string, req Req) (Resp, error) {
	var resp Resp
	if err := client.Call(ctx, name, req, &resp); err != nil {
		return resp, err
	}
	return resp, nil
}

// Call invokes the named server function over HTTP and decodes its typed response. On
// failure it returns a *ServerError (when the server reported one) or the underlying
// transport/decoding error. Works identically on the server and in the browser.
func Call[Req, Resp any](ctx context.Context, name string, req Req) (Resp, error) {
	return CallWith[Req, Resp](ctx, nil, name, req)
}

// sanitizePanicError builds a redacted error from a recovered panic value so
// DSNs, credentials, and policy-redacted secrets do not leak into spans or logs.
func sanitizePanicError(rec any) error {
	raw := fmt.Sprintf("%v", rec)
	if redacted, ok := telemetryredaction.Value("serverfn.panic", raw).(string); ok {
		raw = redacted
	}
	raw = redactURLCredentials(raw)
	raw = redactSecretAssignments(raw)
	if fieldVal, keep := telemetryredaction.Field("serverfn.panic", "panic", raw); keep {
		raw = fmt.Sprint(fieldVal)
	} else {
		raw = telemetryredaction.RedactedValue
	}
	return errcode.New(errcode.RuntimePanic, "panic: "+raw)
}

// redactURLCredentials masks userinfo ("user:pass@") in URLs/DSNs inside raw.
func redactURLCredentials(raw string) string {
	var out strings.Builder
	remaining := raw
	for {
		schemeIdx := strings.Index(remaining, "://")
		if schemeIdx < 0 {
			if out.Len() == 0 {
				return raw
			}
			out.WriteString(remaining)
			return out.String()
		}
		authStart := schemeIdx + 3
		authEnd := len(remaining)
		for i := authStart; i < len(remaining); i++ {
			switch remaining[i] {
			case '/', '?', '#', ' ', '\t', '\n', '\r', '"', '\'', ',', ';':
				authEnd = i
				goto endAuthority
			}
		}
	endAuthority:
		authority := remaining[authStart:authEnd]
		if atIdx := strings.LastIndexByte(authority, '@'); atIdx >= 0 {
			out.WriteString(remaining[:authStart])
			out.WriteString(telemetryredaction.RedactedValue)
			out.WriteString(authority[atIdx:])
		} else {
			out.WriteString(remaining[:authEnd])
		}
		remaining = remaining[authEnd:]
	}
}

var secretKeyPrefixes = []string{
	"password",
	"passwd",
	"secret",
	"token",
	"api_key",
	"apikey",
	"access_key",
	"private_key",
	"authorization",
	"credential",
	"dsn",
}

// redactSecretAssignments masks key=value or key:value secrets in panic messages.
func redactSecretAssignments(raw string) string {
	lower := strings.ToLower(raw)
	var out strings.Builder
	pos := 0
	for pos < len(raw) {
		matchedKeyLen := 0
		for _, key := range secretKeyPrefixes {
			if pos+len(key) < len(raw) && lower[pos:pos+len(key)] == key {
				if pos > 0 && isIdentifierChar(raw[pos-1]) {
					continue
				}
				sep := raw[pos+len(key)]
				if sep == '=' || sep == ':' {
					matchedKeyLen = len(key)
					break
				}
			}
		}
		if matchedKeyLen == 0 {
			out.WriteByte(raw[pos])
			pos++
			continue
		}
		sepPos := pos + matchedKeyLen
		out.WriteString(raw[pos : sepPos+1])
		valStart := sepPos + 1
		for valStart < len(raw) && (raw[valStart] == ' ' || raw[valStart] == '\t') {
			out.WriteByte(raw[valStart])
			valStart++
		}
		valEnd := valStart
		if valStart < len(raw) && (raw[valStart] == '"' || raw[valStart] == '\'') {
			quote := raw[valStart]
			valEnd = valStart + 1
			for valEnd < len(raw) && raw[valEnd] != quote {
				valEnd++
			}
			if valEnd < len(raw) {
				valEnd++
			}
		} else {
			for valEnd < len(raw) {
				switch raw[valEnd] {
				case ' ', '\t', '\n', '\r', ',', ';', '&', ')', ']', '}':
					goto endValue
				}
				valEnd++
			}
		}
	endValue:
		if valEnd > valStart {
			out.WriteString(telemetryredaction.RedactedValue)
		}
		pos = valEnd
	}
	return out.String()
}

func isIdentifierChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
}

// isJSONContentType reports whether a Content-Type header names application/json
// (ignoring any charset/boundary parameters and case). An unparseable or absent
// header is not JSON. This is the gate that forces a CORS preflight on
// cross-origin browser calls — see SetCSRFProtection.
func isJSONContentType(parseHeader string) bool {
	if parseHeader == "" {
		return false
	}
	parseMediaType, _, parseErr := mime.ParseMediaType(parseHeader)
	if parseErr != nil {
		return false
	}
	return strings.EqualFold(parseMediaType, "application/json")
}

// writeError sends a JSON error envelope with the given status.
func writeError(parseW http.ResponseWriter, parseStatus int, parseMessage string) {
	parseW.Header().Set("Content-Type", "application/json")
	parseW.WriteHeader(parseStatus)
	_ = json.NewEncoder(parseW).Encode(errorEnvelope{Error: parseMessage})
}

// decodeServerError reads a non-200 response into a *ServerError, falling back to the raw
// body when it is not a JSON error envelope.
func decodeServerError(parseResp *http.Response) error {
	// Bounded: the error body comes from the remote end and is only ever a short
	// message, so an unbounded read would let a hostile or broken origin exhaust
	// the caller's memory.
	parseBody, _ := io.ReadAll(io.LimitReader(parseResp.Body, maxErrorBodyBytes))
	var parseEnvelope errorEnvelope
	if parseErr := json.Unmarshal(parseBody, &parseEnvelope); parseErr == nil && parseEnvelope.Error != "" {
		return &ServerError{Status: parseResp.StatusCode, Message: parseEnvelope.Error}
	}
	return &ServerError{Status: parseResp.StatusCode, Message: string(bytes.TrimSpace(parseBody))}
}
