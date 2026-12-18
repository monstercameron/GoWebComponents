package runtime

import (
	"bytes"
	"context"
	"errors"
	goRuntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/monstercameron/GoWebComponents/v8/internal/telemetryredaction"
)

func TestFiberSizeRemainsBounded(t *testing.T) {
	size := unsafe.Sizeof(Fiber{})
	if size > 264 {
		t.Fatalf("unsafe.Sizeof(Fiber{}) = %d, want <= 264", size)
	}
}

func TestRenderPhaseConvergencePanicCaughtByErrorBoundary(t *testing.T) {
	ClearDiagnostics()
	defer ClearDiagnostics()

	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	boundaryType := NewErrorBoundaryType()
	convergingPanicker := func() *Element {
		step, setStep := GoUseState(rt, 0)
		if step() == 0 {
			setStep(1)
			return CreateElement("span", nil, "step-0")
		}
		panic("convergence-boom")
	}

	tree := CreateElement(boundaryType, map[string]any{
		"errorFallback": func(err error, reset func()) *Element {
			return CreateElement("div", map[string]any{"id": "fb"}, "caught:"+err.Error())
		},
	}, CreateElement(convergingPanicker, nil))

	rt.Render(tree, container)
	flushScheduledWork(scheduler)

	if got := testContainerText(adapter, container); !strings.Contains(got, "caught:convergence-boom") {
		t.Fatalf("rendered text = %q, want caught:convergence-boom", got)
	}
}

func TestRenderPhaseConvergenceSuspensionCaughtByAsyncBoundary(t *testing.T) {
	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	done := make(chan struct{})
	defer close(done)

	convergingSuspender := func() *Element {
		step, setStep := GoUseState(rt, 0)
		if step() == 0 {
			setStep(1)
			return CreateElement("span", nil, "step-0")
		}
		SuspendUntil(done, "convergence-wait")
		return CreateElement("span", nil, "unreachable")
	}

	tree := CreateElement(AsyncBoundaryNodeType, map[string]any{
		"fallback": CreateElement("span", nil, "loading-convergence"),
		"content":  CreateElement(convergingSuspender, nil),
	})

	rt.Render(tree, container)
	flushScheduledWork(scheduler)

	if got := testContainerText(adapter, container); !strings.Contains(got, "loading-convergence") {
		t.Fatalf("rendered text = %q, want loading-convergence", got)
	}
}

func TestErrorBoundaryCircuitBreakerTripsAndEscalates(t *testing.T) {
	ClearDiagnostics()
	ClearLogs()
	defer ClearDiagnostics()
	defer ClearLogs()

	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	outerType := NewErrorBoundaryType()
	innerType := NewErrorBoundaryType()

	alwaysPanics := func() *Element {
		panic("storm-boom")
	}

	var resetCalls atomic.Int32
	tree := CreateElement(outerType, map[string]any{
		"errorFallback": func(err error, reset func()) *Element {
			return CreateElement("div", nil, "outer-caught:"+err.Error())
		},
	}, CreateElement(innerType, map[string]any{
		"onError": func(err error) {
			resetCalls.Add(1)
		},
		"errorFallback": func(err error, reset func()) *Element {
			if resetCalls.Load() <= int32(maxConsecutiveBoundaryRecoveries+1) {
				reset()
			}
			return CreateElement("div", nil, "inner-caught:"+err.Error())
		},
	}, CreateElement(alwaysPanics, nil)))

	rt.Render(tree, container)
	flushScheduledWork(scheduler)

	if got := testContainerText(adapter, container); !strings.Contains(got, "outer-caught:storm-boom") {
		t.Fatalf("expected outer boundary to catch escalated storm (resets=%d children=%d diags=%+v), got %q", resetCalls.Load(), len(adapter.GetChildren(container)), GetDiagnostics(), got)
	}

	foundBreakerDiag := false
	for _, diag := range GetDiagnostics() {
		if diag.Severity == DiagnosticError && strings.Contains(diag.Message, "exceeded") && strings.Contains(diag.Message, "consecutive recoveries") {
			foundBreakerDiag = true
			break
		}
	}
	if !foundBreakerDiag {
		t.Fatalf("expected DiagnosticError for tripped boundary breaker, got %+v", GetDiagnostics())
	}
}

