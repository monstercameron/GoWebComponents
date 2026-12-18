package state

import "testing"

func TestSnapshotTypedAccessors(t *testing.T) {
	themeKey := NewAtomKey("test:snap:theme", "light")
	countKey := NewAtomKey("test:snap:count", 0)

	var nilSnap Snapshot
	if _, ok := nilSnap.GetAs[string]("missing"); ok {
		t.Fatal("nil Snapshot.GetAs should return false")
	}
	if _, ok := nilSnap.GetKey(themeKey); ok {
		t.Fatal("nil Snapshot.GetKey should return false")
	}
	nilSnap.SetKey(themeKey, "dark") // must not panic

	snap := Snapshot{
		"raw": "hello",
	}
	if got, ok := snap.GetAs[string]("raw"); !ok || got != "hello" {
		t.Fatalf("GetAs[string] = (%q, %v), want (hello, true)", got, ok)
	}
	if _, ok := snap.GetAs[int]("raw"); ok {
		t.Fatal("GetAs[int] on string entry should return false")
	}
	if _, ok := snap.GetAs[string]("absent"); ok {
		t.Fatal("GetAs on absent key should return false")
	}

	snap.SetKey(themeKey, "dark")
	snap.SetKey(countKey, 42)
	if got, ok := snap.GetKey(themeKey); !ok || got != "dark" {
		t.Fatalf("GetKey(themeKey) = (%q, %v), want (dark, true)", got, ok)
	}
	if got, ok := snap.GetKey(countKey); !ok || got != 42 {
		t.Fatalf("GetKey(countKey) = (%d, %v), want (42, true)", got, ok)
	}
	wrongTypeKey := NewAtomKey("test:snap:theme", 0)
	if _, ok := snap.GetKey(wrongTypeKey); ok {
		t.Fatal("GetKey with mismatched type should return false")
	}
}

func TestSignalAndComputedSignalDerive(t *testing.T) {
	count := NewSignal(2)
	doubled := count.Derive(func(n int) int { return n * 2 })
	if got := doubled.Get(); got != 4 {
		t.Fatalf("Signal.Derive initial = %d, want 4", got)
	}
	count.Set(5)
	if got := doubled.Get(); got != 10 {
		t.Fatalf("Signal.Derive after Set = %d, want 10", got)
	}
	if ids := doubled.ReactiveRegionSourceIDs(); len(ids) != 1 || ids[0] != count.ID() {
		t.Fatalf("Signal.Derive sources = %v, want [%s]", ids, count.ID())
	}

	// Chain off ComputedSignal
	formatted := doubled.Derive(func(n int) string {
		if n > 8 {
			return "high"
		}
		return "low"
	})
	if got := formatted.Get(); got != "high" {
		t.Fatalf("ComputedSignal.Derive = %q, want high", got)
	}
	count.Set(3)
	if got := formatted.Get(); got != "low" {
		t.Fatalf("ComputedSignal.Derive after source update = %q, want low", got)
	}

	// Multi-source ComputedSignal preserves all source IDs through Derive
	other := NewSignal(10)
	sum := NewComputed(func() int { return count.Get() + other.Get() }, count, other)
	label := sum.Derive(func(total int) bool { return total >= 20 })
	if ids := label.ReactiveRegionSourceIDs(); len(ids) != 2 || ids[0] != count.ID() || ids[1] != other.ID() {
		t.Fatalf("multi-source ComputedSignal.Derive sources = %v, want [%s %s]", ids, count.ID(), other.ID())
	}
	if label.Get() {
		t.Fatal("expected total 13 < 20")
	}
	other.Set(20)
	if !label.Get() {
		t.Fatal("expected total 23 >= 20")
	}

	// Nil transform funcs return zero values safely
	if got := count.Derive[int](nil).Get(); got != 0 {
		t.Fatalf("Signal.Derive(nil) = %d, want 0", got)
	}
	if got := sum.Derive[string](nil).Get(); got != "" {
		t.Fatalf("ComputedSignal.Derive(nil) = %q, want empty", got)
	}
}
