// Package asynctest provides deterministic concurrency and goroutine-leak
// helpers built on Go's testing/synctest and runtime/pprof packages.
package asynctest

import (
	"bytes"
	"runtime/pprof"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const emptyGoroutineLeakHeader = "goroutineleak profile: total 0"

// BubbleScope exposes synchronization and fake-clock controls inside Bubble.
type BubbleScope struct {
	// T is the testing handle bound to the active synctest bubble.
	T *testing.T
}

// Wait blocks until every other goroutine in the bubble is durably blocked.
func (s *BubbleScope) Wait() {
	if s != nil && s.T != nil {
		s.T.Helper()
	}
	synctest.Wait()
}

// Advance moves the bubble's fake clock forward by d and waits for goroutines
// in the bubble to settle.
func (s *BubbleScope) Advance(d time.Duration) {
	if s != nil && s.T != nil {
		s.T.Helper()
	}
	time.Sleep(d)
	synctest.Wait()
}

// Settle invokes fn and waits for all goroutines in the bubble to become
// durably blocked or exit.
func (s *BubbleScope) Settle(fn func()) {
	if s != nil && s.T != nil {
		s.T.Helper()
	}
	if fn != nil {
		fn()
	}
	synctest.Wait()
}

// Bubble runs fn inside an isolated testing/synctest bubble with a fake clock.
func Bubble(t *testing.T, fn func(*BubbleScope)) {
	if t == nil || fn == nil {
		return
	}
	t.Helper()
	synctest.Test(t, func(bubbleT *testing.T) {
		bubbleT.Helper()
		fn(&BubbleScope{T: bubbleT})
	})
}

// NoGoroutineLeaks registers a t.Cleanup check that fails the test if any
// leaked goroutines are reported by the goroutineleak profile.
func NoGoroutineLeaks(t testing.TB) {
	if t == nil {
		return
	}
	t.Helper()
	t.Cleanup(func() {
		t.Helper()
		AssertNoGoroutineLeaksNow(t)
	})
}

// AssertNoGoroutineLeaksNow fails t immediately if the goroutineleak profile
// reports any leaked goroutines.
func AssertNoGoroutineLeaksNow(t testing.TB) {
	if t == nil {
		return
	}
	t.Helper()
	report, err := collectGoroutineLeaks()
	if err != nil {
		t.Fatalf("asynctest: read goroutineleak profile: %v", err)
		return
	}
	if report != "" {
		t.Fatalf("asynctest: leaked goroutines detected:\n%s", report)
		return
	}
}

// collectGoroutineLeaks inspects the goroutineleak pprof profile at debug=1 so
// only leaked goroutines are reported.
func collectGoroutineLeaks() (string, error) {
	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		return "", nil
	}
	var buf bytes.Buffer
	// debug=1 writes only leaked goroutines; debug>=2 dumps all goroutines.
	if err := prof.WriteTo(&buf, 1); err != nil {
		return "", err
	}
	report := strings.TrimSpace(buf.String())
	if report == "" {
		return "", nil
	}
	if strings.TrimSpace(strings.TrimPrefix(report, emptyGoroutineLeakHeader)) == "" {
		return "", nil
	}
	return report, nil
}