func TestErrorBoundaryCircuitBreakerEscalatesToTerminalReportWithoutOuterBoundary(t *testing.T) {
	ClearDiagnostics()
	ClearLogs()
	defer ClearDiagnostics()
	defer ClearLogs()

	var mu sync.Mutex
	var reports []PanicReport
	prevOpts := CurrentUnhandledPanicLoggingOptions()
	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: true,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})
	defer ConfigureUnhandledPanicLogging(prevOpts)

	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	boundaryType := NewErrorBoundaryType()
	alwaysPanics := func() *Element {
		panic("terminal-storm-boom")
	}

	tree := CreateElement(boundaryType, map[string]any{
		"errorFallback": func(err error, reset func()) *Element {
			reset()
			return CreateElement("div", nil, "fallback")
		},
	}, CreateElement(alwaysPanics, nil))

	rt.Render(tree, container)
	flushScheduledWork(scheduler)

	mu.Lock()
	defer mu.Unlock()
	if len(reports) == 0 {
		t.Fatal("expected terminal PanicReport when breaker trips without outer boundary")
	}
	if !strings.Contains(reports[len(reports)-1].Summary, "terminal-storm-boom") {
		t.Fatalf("unexpected terminal report summary: %+v", reports[len(reports)-1])
	}
}

func TestErrorBoundaryCircuitBreakerResetsAfterCleanCommit(t *testing.T) {
	ClearDiagnostics()
	defer ClearDiagnostics()

	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	boundaryType := NewErrorBoundaryType()
	shouldPanic := true
	flakyChild := func(props map[string]any) *Element {
		_ = props
		if shouldPanic {
			panic("transient-boom")
		}
		return CreateElement("span", nil, "healthy")
	}

	var resetFn func()
	renderWithKey := func(resetKey int, attempt int) *Element {
		return CreateElement(boundaryType, map[string]any{
			"resetKeys": []any{resetKey},
			"errorFallback": func(err error, reset func()) *Element {
				resetFn = reset
				return CreateElement("div", nil, "fb:"+err.Error())
			},
		}, CreateElement(flakyChild, map[string]any{"attempt": attempt}))
	}

	// Trip 6 failures (below limit of 10), resetting each time.
	rt.Render(renderWithKey(0, 0), container)
	flushScheduledWork(scheduler)
	for i := 1; i <= 6; i++ {
		if resetFn == nil {
			t.Fatalf("expected reset callback at iteration %d", i)
		}
		resetFn()
		flushScheduledWork(scheduler)
	}

	// Now commit cleanly without error so the counter resets to zero.
	shouldPanic = false
	if resetFn != nil {
		resetFn()
		flushScheduledWork(scheduler)
	}
	if got := testContainerText(adapter, container); !strings.Contains(got, "healthy") {
		t.Fatalf("expected clean render after recovery, got %q", got)
	}

	// Trigger 6 more consecutive failures; if the counter had not reset, 6+6=12 > 10 would have tripped.
	shouldPanic = true
	for i := 1; i <= 6; i++ {
		rt.Render(renderWithKey(i, i), container)
		flushScheduledWork(scheduler)
	}
	if got := testContainerText(adapter, container); !strings.Contains(got, "fb:transient-boom") {
		t.Fatalf("expected inner boundary to stay active after clean reset, got %q", got)
	}
}

func TestInvokeBoundaryOnErrorCapturesStackOnPanic(t *testing.T) {
	ClearDiagnostics()
	defer ClearDiagnostics()

	rt := &Runtime{}
	boundary := &Fiber{
		typeOf: NewErrorBoundaryType(),
		props: map[string]any{
			"onError": func(error) {
				panic("onerror-kaboom")
			},
		},
	}
	rt.invokeBoundaryOnError(boundary, errors.New("child-err"))

	diags := GetDiagnostics()
	if len(diags) == 0 {
		t.Fatal("expected diagnostic when onError panics")
	}
	msg := diags[len(diags)-1].Message
	if !strings.Contains(msg, "onerror-kaboom") || !strings.Contains(msg, "goroutine ") {
		t.Fatalf("expected panic message and debug.Stack() in diagnostic, got %q", msg)
	}
}

