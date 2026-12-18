package agentbridge

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
)

// TestMountConcurrentReservationNeverOverlaps pins the TOCTOU fix: when many
// bridge.mount commands race on the same id, the factory must never run for two
// callers at the same time (regression: the existence check and the factory
// call were not under the same lock, so concurrent mounts both passed the check
// and both rendered, orphaning the first). Note the factory returns nil here so
// each attempt rolls back the reservation and the next caller may retry — that
// serialization is exactly the property under test: retries are sequential, not
// overlapping.
func TestMountConcurrentReservationNeverOverlaps(t *testing.T) {
	asynctest.NoGoroutineLeaks(t)
	writeActivateAgentMode(t)

	var active atomic.Int32
	var maxActive atomic.Int32
	RegisterMountComponent("RaceWidget", func(map[string]any) *runtime.Element {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(time.Millisecond) // widen the window so an overlap would be observed
		active.Add(-1)
		return nil
	})
	writeMountReleaseReservation("race-1")

	payload := json.RawMessage(`{"id":"race-1","component":"RaceWidget","selector":"#x"}`)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-start
			_, _ = writeHandleMount(payload)
		})
	}
	close(start)
	wg.Wait()

	if got := maxActive.Load(); got > 1 {
		t.Fatalf("factory ran for %d callers simultaneously; the mount reservation must serialize to 1", got)
	}
	writeMountReleaseReservation("race-1")
}
