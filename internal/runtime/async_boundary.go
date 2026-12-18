package runtime

import (
	"fmt"

	"github.com/monstercameron/GoWebComponents/v8/internal/errcode"
)

// Suspension describes render-time async work that should be retried after Done closes.
type Suspension struct {
	Reason string
	Done   <-chan struct{}
}

// Error returns the suspension reason.
func (parseS *Suspension) Error() string {
	if parseS == nil || parseS.Reason == "" {
		return "render suspended"
	}
	return parseS.Reason
}

// NewSuspension creates a render suspension payload.
func NewSuspension(parseDone <-chan struct{}, parseReason string) *Suspension {
	if parseReason == "" {
		parseReason = "render suspended"
	}
	return &Suspension{Reason: parseReason, Done: parseDone}
}

// SuspendUntil interrupts the current render until done closes.
func SuspendUntil(parseDone <-chan struct{}, parseReason string) {
	if doneChannelClosed(parseDone) {
		return
	}
	panic(NewSuspension(parseDone, parseReason))
}

// AsSuspension returns a suspension payload when recovered carries one.
func AsSuspension(parseRecovered any) (*Suspension, bool) {
	switch parseTyped := parseRecovered.(type) {
	case *Suspension:
		return parseTyped, parseTyped != nil
	case Suspension:
		parseCopy := parseTyped
		return &parseCopy, true
	default:
		return nil, false
	}
}

// doneChannelClosed reports whether a completion channel has already resolved.
func doneChannelClosed(parseDone <-chan struct{}) bool {
	if parseDone == nil {
		return false
	}
	select {
	case <-parseDone:
		return true
	default:
		return false
	}
}

// suspensionResolved reports whether a suspension can be retried immediately.
func suspensionResolved(parseSuspension *Suspension) bool {
	if parseSuspension == nil {
		return false
	}
	return doneChannelClosed(parseSuspension.Done)
}

// findNearestAsyncBoundary is a core package helper.
func findNearestAsyncBoundary(parseSource *Fiber) *Fiber {
	for parseFiber := parseSource; parseFiber != nil; parseFiber = parseFiber.parent {
		if _, parseOk := parseFiber.typeOf.(*AsyncBoundaryElementType); parseOk {
			return parseFiber
		}
	}
	return nil
}

// recoverAsyncBoundarySuspension records a suspension on the nearest async boundary.
func (parseRt *Runtime) recoverAsyncBoundarySuspension(parseSource *Fiber, parseSuspension *Suspension) (*Fiber, bool) {
	parseBoundary := findNearestAsyncBoundary(parseSource)
	if parseBoundary == nil || parseSuspension == nil {
		return nil, false
	}

	parseRt.setAsyncBoundarySuspension(parseBoundary, parseSuspension)
	parseRt.subscribeAsyncBoundary(parseBoundary, parseSuspension)
	parseRt.renderAsyncBoundaryChildren(parseBoundary)
	if parseBoundary.child != nil {
		return parseBoundary.child, true
	}
	return parseRt.getNextUnitOfWork(parseBoundary), true
}

// setAsyncBoundarySuspension stores pending suspension state on both fiber generations.
func (parseRt *Runtime) setAsyncBoundarySuspension(parseBoundary *Fiber, parseSuspension *Suspension) {
	if parseBoundary == nil {
		return
	}
	if parseSuspension != nil && parseSuspension.Done != nil &&
		parseBoundary.getAsyncWait() == parseSuspension.Done &&
		parseRt.hasActiveAsyncBoundaryStop(parseBoundary) {
		cold := parseBoundary.ensureCold()
		cold.asyncSuspension = parseSuspension
		if parseBoundary.alternate != nil {
			parseBoundary.alternate.ensureCold().asyncSuspension = parseSuspension
		}
		return
	}
	parseRt.stopAsyncBoundaryWatch(parseBoundary)
	cold := parseBoundary.ensureCold()
	cold.asyncSuspension = parseSuspension
	cold.asyncWait = nil
	if parseBoundary.alternate != nil {
		altCold := parseBoundary.alternate.ensureCold()
		altCold.asyncSuspension = parseSuspension
		altCold.asyncWait = nil
	}
}

// clearAsyncBoundarySuspension clears pending suspension state on both fiber generations.
func (parseRt *Runtime) clearAsyncBoundarySuspension(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	parseRt.stopAsyncBoundaryWatch(parseBoundary)
	if parseBoundary.cold != nil {
		parseBoundary.cold.asyncSuspension = nil
		parseBoundary.cold.asyncWait = nil
	}
	if parseBoundary.alternate != nil && parseBoundary.alternate.cold != nil {
		parseBoundary.alternate.cold.asyncSuspension = nil
		parseBoundary.alternate.cold.asyncWait = nil
	}
}