func TestAsyncBoundaryUnmountCancelsWatcherGoroutine(t *testing.T) {
	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	neverDone := make(chan struct{})
	suspendingChild := func() *Element {
		SuspendUntil(neverDone, "pending-forever")
		return CreateElement("span", nil, "done")
	}

	// Warm up runtime/scheduler baseline goroutine count.
	rt.Render(CreateElement("div", nil, "idle"), container)
	flushScheduledWork(scheduler)
	goRuntime.Gosched()
	baseline := goRuntime.NumGoroutine()

	// Mount multiple suspended AsyncBoundaries.
	const boundaryCount = 4
	children := make([]any, 0, boundaryCount)
	for range boundaryCount {
		children = append(children, CreateElement(AsyncBoundaryNodeType, map[string]any{
			"fallback": CreateElement("span", nil, "loading"),
			"content":  CreateElement(suspendingChild, nil),
		}))
	}
	rt.Render(CreateElement("div", nil, children...), container)
	flushScheduledWork(scheduler)

	if got := goRuntime.NumGoroutine(); got < baseline+boundaryCount {
		t.Fatalf("expected at least %d watcher goroutines parked, baseline=%d current=%d", boundaryCount, baseline, got)
	}

	// Unmount all AsyncBoundaries while neverDone remains open.
	rt.Render(CreateElement("div", nil, "unmounted"), container)
	flushScheduledWork(scheduler)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		goRuntime.Gosched()
		if goRuntime.NumGoroutine() <= baseline {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("leaked async boundary watcher goroutines after unmount: baseline=%d current=%d", baseline, goRuntime.NumGoroutine())
}

func TestCommitEffectAndCleanupPanicContextAccuracy(t *testing.T) {
	ClearDiagnostics()
	ClearLogs()
	defer ClearDiagnostics()
	defer ClearLogs()

	var mu sync.Mutex
	var reports []PanicReport
	prevOpts := CurrentUnhandledPanicLoggingOptions()
	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: true,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})
	defer ConfigureUnhandledPanicLogging(prevOpts)

	adapter := newTestDOMAdapter()
	scheduler := newTestScheduler()
	rt := NewRuntime(Config{DOMAdapter: adapter, Scheduler: scheduler})
	container := adapter.CreateElement("div")

	failingEffectComp := func() *Element {
		GoUseEffect(func() func() {
			panic("effect-boom")
		})
		return CreateElement("span", nil, "fx")
	}

	rt.Render(CreateElement(failingEffectComp, nil), container)
	flushScheduledWork(scheduler)

	mu.Lock()
	if len(reports) == 0 {
		mu.Unlock()
		t.Fatal("expected effect panic report")
	}
	lastEffectReport := reports[len(reports)-1]
	reports = reports[:0]
	mu.Unlock()
	if lastEffectReport.Phase != PanicPhaseEffect {
		t.Fatalf("effect panic phase = %q, want %q", lastEffectReport.Phase, PanicPhaseEffect)
	}
	if !strings.Contains(lastEffectReport.Path, "func") && lastEffectReport.Subject == "" {
		t.Fatalf("expected non-empty component context in effect report: %+v", lastEffectReport)
	}

	failingCleanupComp := func() *Element {
		GoUseEffect(func() func() {
			return func() {
				panic("cleanup-boom")
			}
		})
		return CreateElement("span", nil, "cln")
	}

	rt.Render(CreateElement(failingCleanupComp, nil), container)
	flushScheduledWork(scheduler)
	rt.Render(CreateElement("div", nil, "replaced"), container)
	flushScheduledWork(scheduler)

	mu.Lock()
	if len(reports) == 0 {
		mu.Unlock()
		t.Fatal("expected cleanup panic report")
	}
	lastCleanupReport := reports[len(reports)-1]
	mu.Unlock()
	if lastCleanupReport.Phase != PanicPhaseCleanup {
		t.Fatalf("cleanup panic phase = %q, want %q", lastCleanupReport.Phase, PanicPhaseCleanup)
	}
}

