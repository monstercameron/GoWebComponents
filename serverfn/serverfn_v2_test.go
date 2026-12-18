package serverfn

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/internal/telemetryredaction"
)

func TestCrossOriginProtectionOriginVsHostAndTrustedOrigins(t *testing.T) {
	mux := http.NewServeMux()
	Handle(mux, "Echo", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: req.Name}, nil
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	endpointURL := srv.URL + Endpoint("Echo")

	// Cross-origin Origin header (without Sec-Fetch-Site) must be rejected with 403 JSON envelope.
	req, err := http.NewRequest(http.MethodPost, endpointURL, strings.NewReader(`{"name":"ada"}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("origin mismatch status = %d, want 403 (body=%s)", resp.StatusCode, bodyBytes)
	}
	if !strings.Contains(string(bodyBytes), `"cross-site request rejected"`) {
		t.Fatalf("expected cross-site JSON error envelope, got %s", bodyBytes)
	}

	// Same-origin Origin matching Host must be allowed.
	sameReq, err := http.NewRequest(http.MethodPost, endpointURL, strings.NewReader(`{"name":"ada"}`))
	if err != nil {
		t.Fatalf("new same-origin request: %v", err)
	}
	sameReq.Header.Set("Content-Type", "application/json")
	sameReq.Header.Set("Origin", srv.URL)
	sameResp, err := http.DefaultClient.Do(sameReq)
	if err != nil {
		t.Fatalf("do same-origin request: %v", err)
	}
	_ = sameResp.Body.Close()
	if sameResp.StatusCode != http.StatusOK {
		t.Fatalf("matching origin status = %d, want 200", sameResp.StatusCode)
	}

	// Invalid trusted origin must return an error.
	if err := AddTrustedOrigin("not-a-valid-origin"); err == nil {
		t.Fatal("expected AddTrustedOrigin to reject invalid origin")
	}

	// Reset global CrossOriginProtection after testing AddTrustedOrigin.
	configMu.Lock()
	oldCOP := crossOriginProtection
	crossOriginProtection = http.NewCrossOriginProtection()
	configMu.Unlock()
	t.Cleanup(func() {
		configMu.Lock()
		crossOriginProtection = oldCOP
		configMu.Unlock()
	})

	if err := AddTrustedOrigin("https://trusted.example"); err != nil {
		t.Fatalf("AddTrustedOrigin: %v", err)
	}
	trustedReq, err := http.NewRequest(http.MethodPost, endpointURL, strings.NewReader(`{"name":"trusted"}`))
	if err != nil {
		t.Fatalf("new trusted request: %v", err)
	}
	trustedReq.Header.Set("Content-Type", "application/json")
	trustedReq.Header.Set("Sec-Fetch-Site", "cross-site")
	trustedReq.Header.Set("Origin", "https://trusted.example")
	trustedResp, err := http.DefaultClient.Do(trustedReq)
	if err != nil {
		t.Fatalf("do trusted request: %v", err)
	}
	_ = trustedResp.Body.Close()
	if trustedResp.StatusCode != http.StatusOK {
		t.Fatalf("trusted origin status = %d, want 200", trustedResp.StatusCode)
	}
}

func TestHandlerCrossOriginOptions(t *testing.T) {
	customCOP := http.NewCrossOriginProtection()
	if err := customCOP.AddTrustedOrigin("https://partner.example"); err != nil {
		t.Fatalf("AddTrustedOrigin: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle(Endpoint("TrustedOnly"), Handler("TrustedOnly", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: req.Name}, nil
	}, WithTrustedOrigins("https://portal.example")))
	mux.Handle(Endpoint("CustomCOP"), Handler("CustomCOP", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: req.Name}, nil
	}, WithCrossOriginProtection(customCOP)))
	mux.Handle(Endpoint("NoCSRF"), Handler("NoCSRF", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: req.Name}, nil
	}, WithCSRF(false)))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// Handler with WithTrustedOrigins allows its own trusted origin.
	req1, _ := http.NewRequest(http.MethodPost, srv.URL+Endpoint("TrustedOnly"), strings.NewReader(`{"name":"ok"}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("Sec-Fetch-Site", "cross-site")
	req1.Header.Set("Origin", "https://portal.example")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("TrustedOnly request: %v", err)
	}
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("TrustedOnly status = %d, want 200", resp1.StatusCode)
	}

	// Handler with WithCrossOriginProtection uses custom policy and rejects untrusted origins.
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+Endpoint("CustomCOP"), strings.NewReader(`{"name":"ok"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Origin", "https://portal.example")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("CustomCOP request: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("CustomCOP untrusted origin status = %d, want 403", resp2.StatusCode)
	}

	// Handler with WithCSRF(false) permits non-JSON Content-Type.
	resp3, err := http.Post(srv.URL+Endpoint("NoCSRF"), "text/plain", strings.NewReader(`{"name":"raw"}`))
	if err != nil {
		t.Fatalf("NoCSRF request: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("NoCSRF status = %d, want 200", resp3.StatusCode)
	}
}

func TestHandlerRejectUnknownMembersAndStreamingJSON(t *testing.T) {
	mux := http.NewServeMux()
	Handle(mux, "Strict", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: "hi:" + req.Name}, nil
	})
	mux.Handle(Endpoint("Permissive"), Handler("Permissive", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: "hi:" + req.Name}, nil
	}, WithRejectUnknownMembers(false)))
	mux.Handle(Endpoint("Small"), Handler("Small", func(ctx context.Context, req echoReq) (echoResp, error) {
		return echoResp{Greeting: req.Name}, nil
	}, WithMaxRequestBytes(32)))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// Default RejectUnknownMembers(true) rejects unknown fields with 400.
	respUnknown, err := http.Post(srv.URL+Endpoint("Strict"), "application/json", strings.NewReader(`{"name":"Ada","extra":true}`))
	if err != nil {
		t.Fatalf("strict unknown post: %v", err)
	}
	_ = respUnknown.Body.Close()
	if respUnknown.StatusCode != http.StatusBadRequest {
		t.Fatalf("strict unknown member status = %d, want 400", respUnknown.StatusCode)
	}

	// WithRejectUnknownMembers(false) accepts unknown fields.
	respPermissive, err := http.Post(srv.URL+Endpoint("Permissive"), "application/json", strings.NewReader(`{"name":"Ada","extra":true}`))
	if err != nil {
		t.Fatalf("permissive post: %v", err)
	}
	var gotPermissive echoResp
	_ = json.NewDecoder(respPermissive.Body).Decode(&gotPermissive)
	_ = respPermissive.Body.Close()
	if respPermissive.StatusCode != http.StatusOK || gotPermissive.Greeting != "hi:Ada" {
		t.Fatalf("permissive status=%d resp=%+v", respPermissive.StatusCode, gotPermissive)
	}

	// Empty and whitespace-only bodies produce zero-value Req.
	for _, body := range []string{"", "   \n\t "} {
		respEmpty, err := http.Post(srv.URL+Endpoint("Strict"), "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("empty body post: %v", err)
		}
		var gotEmpty echoResp
		_ = json.NewDecoder(respEmpty.Body).Decode(&gotEmpty)
		_ = respEmpty.Body.Close()
		if respEmpty.StatusCode != http.StatusOK || gotEmpty.Greeting != "hi:" {
			t.Fatalf("empty body %q status=%d resp=%+v", body, respEmpty.StatusCode, gotEmpty)
		}
	}

	// Trailing second JSON values or trailing garbage must be rejected with 400.
	for _, payload := range []string{
		`{"name":"Ada"}{"name":"Eve"}`,
		`{"name":"Ada"} 123`,
		`{"name":"Ada"} trailing`,
	} {
		respTrail, err := http.Post(srv.URL+Endpoint("Strict"), "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatalf("trailing payload post: %v", err)
		}
		_ = respTrail.Body.Close()
		if respTrail.StatusCode != http.StatusBadRequest {
			t.Fatalf("trailing payload %q status = %d, want 400", payload, respTrail.StatusCode)
		}
	}

	// Trailing whitespace after one JSON value is valid.
	respWS, err := http.Post(srv.URL+Endpoint("Strict"), "application/json", strings.NewReader("{\"name\":\"Ada\"} \n "))
	if err != nil {
		t.Fatalf("trailing whitespace post: %v", err)
	}
	_ = respWS.Body.Close()
	if respWS.StatusCode != http.StatusOK {
		t.Fatalf("trailing whitespace status = %d, want 200", respWS.StatusCode)
	}

	// WithMaxRequestBytes enforces 413 via MaxBytesReader.
	respBig, err := http.Post(srv.URL+Endpoint("Small"), "application/json", strings.NewReader(`{"name":"`+strings.Repeat("a", 64)+`"}`))
	if err != nil {
		t.Fatalf("oversized post: %v", err)
	}
	_ = respBig.Body.Close()
	if respBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", respBig.StatusCode)
	}
}

func TestNewClientForwardCompatAndBoundedResponse(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc(Endpoint("Forward"), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"greeting":"hello","newServerField":"ignored-by-client"}`))
	})
	mux.HandleFunc(Endpoint("HugeResp"), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"greeting":"` + strings.Repeat("x", 256) + `"}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// NewClient works without touching global Configure/SetClient.
	client := NewClient(WithBaseURL(srv.URL+"/"), WithHTTPClient(srv.Client()))
	resp, err := CallWith[echoReq, echoResp](context.Background(), client, "Forward", echoReq{Name: "Ada"})
	if err != nil {
		t.Fatalf("CallWith Forward failed: %v", err)
	}
	if resp.Greeting != "hello" {
		t.Fatalf("greeting = %q, want hello", resp.Greeting)
	}

	var directResp echoResp
	if err := client.Call(context.Background(), "Forward", echoReq{Name: "Ada"}, &directResp); err != nil {
		t.Fatalf("client.Call Forward failed: %v", err)
	}
	if directResp.Greeting != "hello" {
		t.Fatalf("direct greeting = %q, want hello", directResp.Greeting)
	}

	// Bounded client fails decode cleanly when response exceeds WithMaxResponseBytes.
	boundedClient := NewClient(WithBaseURL(srv.URL), WithMaxResponseBytes(32))
	if _, err := CallWith[echoReq, echoResp](context.Background(), boundedClient, "HugeResp", echoReq{}); err == nil {
		t.Fatal("expected bounded client to reject oversized 200 OK response")
	}
}

