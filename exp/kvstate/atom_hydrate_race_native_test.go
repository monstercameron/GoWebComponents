//go:build !js || !wasm

package kvstate

import (
	"context"
	"testing"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/state"
	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// gatedLoadBackend blocks Load until released so a Set can land mid-hydration.
type gatedLoadBackend struct {
	externalAtomBackend
	parseGate chan struct{}
}

// Load waits for the gate, then reports the stored row.
func (parseBackend *gatedLoadBackend) Load(parseCtx context.Context, parseKey string) (Record, bool, error) {
	select {
	case <-parseBackend.parseGate:
	case <-parseCtx.Done():
		return Record{}, false, parseCtx.Err()
	}
	return parseBackend.externalAtomBackend.Load(parseCtx, parseKey)
}

// TestBindAtomSetBeforeHydrationWinsAndPersists pins that a Set made while the
// initial load is still pending is neither overwritten by the stored value nor
// dropped: it is persisted after the stored version, so it outranks the row.
func TestBindAtomSetBeforeHydrationWinsAndPersists(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	name := parseT.Name()
	var atom state.Atom[int]
	if _, err := ui.RenderToString(ui.CreateElement(func() ui.Node {
		atom = state.UseAtom(name, 1)
		return nil
	})); err != nil {
		parseT.Fatal(err)
	}

	asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		backend := &gatedLoadBackend{
			externalAtomBackend: externalAtomBackend{
				parseRecord: Record{Key: "k", Value: []byte("5"), Version: 3},
				isFound:     true,
				parseSaved:  make(chan Record, 4),
			},
			parseGate: make(chan struct{}),
		}
		bound := BindAtom(ctx, atom, "k", Options{Name: name, Backend: backend, ExternalInvalidation: true, Strategy: Immediate{}})

		bound.Set(9) // lands before the gate opens: engine not yet published
		close(backend.parseGate)

		select {
		case record := <-backend.parseSaved:
			if string(record.Value) != "9" || record.Version != 4 {
				s.T.Fatalf("persisted %q at version %d, want \"9\" at version 4", record.Value, record.Version)
			}
		case <-time.After(2 * time.Second):
			s.T.Fatal("a Set made during hydration was never persisted")
		}
		s.Wait()
		if bound.Loading() {
			s.T.Fatal("binding never finished loading")
		}
		if got := bound.Get(); got != 9 {
			s.T.Fatalf("atom = %d after hydration, want the local write 9 (stored 5 must not overwrite it)", got)
		}
	})
}

// TestBindAtomCancelReleasesGoroutines pins that cancelling a binding's context
// tears down its hydrate, write and cross-tab watcher goroutines.
func TestBindAtomCancelReleasesGoroutines(parseT *testing.T) {
	asynctest.NoGoroutineLeaks(parseT)
	for i := range 10 {
		name := parseT.Name() + string(rune('a'+i))
		var atom state.Atom[int]
		if _, err := ui.RenderToString(ui.CreateElement(func() ui.Node {
			atom = state.UseAtom(name, 0)
			return nil
		})); err != nil {
			parseT.Fatal(err)
		}

		asynctest.Bubble(parseT, func(s *asynctest.BubbleScope) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			backend := &externalAtomBackend{parseRecord: Record{Key: "k", Version: 1}, parseSaved: make(chan Record, 4)}
			bound := BindAtom(ctx, atom, "k", Options{Name: name, Backend: backend, ExternalInvalidation: true, Strategy: Immediate{}})
			s.Wait()
			if bound.Loading() {
				s.T.Fatal("binding never finished loading")
			}
			bound.Set(i + 1)
			<-backend.parseSaved
			cancel()
			s.Wait()
		})
	}
}