func TestPanicSecretScrubbingAndNewRuntimePreservesGlobalHooks(t *testing.T) {
	ClearDiagnostics()
	ClearLogs()
	defer ClearDiagnostics()
	defer ClearLogs()

	var mu sync.Mutex
	var reports []PanicReport
	prevOpts := CurrentUnhandledPanicLoggingOptions()
	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: false,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})
	defer ConfigureUnhandledPanicLogging(prevOpts)

	// NewRuntime with unset logging options must NOT clobber existing global hooks.
	_ = NewRuntime(Config{DOMAdapter: newTestDOMAdapter()})
	gotOpts := CurrentUnhandledPanicLoggingOptions()
	if gotOpts.HideRawPanicOutput {
		t.Fatal("expected NewRuntime(Config{}) not to clobber HideRawPanicOutput=false")
	}
	if gotOpts.OnReport == nil {
		t.Fatal("expected NewRuntime(Config{}) not to clobber global OnReport hook")
	}

	// Verify telemetryredaction + inline secret scrubbing (Bearer, API key, DSN password).
	prevRedaction := telemetryredaction.Current()
	telemetryredaction.Configure(telemetryredaction.Policy{Fields: []string{"correlation_id"}})
	defer telemetryredaction.Configure(prevRedaction)

	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: true,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})

	secretPanic := "auth failed Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret.sig key=sk-proj-supersecretkey12345 dsn=postgres://dbuser:s3cr3tpass@db.internal:5432/prod"
	_, _ = FinalizeUnhandledPanicContext("runtime", PanicPhaseDeferred, "worker", "Worker", []string{"Worker"}, secretPanic)

	mu.Lock()
	if len(reports) == 0 {
		mu.Unlock()
		t.Fatal("expected panic report")
	}
	report := reports[len(reports)-1]
	mu.Unlock()

	for _, forbidden := range []string{"eyJhbGciOiJIUzI1NiJ9", "sk-proj-supersecretkey12345", "s3cr3tpass"} {
		if strings.Contains(report.Summary, forbidden) || strings.Contains(report.Formatted, forbidden) {
			t.Fatalf("secret %q leaked into panic report: summary=%q formatted=%q", forbidden, report.Summary, report.Formatted)
		}
	}
	if !strings.Contains(report.Summary, "postgres://dbuser:[redacted]@db.internal:5432/prod") {
		t.Fatalf("expected scrubbed DSN in summary, got %q", report.Summary)
	}
	for _, entry := range GetLogs() {
		if strings.Contains(entry.Message, "s3cr3tpass") || strings.Contains(entry.Message, "sk-proj-supersecretkey12345") {
			t.Fatalf("secret leaked into runtime logs: %q", entry.Message)
		}
	}

	// Verify additive CorrelationID/TraceID/SpanID fields redact via telemetryredaction.
	redactedReport := redactPanicReport(PanicReport{
		CorrelationID: "corr-secret-1",
		TraceID:       "4bf92f3577b34da6a3ce929d0e0e4736",
		SpanID:        "00f067aa0ba902b7",
	})
	if redactedReport.CorrelationID != "[redacted]" {
		t.Fatalf("expected telemetryredaction to redact CorrelationID, got %q", redactedReport.CorrelationID)
	}
	if redactedReport.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || redactedReport.SpanID != "00f067aa0ba902b7" {
		t.Fatalf("unexpected TraceID/SpanID mutation: %+v", redactedReport)
	}

	// Verify ShowRawPanicOutput: true re-panics a reportedPanic marker so ContainPanic never double-reports.
	mu.Lock()
	reports = reports[:0]
	mu.Unlock()
	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: false,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})
	func() {
		defer RecoverContainedPanic("dom", "wrapped callback")
		_, _ = FinalizeUnhandledPanicContext("runtime", PanicPhaseEvent, "Btn", "Btn", []string{"Btn"}, "raw-rethrow-boom")
	}()
	mu.Lock()
	reportCount := len(reports)
	mu.Unlock()
	if reportCount != 1 {
		t.Fatalf("expected exactly 1 panic report when ShowRawPanicOutput=true unwinds into RecoverContainedPanic, got %d", reportCount)
	}
}