// recordAsyncBoundaryStop associates a watcher stop channel with a boundary
// fiber pair so it survives bailout cold-block resets.
func (parseRt *Runtime) recordAsyncBoundaryStop(parseBoundary *Fiber, parseStop chan struct{}) {
	if parseRt == nil || parseBoundary == nil || parseStop == nil {
		return
	}
	if parseRt.asyncBoundaryStops == nil {
		parseRt.asyncBoundaryStops = make(map[*Fiber]chan struct{})
	}
	parseRt.asyncBoundaryStops[parseBoundary] = parseStop
	if parseBoundary.alternate != nil {
		parseRt.asyncBoundaryStops[parseBoundary.alternate] = parseStop
	}
}

// resolveAsyncBoundaryStop returns the active watcher stop channel for a
// boundary fiber or its alternate generation.
func (parseRt *Runtime) resolveAsyncBoundaryStop(parseBoundary *Fiber) chan struct{} {
	if parseBoundary == nil {
		return nil
	}
	if parseStop := parseBoundary.getAsyncStop(); parseStop != nil {
		return parseStop
	}
	if parseBoundary.alternate != nil {
		if parseStop := parseBoundary.alternate.getAsyncStop(); parseStop != nil {
			return parseStop
		}
	}
	if parseRt != nil && parseRt.asyncBoundaryStops != nil {
		if parseStop := parseRt.asyncBoundaryStops[parseBoundary]; parseStop != nil {
			return parseStop
		}
		if parseBoundary.alternate != nil {
			if parseStop := parseRt.asyncBoundaryStops[parseBoundary.alternate]; parseStop != nil {
				return parseStop
			}
		}
	}
	return nil
}

// hasActiveAsyncBoundaryStop reports whether an unclosed stop channel is
// registered for the boundary fiber.
func (parseRt *Runtime) hasActiveAsyncBoundaryStop(parseBoundary *Fiber) bool {
	parseStop := parseRt.resolveAsyncBoundaryStop(parseBoundary)
	if parseStop == nil {
		return false
	}
	select {
	case <-parseStop:
		return false
	default:
		return true
	}
}

// syncAsyncBoundaryStop propagates an active stop channel onto the current
// fiber generation when clonePreservedCold omitted it during bailout/reuse.
func (parseRt *Runtime) syncAsyncBoundaryStop(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	parseStop := parseRt.resolveAsyncBoundaryStop(parseBoundary)
	if parseStop == nil {
		return
	}
	if parseBoundary.getAsyncStop() == nil {
		parseBoundary.ensureCold().asyncStop = parseStop
	}
	if parseBoundary.alternate != nil && parseBoundary.alternate.getAsyncStop() == nil {
		parseBoundary.alternate.ensureCold().asyncStop = parseStop
	}
	parseRt.recordAsyncBoundaryStop(parseBoundary, parseStop)
}

// stopAsyncBoundaryWatch closes any active watcher stop channel for a boundary
// fiber and clears all references so watcher goroutines never leak on unmount
// or suspension replacement.
func (parseRt *Runtime) stopAsyncBoundaryWatch(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	var parseFirst, parseSecond chan struct{}
	if parseBoundary.cold != nil {
		parseFirst = parseBoundary.cold.asyncStop
		parseBoundary.cold.asyncStop = nil
	}
	if parseBoundary.alternate != nil && parseBoundary.alternate.cold != nil {
		parseSecond = parseBoundary.alternate.cold.asyncStop
		parseBoundary.alternate.cold.asyncStop = nil
	}
	var parseThird, parseFourth chan struct{}
	if parseRt != nil && parseRt.asyncBoundaryStops != nil {
		parseThird = parseRt.asyncBoundaryStops[parseBoundary]
		delete(parseRt.asyncBoundaryStops, parseBoundary)
		if parseBoundary.alternate != nil {
			parseFourth = parseRt.asyncBoundaryStops[parseBoundary.alternate]
			delete(parseRt.asyncBoundaryStops, parseBoundary.alternate)
		}
	}
	for _, parseCh := range [4]chan struct{}{parseFirst, parseSecond, parseThird, parseFourth} {
		if parseCh == nil {
			continue
		}
		select {
		case <-parseCh:
		default:
			close(parseCh)
		}
	}
}

