//go:build !js || !wasm

package kvstate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/state"
	asynctest "github.com/monstercameron/GoWebComponents/v8/testkit/async"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

type externalAtomBackend struct {
	parseMutex  sync.Mutex
	parseRecord Record
	isFound     bool
	parseSaved  chan Record
}

// Load returns controllable live records and tombstones.
func (parseBackend *externalAtomBackend) Load(context.Context, string) (Record, bool, error) {
	parseBackend.parseMutex.Lock()
	defer parseBackend.parseMutex.Unlock()
	return parseBackend.parseRecord, parseBackend.isFound, nil
}

// Save records asynchronous writes for deterministic assertions.
func (parseBackend *externalAtomBackend) Save(_ context.Context, parseRecord Record) error {
	parseBackend.parseSaved <- parseRecord
	return nil
}

// Delete is unused by these binding tests.
func (parseBackend *externalAtomBackend) Delete(context.Context, string) error { return nil }

// Keys is unused by these binding tests.
func (parseBackend *externalAtomBackend) Keys(context.Context) ([]string, error) { return nil, nil }

// setRecord controls the next invalidation result.
func (parseBackend *externalAtomBackend) setRecord(parseRecord Record, isFound bool) {
	parseBackend.parseMutex.Lock()
	defer parseBackend.parseMutex.Unlock()
	parseBackend.parseRecord, parseBackend.isFound = parseRecord, isFound
}

// TestBindAtomExternalTombstoneAndCancellation exercises real binding lifecycle and versions.
func TestBindAtomExternalTombstoneAndCancellation(parseTest *testing.T) {
	asynctest.NoGoroutineLeaks(parseTest)
	name := parseTest.Name()
	var atom state.Atom[int]
	if _, err := ui.RenderToString(ui.CreateElement(func() ui.Node {
		atom = state.UseAtom(name, 4)
		return nil
	})); err != nil {
		parseTest.Fatal(err)
	}

	asynctest.Bubble(parseTest, func(s *asynctest.BubbleScope) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		backend := &externalAtomBackend{parseRecord: Record{Key: "a", Version: 8}, parseSaved: make(chan Record, 4)}
		bound := BindAtom(ctx, atom, "a", Options{Name: name, Backend: backend, ExternalInvalidation: true, Conflict: Versioned{}, Strategy: Immediate{}})

		s.Wait()
		hubsMu.Lock()
		hub := externalHubs[name]
		hubsMu.Unlock()
		if hub == nil || bound.Loading() {
			s.T.Fatal("binding never subscribed")
		}

		bound.Set(9)
		select {
		case record := <-backend.parseSaved:
			if record.Version != 9 {
				s.T.Fatalf("recreation version = %d", record.Version)
			}
		case <-time.After(time.Second):
			s.T.Fatal("no persisted write")
		}
		backend.setRecord(Record{Key: "a", Version: 7}, false)
		Invalidate(name)
		if bound.Get() != 9 {
			s.T.Fatal("stale tombstone reset local value")
		}
		backend.setRecord(Record{Key: "a", Version: 10}, false)
		Invalidate(name)
		if bound.Get() != 4 {
			s.T.Fatal("new tombstone did not reset initial value")
		}
		cancel()
		s.Wait()
		bound.Set(77)
		if bound.Get() != 4 {
			s.T.Fatal("cancelled binding changed atom")
		}
		hubsMu.Lock()
		hub = externalHubs[name]
		hubsMu.Unlock()
		if hub != nil {
			s.T.Fatal("cancelled binding retained watcher")
		}
	})
}