func TestStreamingSSRFallbackIsolationAndRedactedBoundaryPanic(t *testing.T) {
	ClearDiagnostics()
	ClearLogs()
	defer ClearDiagnostics()
	defer ClearLogs()

	var mu sync.Mutex
	var reports []PanicReport
	prevOpts := CurrentUnhandledPanicLoggingOptions()
	ConfigureUnhandledPanicLogging(PanicLoggingOptions{
		HideRawPanicOutput: true,
		OnReport: func(report PanicReport) {
			mu.Lock()
			reports = append(reports, report)
			mu.Unlock()
		},
	})
	defer ConfigureUnhandledPanicLogging(prevOpts)

	// 1. ErrorFallback partial HTML must not leak if errorFallback itself panics,
	// and onError panic must emit a diagnostic.
	panickingFallbackChild := CreateElement(func() *Element {
		panic("fallback-inner-boom")
	}, nil)
	failingChild := CreateElement(func() *Element {
		panic("primary-boom")
	}, nil)

	root := CreateElement(NewErrorBoundaryType(), map[string]any{
		"fallback": CreateElement("span", nil, "outer-recovered"),
	}, CreateElement(NewErrorBoundaryType(), map[string]any{
		"onError": func(error) {
			panic("stream-onerror-boom")
		},
		"errorFallback": func(err error, reset func()) *Element {
			return CreateElement("section", nil, "PARTIAL-FALLBACK-LEAK", panickingFallbackChild)
		},
	}, failingChild))

	var out bytes.Buffer
	if err := RenderToStream(context.Background(), &out, root, SSRStreamOptions{}); err != nil {
		t.Fatalf("RenderToStream: %v", err)
	}
	html := out.String()
	if html != "<span>outer-recovered</span>" {
		t.Fatalf("expected clean outer fallback without partial leak, got %q", html)
	}
	if strings.Contains(html, "PARTIAL-FALLBACK-LEAK") {
		t.Fatalf("streaming SSR leaked partial errorFallback HTML: %q", html)
	}

	foundOnErrorDiag := false
	for _, diag := range GetDiagnostics() {
		if strings.Contains(diag.Message, "stream-onerror-boom") {
			foundOnErrorDiag = true
			break
		}
	}
	if !foundOnErrorDiag {
		t.Fatalf("expected diagnostic for panicking streaming SSR onError, got %+v", GetDiagnostics())
	}

	// 2. Boundary panic with secret DSN during deferred stream resolution must be
	// contained, scrubbed in SSRStreamChunk.Err, and carry component breadcrumbs.
	done := make(chan struct{})
	secretStreamComp := CreateElement(func() *Element {
		SuspendUntil(done, "wait")
		panic("connect failed postgres://svc:topsecret99@db.local:5432/app Bearer tok_secret_abc")
	}, nil)
	asyncTree := CreateElement("main", nil, CreateElement(AsyncBoundaryNodeType, map[string]any{
		"content":  secretStreamComp,
		"fallback": CreateElement("span", nil, "loading"),
	}))

	chunks := make(chan SSRStreamChunk, 4)
	errs := make(chan error, 1)
	go func() {
		var buf bytes.Buffer
		errs <- RenderToStream(context.Background(), &buf, asyncTree, SSRStreamOptions{
			OnChunk: func(chunk SSRStreamChunk) {
				chunks <- chunk
			},
		})
	}()

	shell := <-chunks
	if shell.Kind != SSRStreamChunkShell {
		t.Fatalf("expected shell chunk first, got %+v", shell)
	}
	close(done)

	streamErr := <-errs
	if streamErr == nil {
		t.Fatal("expected RenderToStream to return sanitized error from panicking boundary")
	}
	if strings.Contains(streamErr.Error(), "topsecret99") || strings.Contains(streamErr.Error(), "tok_secret_abc") {
		t.Fatalf("secret leaked in streaming boundary error: %v", streamErr)
	}
	if !strings.Contains(streamErr.Error(), "[redacted]") {
		t.Fatalf("expected [redacted] marker in streaming boundary error: %v", streamErr)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reports) == 0 {
		t.Fatal("expected PanicReport from panicking streaming boundary")
	}
	lastReport := reports[len(reports)-1]
	if len(lastReport.ComponentStack) == 0 {
		t.Fatalf("expected component breadcrumbs on streaming boundary PanicReport, got %+v", lastReport)
	}
}

func testContainerText(adapter DOMAdapter, node DOMNode) string {
	_ = adapter
	return textFromNode(node)
}
