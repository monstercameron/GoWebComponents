package asynctest

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBubbleAdvancesFakeClockInstantly(t *testing.T) {
	wallStart := time.Now()
	Bubble(t, func(s *BubbleScope) {
		if s.T == nil {
			t.Fatal("expected BubbleScope.T to be populated")
		}
		fakeStart := time.Now()
		var woke atomic.Bool
		go func() {
			time.Sleep(10 * time.Second)
			woke.Store(true)
		}()

		s.Advance(9 * time.Second)
		if woke.Load() {
			t.Fatal("goroutine woke before 10s elapsed on fake clock")
		}

		s.Advance(1 * time.Second)
		if !woke.Load() {
			t.Fatal("goroutine did not wake after 10s elapsed on fake clock")
		}
		if elapsed := time.Since(fakeStart); elapsed != 10*time.Second {
			t.Fatalf("fake elapsed = %v, want 10s", elapsed)
		}
	})
	if wallElapsed := time.Since(wallStart); wallElapsed > 50*time.Millisecond {
		t.Fatalf("10s fake-clock sleep took %v wall time", wallElapsed)
	}
}

func TestBubbleSettleAndWaitSynchronizeGoroutines(t *testing.T) {
	Bubble(t, func(s *BubbleScope) {
		ch := make(chan int, 1)
		var state atomic.Int32

		go func() {
			v := <-ch
			state.Store(int32(v))
		}()

		s.Wait()
		if state.Load() != 0 {
			t.Fatalf("state = %d before send, want 0", state.Load())
		}

		s.Settle(func() {
			ch <- 42
		})
		if state.Load() != 42 {
			t.Fatalf("state = %d after settle, want 42", state.Load())
		}
	})
}

func TestNoGoroutineLeaksPassesOnCleanGoroutines(t *testing.T) {
	NoGoroutineLeaks(t)

	done := make(chan struct{})
	go func() {
		close(done)
	}()
	<-done

	AssertNoGoroutineLeaksNow(t)
}

func TestAssertNoGoroutineLeaksNowDetectsLeak(t *testing.T) {
	if os.Getenv("GWC_ASYNCTEST_LEAK_SUBPROCESS") == "1" {
		started := make(chan struct{})
		go func() {
			close(started)
			<-make(chan struct{})
		}()
		<-started
		// Give the child goroutine time to park on the unreachable channel receive.
		for range 64 {
			runtime.Gosched()
		}
		time.Sleep(5 * time.Millisecond)
		AssertNoGoroutineLeaksNow(t)
		return
	}

	if runtime.GOOS == "js" {
		t.Skip("subprocess leak detection check requires native OS execution")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAssertNoGoroutineLeaksNowDetectsLeak$", "-test.count=1")
	cmd.Env = append(os.Environ(), "GWC_ASYNCTEST_LEAK_SUBPROCESS=1")
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected leaked goroutine subprocess to fail, output:\n%s", output)
	}
	if !strings.Contains(string(output), "leaked goroutines detected") {
		t.Fatalf("expected leak diagnostic in output, got:\n%s", output)
	}
}
