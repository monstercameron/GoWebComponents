package serverfn

import (
	"context"
	"net/http"
	"sync"
)

// TracePropagator extracts and injects distributed trace context on HTTP headers.
// It mirrors ui.TracePropagator so a single adapter (see telemetry/otel) satisfies
// both. serverfn imports no tracing SDK; the hook is the only coupling.
type TracePropagator interface {
	// Extract returns a context carrying the trace context found in parseHeader.
	Extract(parseCtx context.Context, parseHeader http.Header) context.Context
	// Inject writes the trace context carried by parseCtx into parseHeader.
	Inject(parseCtx context.Context, parseHeader http.Header)
}

// ServerSpanFunc starts a server-side span for one server function call. It
// returns the context the function runs with and a finish callback that receives
// the HTTP status written to the client and the error the function returned (nil
// on success). The callback is always called exactly once.
type ServerSpanFunc func(parseCtx context.Context, parseName string, parseHeader http.Header) (context.Context, func(parseStatus int, parseErr error))

var (
	traceHookMu     sync.RWMutex
	tracePropagator TracePropagator
	serverSpanHook  ServerSpanFunc
)

// SetTracePropagator installs the propagator Call uses to inject trace context
// into outgoing requests. A nil value removes it, which is the default and leaves
// requests unchanged.
func SetTracePropagator(parsePropagator TracePropagator) {
	traceHookMu.Lock()
	tracePropagator = parsePropagator
	traceHookMu.Unlock()
}

// SetServerSpanHook installs the function Handle uses to wrap each server
// function call in a server span. A nil value removes it, which is the default.
func SetServerSpanHook(parseHook ServerSpanFunc) {
	traceHookMu.Lock()
	serverSpanHook = parseHook
	traceHookMu.Unlock()
}

// injectTraceHeaders writes trace context into parseHeader when a propagator is installed.
func injectTraceHeaders(parseCtx context.Context, parseHeader http.Header) {
	traceHookMu.RLock()
	parsePropagator := tracePropagator
	traceHookMu.RUnlock()
	if parsePropagator != nil {
		parsePropagator.Inject(parseCtx, parseHeader)
	}
}

// serverSpan tracks one in-flight server function span.
type serverSpan struct {
	writer *statusWriter
	finish func(parseStatus int, parseErr error)
	err    error
}

// statusWriter records the status code written to the client.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader records status and forwards it at most once.
func (w *statusWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Write records an implicit 200 and forwards the bytes.
func (w *statusWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

// Unwrap returns the underlying ResponseWriter for http.ResponseController.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// beginServerSpan starts a span through the installed hook and swaps the writer
// and request for traced versions. When no hook is installed (or it declines to
// start a span), it still extracts incoming trace context when a propagator is
// installed.
func beginServerSpan(w *http.ResponseWriter, r **http.Request, name string) *serverSpan {
	traceHookMu.RLock()
	hook := serverSpanHook
	propagator := tracePropagator
	traceHookMu.RUnlock()
	if hook == nil {
		if propagator != nil {
			ctx := propagator.Extract((*r).Context(), (*r).Header)
			*r = (*r).WithContext(ctx)
		}
		return nil
	}
	ctx, finish := hook((*r).Context(), name, (*r).Header)
	if finish == nil {
		if propagator != nil {
			ctx = propagator.Extract((*r).Context(), (*r).Header)
			*r = (*r).WithContext(ctx)
		}
		return nil
	}
	writer := &statusWriter{ResponseWriter: *w}
	*w = writer
	*r = (*r).WithContext(ctx)
	return &serverSpan{writer: writer, finish: finish}
}

// noteError remembers the error the function returned. It is nil-safe.
func (parseSpan *serverSpan) noteError(parseErr error) {
	if parseSpan != nil {
		parseSpan.err = parseErr
	}
}

// end finishes the span with the recorded status. It is nil-safe.
func (parseSpan *serverSpan) end() {
	if parseSpan == nil {
		return
	}
	parseStatus := parseSpan.writer.status
	if parseStatus == 0 {
		parseStatus = http.StatusOK
	}
	parseSpan.finish(parseStatus, parseSpan.err)
}