// subscribeAsyncBoundary schedules a boundary retry when a suspension resolves.
//
// Each suspended boundary gets a single watcher goroutine that selects on both
// the suspension's Done channel and the boundary's asyncStop cancellation
// channel, exiting immediately when the boundary unmounts or replaces its
// suspension.
func (parseRt *Runtime) subscribeAsyncBoundary(parseBoundary *Fiber, parseSuspension *Suspension) {
	if parseRt == nil || parseBoundary == nil || parseSuspension == nil || parseSuspension.Done == nil {
		return
	}
	if parseBoundary.getAsyncWait() == parseSuspension.Done && parseRt.hasActiveAsyncBoundaryStop(parseBoundary) {
		parseRt.syncAsyncBoundaryStop(parseBoundary)
		return
	}
	parseRt.stopAsyncBoundaryWatch(parseBoundary)
	parseStop := make(chan struct{})
	parseCold := parseBoundary.ensureCold()
	parseCold.asyncWait = parseSuspension.Done
	parseCold.asyncStop = parseStop
	if parseBoundary.alternate != nil {
		parseAltCold := parseBoundary.alternate.ensureCold()
		parseAltCold.asyncWait = parseSuspension.Done
		parseAltCold.asyncStop = parseStop
	}
	parseRt.recordAsyncBoundaryStop(parseBoundary, parseStop)
	go func(parseDone <-chan struct{}, parseCancel <-chan struct{}, parseTarget *Fiber) {
		select {
		case <-parseDone:
			select {
			case <-parseCancel:
				return
			default:
			}
			parseRt.ScheduleUpdateForFiberWithOrigin(parseTarget, "async-suspense")
		case <-parseCancel:
			return
		}
	}(parseSuspension.Done, parseStop, parseBoundary)
}

// asyncBoundaryCapturedSuspension returns the active suspension for a boundary.
func asyncBoundaryCapturedSuspension(parseFiber *Fiber) *Suspension {
	if parseFiber == nil {
		return nil
	}
	if suspension := parseFiber.getAsyncSuspension(); suspension != nil {
		return suspension
	}
	if parseFiber.alternate != nil {
		return parseFiber.alternate.getAsyncSuspension()
	}
	return nil
}

// renderAsyncBoundaryChildren renders explicit async states or normal content.
func (parseRt *Runtime) renderAsyncBoundaryChildren(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	parseRt.syncAsyncBoundaryStop(parseBoundary)

	if parseErr, _ := parseBoundary.props["error"].(error); parseErr != nil {
		parseRt.reconcileChildren(parseBoundary, asyncBoundaryFallbackChildren(parseBoundary, parseErr))
		return
	}

	if parsePending, _ := parseBoundary.props["pending"].(bool); parsePending {
		parseRt.reconcileChildren(parseBoundary, asyncBoundaryFallbackChildren(parseBoundary, nil))
		return
	}

	if parseSuspension := asyncBoundaryCapturedSuspension(parseBoundary); parseSuspension != nil {
		if suspensionResolved(parseSuspension) {
			parseRt.clearAsyncBoundarySuspension(parseBoundary)
		} else {
			parseRt.subscribeAsyncBoundary(parseBoundary, parseSuspension)
			parseRt.reconcileChildren(parseBoundary, asyncBoundaryFallbackChildren(parseBoundary, nil))
			return
		}
	}

	if parseContent := asyncBoundaryContent(parseBoundary); parseContent != nil {
		parseChildren := [1]any{parseContent}
		parseRt.reconcileChildren(parseBoundary, parseChildren[:])
		return
	}

	parseRt.clearAsyncBoundarySuspension(parseBoundary)
	parseRt.reconcileChildren(parseBoundary, emptyChildren)
}

// asyncBoundaryFallbackChildren returns the fallback node list for a boundary.
func asyncBoundaryFallbackChildren(parseBoundary *Fiber, parseErr error) []any {
	if parseBoundary == nil || parseBoundary.props == nil {
		return emptyChildren
	}
	if parseErr != nil {
		if parseFallbackFn, _ := parseBoundary.props["errorFallback"].(func(error) *Element); parseFallbackFn != nil {
			return singleElementChild(safeAsyncBoundaryFallback(parseFallbackFn, parseErr))
		}
	}
	if parseFallback, _ := parseBoundary.props["fallback"].(*Element); parseFallback != nil {
		return singleElementChild(parseFallback)
	}
	return emptyChildren
}

// safeAsyncBoundaryFallback isolates fallback callback panics from suspension handling.
func safeAsyncBoundaryFallback(parseFallback func(error) *Element, parseErr error) (parseElement *Element) {
	defer func() {
		if parseRecovered := recover(); parseRecovered != nil {
			panic(errcode.New(errcode.RuntimeAsyncFallbackPanic, fmt.Sprintf("async boundary fallback panic: %v (the errorFallback callback must not panic)", parseRecovered)))
		}
	}()
	return parseFallback(parseErr)
}

// singleElementChild wraps one element for reconciliation.
func singleElementChild(parseElement *Element) []any {
	if parseElement == nil {
		return emptyChildren
	}
	parseChildren := [1]any{parseElement}
	return parseChildren[:]
}

// asyncBoundaryContent returns the configured content node.
func asyncBoundaryContent(parseBoundary *Fiber) *Element {
	if parseBoundary == nil {
		return nil
	}
	if parseContent, _ := parseBoundary.props["content"].(*Element); parseContent != nil {
		return parseContent
	}
	parseChildren := getFiberChildren(parseBoundary)
	if len(parseChildren) == 0 {
		return nil
	}
	parseContent, _ := parseChildren[0].(*Element)
	return parseContent
}