func TestPanicCapturesStackNotesSpanAndRedactsSecrets(t *testing.T) {
	oldLogger := errorLogger
	oldPolicy := telemetryredaction.Current()
	t.Cleanup(func() {
		SetErrorLogger(oldLogger)
		SetServerSpanHook(nil)
		telemetryredaction.Configure(oldPolicy)
	})

	telemetryredaction.Configure(telemetryredaction.Policy{
		Fields: []string{"password"},
	})

	type ctxKey struct{}
	var loggedCtxVal any
	var loggedName string
	var loggedErr error
	var loggedStack []byte
	SetContextErrorLogger(func(ctx context.Context, name string, err error, stack []byte) {
		loggedCtxVal = ctx.Value(ctxKey{})
		loggedName = name
		loggedErr = err
		loggedStack = stack
	})

	var spanStatus int
	var spanErr error
	var spanEnded bool
	SetServerSpanHook(func(ctx context.Context, name string, header http.Header) (context.Context, func(int, error)) {
		return context.WithValue(ctx, ctxKey{}, "trace-123"), func(status int, err error) {
			spanEnded = true
			spanStatus = status
			spanErr = err
		}
	})

	mux := http.NewServeMux()
	Handle(mux, "PanicSecret", func(ctx context.Context, req echoReq) (echoResp, error) {
		panic(`postgres://admin:supersecret@db.internal:5432/app token=tok123 {"password":"pw"}`)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewClient(WithBaseURL(srv.URL))
	_, err := CallWith[echoReq, echoResp](context.Background(), client, "PanicSecret", echoReq{})
	if err == nil {
		t.Fatal("expected error from panicking handler")
	}
	serverErr, ok := errors.AsType[*ServerError](err)
	if !ok || serverErr.Status != http.StatusInternalServerError {
		t.Fatalf("expected 500 ServerError, got %v", err)
	}

	if !spanEnded || spanStatus != http.StatusInternalServerError || spanErr == nil {
		t.Fatalf("span expected ended=true status=500 non-nil err, got ended=%v status=%d err=%v", spanEnded, spanStatus, spanErr)
	}
	if loggedCtxVal != "trace-123" || loggedName != "PanicSecret" || loggedErr == nil || len(loggedStack) == 0 {
		t.Fatalf("context logger got ctx=%v name=%q err=%v stackLen=%d", loggedCtxVal, loggedName, loggedErr, len(loggedStack))
	}
	if !strings.Contains(string(loggedStack), "TestPanicCapturesStackNotesSpanAndRedactsSecrets") {
		t.Fatalf("expected stack trace to include test caller, got:\n%s", loggedStack)
	}
	for _, secret := range []string{"supersecret", "tok123"} {
		if strings.Contains(loggedErr.Error(), secret) || strings.Contains(spanErr.Error(), secret) {
			t.Fatalf("secret %q leaked in panic error: logged=%q span=%q", secret, loggedErr.Error(), spanErr.Error())
		}
	}
}

func TestResponseMarshalErrorLogsAndNotesSpan(t *testing.T) {
	oldLogger := errorLogger
	t.Cleanup(func() {
		SetErrorLogger(oldLogger)
		SetServerSpanHook(nil)
	})

	var loggedName string
	var loggedErr error
	SetContextErrorLogger(func(ctx context.Context, name string, err error, stack []byte) {
		loggedName = name
		loggedErr = err
	})

	var spanStatus int
	var spanErr error
	SetServerSpanHook(func(ctx context.Context, name string, header http.Header) (context.Context, func(int, error)) {
		return ctx, func(status int, err error) {
			spanStatus = status
			spanErr = err
		}
	})

	mux := http.NewServeMux()
	Handle(mux, "BadMarshal", func(ctx context.Context, req echoReq) (float64, error) {
		return math.NaN(), nil
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewClient(WithBaseURL(srv.URL))
	_, err := CallWith[echoReq, float64](context.Background(), client, "BadMarshal", echoReq{})
	serverErr, ok := errors.AsType[*ServerError](err)
	if !ok || serverErr.Status != http.StatusInternalServerError {
		t.Fatalf("expected 500 ServerError, got %v", err)
	}
	if spanStatus != http.StatusInternalServerError || spanErr == nil {
		t.Fatalf("expected span 500 and error, got status=%d err=%v", spanStatus, spanErr)
	}
	if loggedName != "BadMarshal" || loggedErr == nil {
		t.Fatalf("expected marshal error logged, got name=%q err=%v", loggedName, loggedErr)
	}
}

type headerCountRecorder struct {
	*httptest.ResponseRecorder
	writeHeaderCalls int
}

func (r *headerCountRecorder) WriteHeader(code int) {
	r.writeHeaderCalls++
	r.ResponseRecorder.WriteHeader(code)
}

func TestStatusWriterDoubleWriteHeaderAndTracePropagatorExtract(t *testing.T) {
	rec := &headerCountRecorder{ResponseRecorder: httptest.NewRecorder()}
	sw := &statusWriter{ResponseWriter: rec}
	sw.WriteHeader(http.StatusCreated)
	sw.WriteHeader(http.StatusInternalServerError)
	if rec.writeHeaderCalls != 1 || sw.status != http.StatusCreated {
		t.Fatalf("expected single WriteHeader(201), got calls=%d status=%d", rec.writeHeaderCalls, sw.status)
	}

	type extractedKey struct{}
	SetTracePropagator(extractTestPropagator{key: extractedKey{}})
	SetServerSpanHook(nil)
	t.Cleanup(func() { SetTracePropagator(nil) })

	var gotExtracted any
	mux := http.NewServeMux()
	Handle(mux, "Extracted", func(ctx context.Context, req echoReq) (echoResp, error) {
		gotExtracted = ctx.Value(extractedKey{})
		return echoResp{Greeting: "ok"}, nil
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+Endpoint("Extracted"), strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trace-Token", "abc-999")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_ = resp.Body.Close()
	if gotExtracted != "abc-999" {
		t.Fatalf("expected extracted context value abc-999 when serverSpanHook is nil, got %v", gotExtracted)
	}
}

type extractTestPropagator struct {
	key any
}

func (p extractTestPropagator) Extract(ctx context.Context, header http.Header) context.Context {
	if val := header.Get("X-Trace-Token"); val != "" {
		return context.WithValue(ctx, p.key, val)
	}
	return ctx
}

func (p extractTestPropagator) Inject(ctx context.Context, header http.Header) {}

func TestHandlerMiddlewareAndTimeout(t *testing.T) {
	type mwKey struct{}
	var order []string

	outer := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "outer:before")
			w.Header().Set("X-Outer", "1")
			ctx := context.WithValue(r.Context(), mwKey{}, "mw-ctx")
			next.ServeHTTP(w, r.WithContext(ctx))
			order = append(order, "outer:after")
		})
	}
	inner := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			order = append(order, "inner:before")
			if r.Header.Get("X-Block") == "1" {
				writeError(w, http.StatusUnauthorized, "blocked")
				return
			}
			next.ServeHTTP(w, r)
			order = append(order, "inner:after")
		})
	}

	mux := http.NewServeMux()
	mux.Handle(Endpoint("MW"), Handler("MW", func(ctx context.Context, req echoReq) (echoResp, error) {
		order = append(order, "fn")
		val, _ := ctx.Value(mwKey{}).(string)
		return echoResp{Greeting: val + ":" + req.Name}, nil
	}, WithMiddleware(outer, inner)))

	mux.Handle(Endpoint("Slow"), Handler("Slow", func(ctx context.Context, req echoReq) (echoResp, error) {
		<-ctx.Done()
		return echoResp{}, NewStatusError(http.StatusGatewayTimeout, ctx.Err().Error())
	}, WithTimeout(25*time.Millisecond)))

	SetRequestTimeout(25 * time.Millisecond)
	t.Cleanup(func() { SetRequestTimeout(0) })

	mux.Handle(Endpoint("GlobalTimeout"), Handler("GlobalTimeout", func(ctx context.Context, req echoReq) (echoResp, error) {
		if _, ok := ctx.Deadline(); !ok {
			return echoResp{}, BadRequest("missing deadline")
		}
		return echoResp{Greeting: "has-deadline"}, nil
	}))
	mux.Handle(Endpoint("NoTimeout"), Handler("NoTimeout", func(ctx context.Context, req echoReq) (echoResp, error) {
		if _, ok := ctx.Deadline(); ok {
			return echoResp{}, BadRequest("unexpected deadline")
		}
		return echoResp{Greeting: "no-deadline"}, nil
	}, WithTimeout(0)))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewClient(WithBaseURL(srv.URL))
	resp, err := CallWith[echoReq, echoResp](context.Background(), client, "MW", echoReq{Name: "Ada"})
	if err != nil {
		t.Fatalf("MW call failed: %v", err)
	}
	if resp.Greeting != "mw-ctx:Ada" {
		t.Fatalf("greeting = %q, want mw-ctx:Ada", resp.Greeting)
	}
	wantOrder := "outer:before,inner:before,fn,inner:after,outer:after"
	if strings.Join(order, ",") != wantOrder {
		t.Fatalf("middleware order = %q, want %q", strings.Join(order, ","), wantOrder)
	}

	// Short-circuiting in inner middleware returns 401.
	blockReq, _ := http.NewRequest(http.MethodPost, srv.URL+Endpoint("MW"), strings.NewReader(`{}`))
	blockReq.Header.Set("Content-Type", "application/json")
	blockReq.Header.Set("X-Block", "1")
	blockResp, err := http.DefaultClient.Do(blockReq)
	if err != nil {
		t.Fatalf("blocked request failed: %v", err)
	}
	_ = blockResp.Body.Close()
	if blockResp.StatusCode != http.StatusUnauthorized || blockResp.Header.Get("X-Outer") != "1" {
		t.Fatalf("blocked status=%d header=%q", blockResp.StatusCode, blockResp.Header.Get("X-Outer"))
	}

	// WithTimeout cancels ctx inside fn.
	_, err = CallWith[echoReq, echoResp](context.Background(), client, "Slow", echoReq{})
	serverErr, ok := errors.AsType[*ServerError](err)
	if !ok || serverErr.Status != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 timeout error, got %v", err)
	}

	// Global SetRequestTimeout applies unless overridden with WithTimeout(0).
	globalResp, err := CallWith[echoReq, echoResp](context.Background(), client, "GlobalTimeout", echoReq{})
	if err != nil || globalResp.Greeting != "has-deadline" {
		t.Fatalf("GlobalTimeout resp=%+v err=%v", globalResp, err)
	}
	noTimeoutResp, err := CallWith[echoReq, echoResp](context.Background(), client, "NoTimeout", echoReq{})
	if err != nil || noTimeoutResp.Greeting != "no-deadline" {
		t.Fatalf("NoTimeout resp=%+v err=%v", noTimeoutResp, err)
	}
}
