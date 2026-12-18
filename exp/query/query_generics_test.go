package query

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCacheGenericMethodsAndMap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := &fakeClock{t: time.Date(2026, time.May, 1, 10, 0, 0, 0, time.UTC)}
		cache := NewWithConfig(Config{
			StaleTime:  time.Minute,
			MaxEntries: 4,
			Now:        clk.now,
		})

		// SetTyped + Snapshot + PeekAs
		cache.SetTyped("user/1", "Ada")
		if got, ok := cache.PeekAs[string]("user/1"); !ok || got != "Ada" {
			t.Fatalf("PeekAs[string] = (%q, %v), want (Ada, true)", got, ok)
		}
		if _, ok := cache.PeekAs[int]("user/1"); ok {
			t.Fatal("PeekAs[int] should return false on type mismatch")
		}
		if _, ok := cache.PeekAs[string]("missing"); ok {
			t.Fatal("PeekAs on missing key should return false")
		}
		snap := cache.Snapshot[string]("user/1")
		if snap.Status != StatusSuccess || snap.Data != "Ada" {
			t.Fatalf("Snapshot = %+v, want success Ada", snap)
		}

		// Result.Map on success preserves metadata
		mapped := snap.Map(func(name string) int { return len(name) })
		if mapped.Status != StatusSuccess || mapped.Data != 3 || !mapped.UpdatedAt.Equal(snap.UpdatedAt) {
			t.Fatalf("Result.Map = %+v, want Data=3 StatusSuccess", mapped)
		}
		if nilFnMapped := snap.Map(func(name string) int { return len(name) }); nilFnMapped.Data != 3 {
			t.Fatalf("unexpected mapped data %d", nilFnMapped.Data)
		}
		if nilFnRes := Result[string].Map[int](snap, nil); nilFnRes.Data != 0 || nilFnRes.Status != StatusSuccess {
			t.Fatalf("Result.Map(nil) = %+v, want zero Data with StatusSuccess", nilFnRes)
		}
		idleRes := cache.Snapshot[string]("absent")
		called := false
		idleMapped := idleRes.Map(func(s string) int {
			called = true
			return len(s)
		})
		if called || idleMapped.Status != StatusIdle || idleMapped.Data != 0 {
			t.Fatalf("Result.Map on idle called=%v res=%+v", called, idleMapped)
		}

		// Cache.Fetch
		var fetchCalls atomic.Int32
		res := cache.Fetch("count", func() (int, error) {
			fetchCalls.Add(1)
			return 42, nil
		})
		if res.Status != StatusSuccess || res.Data != 42 || fetchCalls.Load() != 1 {
			t.Fatalf("Cache.Fetch = %+v calls=%d", res, fetchCalls.Load())
		}
		resHit := cache.Fetch("count", func() (int, error) {
			fetchCalls.Add(1)
			return 99, nil
		})
		if resHit.Data != 42 || fetchCalls.Load() != 1 {
			t.Fatalf("Cache.Fetch fresh hit = %+v calls=%d", resHit, fetchCalls.Load())
		}

		// Cache.SWR
		clk.advance(2 * time.Minute)
		var swrUpdated atomic.Bool
		swrRes := cache.SWR("count", func() (int, error) {
			return 77, nil
		}, func(next Result[int]) {
			if next.Data == 77 && next.Status == StatusSuccess {
				swrUpdated.Store(true)
			}
		})
		if !swrRes.Stale || !swrRes.Fetching || swrRes.Data != 42 {
			t.Fatalf("Cache.SWR initial = %+v, want stale=true fetching=true data=42", swrRes)
		}
		synctest.Wait()
		if !swrUpdated.Load() {
			t.Fatal("Cache.SWR did not invoke onUpdate")
		}

		// Cache.Mutate success and rollback
		mutOK := cache.Mutate("count", 80, func() (int, error) { return 81, nil })
		if mutOK.Status != StatusSuccess || mutOK.Data != 81 || mutOK.Err != nil {
			t.Fatalf("Cache.Mutate success = %+v", mutOK)
		}
		boom := errors.New("save failed")
		mutFail := cache.Mutate("count", 900, func() (int, error) { return 0, boom })
		if !errors.Is(mutFail.Err, boom) || mutFail.Data != 81 {
			t.Fatalf("Cache.Mutate rollback = %+v, want Data=81 Err=boom", mutFail)
		}

		// Cache.MutateAsync
		var settled Result[int]
		release := make(chan struct{})
		cache.MutateAsync("count", 500, func() (int, error) {
			<-release
			return 505, nil
		}, func(r Result[int]) {
			settled = r
		})
		if immediate := cache.Snapshot[int]("count"); immediate.Data != 500 {
			t.Fatalf("MutateAsync immediate snapshot = %+v, want optimistic 500", immediate)
		}
		close(release)
		synctest.Wait()
		if settled.Data != 505 || settled.Status != StatusSuccess {
			t.Fatalf("MutateAsync settled = %+v, want 505 success", settled)
		}
	})
}

func TestNewWithConfigDefaultsAndBounds(t *testing.T) {
	// Zero Config uses DefaultMaxEntries and time.Now
	zeroCache := NewWithConfig(Config{})
	if zeroCache.maxEntries != DefaultMaxEntries || zeroCache.now == nil || zeroCache.staleTime != 0 {
		t.Fatalf("unexpected zero Config cache fields: max=%d stale=%v", zeroCache.maxEntries, zeroCache.staleTime)
	}

	// Bounded cache evicts oldest
	bounded := NewWithConfig(Config{MaxEntries: 2})
	bounded.SetTyped("a", 1)
	bounded.SetTyped("b", 2)
	bounded.SetTyped("c", 3)
	if len(bounded.Keys()) != 2 {
		t.Fatalf("bounded cache kept %d keys, want 2", len(bounded.Keys()))
	}

	// Negative MaxEntries disables bound
	unbounded := NewWithConfig(Config{MaxEntries: -1})
	for i := range DefaultMaxEntries + 5 {
		unbounded.SetTyped("k-"+itoaTest(i), i)
	}
	if len(unbounded.Keys()) != DefaultMaxEntries+5 {
		t.Fatalf("unbounded cache dropped entries: got %d", len(unbounded.Keys()))
	}
}
