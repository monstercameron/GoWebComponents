package interop

import (
	"context"
	"strings"
	"testing"
	"time"

	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
)

// TestBuildCookieStringStripsAttributeInjection verifies Path, Domain and
// SameSite values cannot smuggle extra directives into the cookie string.
func TestBuildCookieStringStripsAttributeInjection(parseT *testing.T) {
	parseGot := buildCookieString("k", "v", CookieOptions{
		Path:     "/a; Domain=evil.example",
		Domain:   "ok.example\r\nSet-Cookie: x=1; Secure",
		SameSite: SameSite("Lax; Domain=evil.example"),
	})
	for _, parsePart := range strings.Split(parseGot, "; ") {
		if strings.HasPrefix(parsePart, "Domain=evil") || strings.Contains(parsePart, "\n") || strings.HasPrefix(parsePart, "Set-Cookie") {
			parseT.Fatalf("attribute injection survived: %q", parseGot)
		}
	}
	if strings.Count(parseGot, "; Domain=") != 1 {
		parseT.Fatalf("expected exactly one Domain directive: %q", parseGot)
	}
	if strings.Contains(parseGot, "SameSite=") {
		parseT.Fatalf("bad SameSite survived: %q", parseGot)
	}
}

// TestSetCookieRejectsNameThatSanitizesToEmpty verifies a name made only of
// illegal bytes is rejected instead of writing "=value".
func TestSetCookieRejectsNameThatSanitizesToEmpty(parseT *testing.T) {
	if parseErr := SetCookie(";=", "v"); !IsCode(parseErr, CodeInvalid) {
		parseT.Fatalf("expected CodeInvalid, got %v", parseErr)
	}
}

// TestWorkerPoolDrainDoesNotHangWhenWorkerDisposedMidDrain verifies a queued
// request does not wait forever on a slot lost to a disposed worker once the
// pool is draining.
func TestWorkerPoolDrainDoesNotHangWhenWorkerDisposedMidDrain(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		started := make(chan struct{})
		release := make(chan struct{})
		pool, err := OpenWorkerPool(context.Background(), WorkerPoolOptions{
			Size:       1,
			QueueLimit: 1,
			OpenWorker: func(context.Context) (Worker, error) {
				return Worker{
					request: func(context.Context, string, any, func(WorkerMessage, error)) (WorkerMessage, error) {
						select {
						case started <- struct{}{}:
						default:
						}
						<-release
						return WorkerMessage{}, wrapError("Worker.Request", "t", CodeDisposed, context.Canceled)
					},
					terminate: func() error { return nil },
				}, nil
			},
		})
		if err != nil {
			s.T.Fatal(err)
		}
		done := make(chan struct{}, 2)
		for range 2 {
			go func() {
				_, _ = pool.Request(context.Background(), "t", nil, nil)
				done <- struct{}{}
			}()
		}
		<-started
		// Wait until the second request is queued on the pool before starting Drain.
		s.Wait()

		drainErr := make(chan error, 1)
		go func() { drainErr <- pool.Drain(context.Background()) }()
		s.Wait()

		close(release)
		select {
		case err := <-drainErr:
			if err != nil {
				s.T.Fatalf("Drain: %v", err)
			}
		case <-time.After(3 * time.Second):
			s.T.Fatal("Drain hung: queued request never completed after worker disposal")
		}
		<-done
		<-done
	})
}
