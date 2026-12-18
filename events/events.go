// Package events provides a typed in-app publish/subscribe fan-out bus with
// component-lifecycle-tied subscriptions for the GoWebComponents framework.
//
// Every topic is a plain string key. Subscribers are typed via generics; a
// subscriber registered for type T on topic "foo" only receives publications
// of type T on that same topic — mismatched types are silently skipped.
//
// The package works without a running render loop (unit-testable on native Go)
// and compiles for both native and GOOS=js GOARCH=wasm targets.
package events

import (
	"iter"
	"sync"
	"sync/atomic"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// ---------------------------------------------------------------------------
// Internal registry
// ---------------------------------------------------------------------------

// entry holds one subscriber in the per-topic list.
type entry struct {
	id      uint64
	deliver func(parseValue any)
}

// topicState is the mutable state kept per topic string.
type topicState struct {
	mu      sync.Mutex
	entries []entry
	// dead marks a state evicted from the registry by the last unsubscribe;
	// holders of a stale pointer must retry stateFor instead of using it.
	dead      bool
	hasLast   bool
	lastValue any
}

// globalRegistry is the process-wide topic registry. Keys are topic strings,
// values are *topicState.
var globalRegistry sync.Map

// globalIDCounter generates monotonically increasing subscriber IDs.
var globalIDCounter atomic.Uint64

var (
	panicHandlerMu sync.RWMutex
	panicHandler   func(topic string, recovered any)
)

// SetPanicHandler registers an optional callback invoked whenever a topic
// subscriber panics during Publish or replay. Passing nil restores the default
// framework crash containment report.
func SetPanicHandler(handler func(topic string, recovered any)) {
	panicHandlerMu.Lock()
	panicHandler = handler
	panicHandlerMu.Unlock()
}

func reportSubscriberPanic(topic string, recovered any) {
	panicHandlerMu.RLock()
	handler := panicHandler
	panicHandlerMu.RUnlock()
	if handler != nil {
		defer func() {
			if inner := recover(); inner != nil {
				runtime.ContainPanic("events", runtime.PanicPhaseEvent, "events.PanicHandler/"+topic, inner)
			}
		}()
		handler(topic, recovered)
		return
	}
	runtime.ContainPanic("events", runtime.PanicPhaseEvent, "events.Publish/"+topic, recovered)
}

// AllTopics returns an iterator over currently active topic names in the registry.
func AllTopics() iter.Seq[string] {
	return func(yield func(string) bool) {
		globalRegistry.Range(func(key, _ any) bool {
			if name, ok := key.(string); ok {
				return yield(name)
			}
			return true
		})
	}
}

// ClearTopic removes a subscriber-less topic's retained replay state from the
// registry. If subscribers are still attached, ClearTopic clears only the
// retained last value without disrupting active subscriptions.
func ClearTopic(topic string) {
	loaded, ok := globalRegistry.Load(topic)
	if !ok {
		return
	}
	st := loaded.(*topicState)
	st.mu.Lock()
	st.hasLast = false
	st.lastValue = nil
	if len(st.entries) == 0 && !st.dead {
		st.dead = true
		globalRegistry.CompareAndDelete(topic, st)
	}
	st.mu.Unlock()
}

// nextID returns the next unique subscriber ID.
func nextID() uint64 {
	return globalIDCounter.Add(1)
}

// stateFor returns the existing *topicState for a topic or creates one.
func stateFor(parseTopic string) *topicState {
	parseLoaded, _ := globalRegistry.LoadOrStore(parseTopic, &topicState{})
	return parseLoaded.(*topicState)
}

// ---------------------------------------------------------------------------
// TopicOption
// ---------------------------------------------------------------------------

// TopicOption is a functional option accepted by UseTopic.
type TopicOption struct {
	parseReplayLast bool
}

// WithReplayLast returns a TopicOption that causes a new subscriber to
// immediately receive the most recently published value on its topic, if one
// has been retained.
//
// Retention lifetime: Publish records the last value on the topic's registry
// state, and that state persists as long as the topic has an entry in the
// registry. A value published BEFORE any subscriber exists is retained and
// WILL be replayed to the first WithReplayLast subscriber (see
// TestLateSubscriberWithReplayLast). Retention ends only when the LAST
// subscriber unsubscribes: that clears the registry entry and drops the
// retained value, so a subscriber that arrives after a full subscribe/
// unsubscribe cycle replays only values published after the topic was
// re-created.
//
// Retention caveat (unbounded for dynamic topic names): because a value
// published to a subscriber-less topic is retained, publishing to many
// distinct, never-subscribed topic strings (e.g. "user:"+id) retains one
// small state per distinct topic for the process lifetime. Prefer a bounded
// set of static topic names; a bounded/TTL retention policy for subscriber-
// less topics is a deferred enhancement.
//
// Ordering caveat (concurrent publish): the replay value is delivered just
// after the subscriber is registered, without holding the topic lock across
// the handler (so a re-entrant handler cannot deadlock). A Publish that races
// in that narrow window can therefore deliver a newer value before the replay
// of the older one. Replay ordering is exact when subscription and publishing
// are not concurrent (always true on the single-threaded wasm target).
func WithReplayLast() TopicOption {
	return TopicOption{parseReplayLast: true}
}

// ---------------------------------------------------------------------------
// Core API (works without a render loop; unit-test directly)
// ---------------------------------------------------------------------------

// Subscribe registers parseHandler to receive every future value published on
// parseTopic whose type matches T. It returns an unsubscribe function; calling
// it removes the handler and, when the last subscriber leaves, clears the
// internal registry entry for that topic.
//
// Subscribe is goroutine-safe. The handler is invoked synchronously from
// Publish; a panicking handler is contained so it cannot stop delivery to
// sibling subscribers.
func Subscribe[T any](parseTopic string, parseHandler func(T)) (parseUnsubscribe func()) {
	return subscribeInternal(parseTopic, parseHandler, false)
}

// subscribeInternal is the shared implementation used by Subscribe and
// UseTopic. parseReplay controls whether the last published value is
// delivered immediately.
func subscribeInternal[T any](parseTopic string, parseHandler func(T), parseReplay bool) (parseUnsubscribe func()) {
	parseID := nextID()

	// isActive flips to false the moment this subscription is cancelled, so a handler removed by
	// an earlier handler of the same Publish (or by a component unmount) is not invoked from the
	// already-taken delivery snapshot.
	var isActive atomic.Bool
	isActive.Store(true)

	parseWrapper := func(parseValue any) {
		if !isActive.Load() {
			return
		}
		parseTyped, parseOk := parseValue.(T)
		if !parseOk {
			return
		}
		// Contain and report panics so one bad subscriber cannot stop fan-out or fail silently.
		defer func() {
			if recovered := recover(); recovered != nil {
				reportSubscriberPanic(parseTopic, recovered)
			}
		}()
		parseHandler(parseTyped)
	}

	var parseState *topicState
	var parseDoReplay bool
	var parseReplayValue any
	for {
		parseState = stateFor(parseTopic)
		parseState.mu.Lock()
		if parseState.dead {
			// A concurrent last-unsubscribe evicted this state between our
			// stateFor and the lock; retry against a fresh registry entry.
			parseState.mu.Unlock()
			continue
		}
		parseState.entries = append(parseState.entries, entry{id: parseID, deliver: parseWrapper})
		// Capture replay snapshot while holding the lock so we see a consistent
		// last value.
		parseDoReplay = parseReplay && parseState.hasLast
		parseReplayValue = parseState.lastValue
		parseState.mu.Unlock()
		break
	}

	if parseDoReplay {
		parseWrapper(parseReplayValue)
	}

	return func() {
		isActive.Store(false)
		parseState.mu.Lock()
		parsePrev := parseState.entries
		parseNext := make([]entry, 0, len(parsePrev))
		for _, parseE := range parsePrev {
			if parseE.id != parseID {
				parseNext = append(parseNext, parseE)
			}
		}
		parseState.entries = parseNext
		if len(parseState.entries) == 0 && !parseState.dead {
			// Last subscriber left: clear the registry entry (the documented
			// contract) so dynamically named topics cannot leak state — and
			// drop the retained lastValue with it. CompareAndDelete only
			// removes THIS state, never a fresh one racing in under the topic.
			parseState.dead = true
			globalRegistry.CompareAndDelete(parseTopic, parseState)
		}
		parseState.mu.Unlock()
	}
}

// Publish delivers parseValue to every subscriber currently registered on
// parseTopic whose handler type matches T. Delivery order matches registration
// order. A panicking subscriber is contained; other subscribers still receive
// the value. Publish is goroutine-safe.
func Publish[T any](parseTopic string, parseValue T) {
	var stackBuf [4]entry
	var snapshot []entry
	for {
		parseState := stateFor(parseTopic)
		parseState.mu.Lock()
		if parseState.dead {
			parseState.mu.Unlock()
			continue
		}
		// Record the last value for WithReplayLast subscribers.
		parseState.hasLast = true
		parseState.lastValue = parseValue
		// Snapshot the subscriber list so we release the lock before calling
		// handlers (handlers may themselves call Subscribe/Publish). Use a
		// small stack buffer for the common <=4 subscriber case to avoid a heap allocation.
		n := len(parseState.entries)
		if n <= len(stackBuf) {
			snapshot = stackBuf[:n]
		} else {
			snapshot = make([]entry, n)
		}
		copy(snapshot, parseState.entries)
		parseState.mu.Unlock()
		break
	}

	for _, entryItem := range snapshot {
		entryItem.deliver(parseValue)
	}
}

// ---------------------------------------------------------------------------
// TopicHandle
// ---------------------------------------------------------------------------

// TopicHandle is returned by UseTopic and lets the caller publish values on
// the topic it was created for.
type TopicHandle[T any] struct {
	parseTopic string
}

// Topic returns the topic name this handle publishes to, for logging and comparison.
func (parseH TopicHandle[T]) Topic() string { return parseH.parseTopic }

// Publish delivers parseValue to all subscribers currently registered on the
// topic this handle was created for.
func (parseH TopicHandle[T]) Publish(parseValue T) {
	Publish[T](parseH.parseTopic, parseValue)
}

// ---------------------------------------------------------------------------
// Hook API (component-lifecycle-tied)
// ---------------------------------------------------------------------------

// UseTopic wires a typed pub/sub subscription to a component's lifetime via
// UseEffect. When parseHandler is non-nil the subscription is established
// during the effect phase and automatically removed when the component
// unmounts or when parseTopic changes. Pass nil for a publish-only component.
// Zero or more TopicOption values fine-tune subscription behaviour.
//
// UseTopic returns a TopicHandle whose Publish method sends values on the
// topic. Because UseEffect is a no-op on native (non-wasm) builds,
// UseTopic's subscription side is also a no-op on native; use the core
// Subscribe/Publish functions directly in unit tests.
func UseTopic[T any](parseTopic string, parseHandler func(T), parseOptions ...TopicOption) TopicHandle[T] {
	parseReplay := false
	for _, parseOpt := range parseOptions {
		if parseOpt.parseReplayLast {
			parseReplay = true
		}
	}

	ui.UseEffect(func() func() {
		if parseHandler == nil {
			return nil
		}
		parseUnsub := subscribeInternal(parseTopic, parseHandler, parseReplay)
		return parseUnsub
	}, parseTopic)

	return TopicHandle[T]{parseTopic: parseTopic}
}

// ---------------------------------------------------------------------------
// Test helper (unexported, same package)
// ---------------------------------------------------------------------------

// subscriberCount returns the number of handlers currently registered for
// parseTopic. It is intended for use in package tests to assert that
// unsubscribe leaves no leaked entries.
func subscriberCount(parseTopic string) int {
	parseLoaded, parseOk := globalRegistry.Load(parseTopic)
	if !parseOk {
		return 0
	}
	parseState := parseLoaded.(*topicState)
	parseState.mu.Lock()
	parseCount := len(parseState.entries)
	parseState.mu.Unlock()
	return parseCount
}
