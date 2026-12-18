package runtime

import (
	"fmt"
	"runtime/debug"
)

const maxConsecutiveBoundaryRecoveries = 10

// ErrorBoundaryType marks runtime-recognized error-boundary elements.
type ErrorBoundaryType struct{}

// NewErrorBoundaryType creates a marker type recognized by the runtime as an error boundary.
func NewErrorBoundaryType() *ErrorBoundaryType {
	return &ErrorBoundaryType{}
}

type PanicPhase string

type boundaryPhase = PanicPhase

const (
	PanicPhaseRender    PanicPhase = "render"
	PanicPhaseEffect    PanicPhase = "effect"
	PanicPhaseCleanup   PanicPhase = "cleanup"
	PanicPhaseEvent     PanicPhase = "event"
	PanicPhaseLoader    PanicPhase = "loader"
	PanicPhaseHydration PanicPhase = "hydration"
	PanicPhaseStartup   PanicPhase = "startup"
	PanicPhaseDeferred  PanicPhase = "deferred"
	PanicPhaseSSR       PanicPhase = "ssr"
	PanicPhaseAsync     PanicPhase = "async"

	boundaryPhaseRender  boundaryPhase = PanicPhaseRender
	boundaryPhaseEffect  boundaryPhase = PanicPhaseEffect
	boundaryPhaseCleanup boundaryPhase = PanicPhaseCleanup
	boundaryPhaseEvent   boundaryPhase = PanicPhaseEvent
)

// boundaryCapturedError is a core package helper.
func boundaryCapturedError(parseFiber *Fiber) error {
	if parseFiber == nil {
		return nil
	}
	if err := parseFiber.getBoundaryError(); err != nil {
		return err
	}
	if parseFiber.alternate != nil {
		return parseFiber.alternate.getBoundaryError()
	}
	return nil
}

// recoverBoundaryError is a core package helper.
func (parseRt *Runtime) recoverBoundaryError(parseSource *Fiber, parseRecovered any, parsePhase boundaryPhase) (*Fiber, bool) {
	parseBoundary := findNearestErrorBoundary(parseSource)
	if parseBoundary == nil {
		// A second effect or cleanup failure under a boundary that has already
		// caught one in this flush still belongs to that boundary: its
		// children have not been swapped for the fallback yet.
		parseBoundary = parseRt.findPendingRecoveryBoundary(parseSource, parsePhase)
		if parseBoundary == nil {
			return nil, false
		}
		parseExtra := normalizeBoundaryError(parseRecovered)
		parseRt.invokeBoundaryOnError(parseBoundary, parseExtra)
		ReportDiagnosticWithContext(
			"runtime",
			DiagnosticWarning,
			fmt.Sprintf("error boundary already recovering; additional %s failure: %v", parsePhase, parseExtra),
			diagnosticPathWithSource(parseSource),
			diagnosticComponentStack(parseSource),
		)
		return parseBoundary, true
	}

	parseErr := normalizeBoundaryError(parseRecovered)
	parseCount := boundaryRecoveryCount(parseBoundary) + 1
	if parseCount > maxConsecutiveBoundaryRecoveries {
		ReportDiagnosticWithContext(
			"runtime",
			DiagnosticError,
			fmt.Sprintf("error boundary exceeded %d consecutive recoveries; escalating %s failure: %v", maxConsecutiveBoundaryRecoveries, parsePhase, parseErr),
			diagnosticPathWithSource(parseSource),
			diagnosticComponentStack(parseSource),
		)
		if parseBoundary.parent != nil {
			return parseRt.recoverBoundaryError(parseBoundary.parent, parseRecovered, parsePhase)
		}
		return nil, false
	}
	parseRt.setBoundaryRecoveryCount(parseBoundary, parseCount, true)
	parseRt.setBoundaryError(parseBoundary, parseErr, string(parsePhase))
	parseRt.invokeBoundaryOnError(parseBoundary, parseErr)
	ReportDiagnosticWithContext(
		"runtime",
		DiagnosticWarning,
		fmt.Sprintf("error boundary caught %s failure: %v", parsePhase, parseErr),
		diagnosticPathWithSource(parseSource),
		diagnosticComponentStack(parseSource),
	)

	if parsePhase == boundaryPhaseRender {
		parseRt.renderBoundaryChildren(parseBoundary)
		parseRt.pruneReusedBoundaryFallbackDeletions(parseBoundary)
		if parseBoundary.child != nil {
			return parseBoundary.child, true
		}
		return parseRt.getNextUnitOfWork(parseBoundary), true
	}

	parseRt.requestBoundaryRecovery(parseBoundary)
	parseRt.effectErroredBoundaries = append(parseRt.effectErroredBoundaries, parseBoundary)
	return parseBoundary, true
}

// ageEffectErroredBoundaries retires the effect-failure records one commit after
// they were made: the recovery commit tears down the failed children (whose
// cleanups can still throw) and then the records have done their job.
func (parseRt *Runtime) ageEffectErroredBoundaries() {
	if len(parseRt.effectErroredBoundaries) == 0 {
		return
	}
	if parseRt.isEffectErroredAged {
		parseRt.effectErroredBoundaries = parseRt.effectErroredBoundaries[:0]
		parseRt.isEffectErroredAged = false
		return
	}
	parseRt.isEffectErroredAged = true
}

// findPendingRecoveryBoundary returns the nearest ancestor boundary that caught
// an effect or cleanup failure and has not yet rendered its fallback. Render
// failures never match: a failing fallback must escape to the outer boundary.
func (parseRt *Runtime) findPendingRecoveryBoundary(parseSource *Fiber, parsePhase boundaryPhase) *Fiber {
	if len(parseRt.effectErroredBoundaries) == 0 || parsePhase == boundaryPhaseRender {
		return nil
	}
	for parseFiber := parseSource; parseFiber != nil; parseFiber = parseFiber.parent {
		if _, parseOk := parseFiber.typeOf.(*ErrorBoundaryType); !parseOk {
			continue
		}
		for _, parsePending := range parseRt.effectErroredBoundaries {
			if parsePending == parseFiber || parsePending == parseFiber.alternate {
				return parseFiber
			}
		}
	}
	return nil
}

// normalizeBoundaryError is a core package helper.
func normalizeBoundaryError(parseRecovered any) error {
	if parseErr, parseOk := parseRecovered.(error); parseOk {
		return parseErr
	}
	return fmt.Errorf("%v", parseRecovered)
}

// findNearestErrorBoundary is a core package helper.
func findNearestErrorBoundary(parseSource *Fiber) *Fiber {
	for parseFiber := parseSource; parseFiber != nil; parseFiber = parseFiber.parent {
		if _, parseOk := parseFiber.typeOf.(*ErrorBoundaryType); !parseOk {
			continue
		}
		if boundaryCapturedError(parseFiber) != nil {
			continue
		}
		return parseFiber
	}
	return nil
}

// setBoundaryError is a core package helper.
func (parseRt *Runtime) setBoundaryError(parseBoundary *Fiber, parseErr error, parsePhase string) {
	if parseBoundary == nil {
		return
	}
	cold := parseBoundary.ensureCold()
	cold.boundaryError = parseErr
	cold.boundaryPhase = parsePhase
	if parseBoundary.alternate != nil {
		altCold := parseBoundary.alternate.ensureCold()
		altCold.boundaryError = parseErr
		altCold.boundaryPhase = parsePhase
	}
}

// clearBoundaryError is a core package helper.
func (parseRt *Runtime) clearBoundaryError(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	if parseBoundary.cold != nil {
		parseBoundary.cold.boundaryError = nil
		parseBoundary.cold.boundaryPhase = ""
	}
	if parseBoundary.alternate != nil && parseBoundary.alternate.cold != nil {
		parseBoundary.alternate.cold.boundaryError = nil
		parseBoundary.alternate.cold.boundaryPhase = ""
	}
}

// boundaryRecoveryCount returns the highest recorded consecutive recovery
// count across a boundary fiber and its alternate generation.
func boundaryRecoveryCount(parseFiber *Fiber) int {
	if parseFiber == nil {
		return 0
	}
	parseCount := parseFiber.getBoundaryRecoveryCount()
	if parseFiber.alternate != nil {
		if parseAltCount := parseFiber.alternate.getBoundaryRecoveryCount(); parseAltCount > parseCount {
			parseCount = parseAltCount
		}
	}
	return parseCount
}

// boundaryRecoveredThisPass reports whether either fiber generation caught a
// boundary error during the current render/commit pass.
func boundaryRecoveredThisPass(parseFiber *Fiber) bool {
	if parseFiber == nil {
		return false
	}
	if parseFiber.hasBoundaryRecoveredThisPass() {
		return true
	}
	return parseFiber.alternate != nil && parseFiber.alternate.hasBoundaryRecoveredThisPass()
}

// setBoundaryRecoveryCount updates the consecutive recovery count and pass
// recovery marker across both generations of an error boundary fiber.
func (parseRt *Runtime) setBoundaryRecoveryCount(parseBoundary *Fiber, parseCount int, isRecoveredThisPass bool) {
	if parseBoundary == nil {
		return
	}
	if parseCount == 0 && !isRecoveredThisPass && parseBoundary.cold == nil && (parseBoundary.alternate == nil || parseBoundary.alternate.cold == nil) {
		return
	}
	if parseCount > 0 || isRecoveredThisPass || parseBoundary.cold != nil {
		parseCold := parseBoundary.ensureCold()
		parseCold.boundaryRecoveryCount = parseCount
		parseCold.boundaryRecoveredThisPass = isRecoveredThisPass
	}
	if parseBoundary.alternate != nil && (parseCount > 0 || isRecoveredThisPass || parseBoundary.alternate.cold != nil) {
		parseAltCold := parseBoundary.alternate.ensureCold()
		parseAltCold.boundaryRecoveryCount = parseCount
		parseAltCold.boundaryRecoveredThisPass = isRecoveredThisPass
	}
}

// resetCleanBoundaryRecoveryCounts resets consecutive recovery counters on
// boundaries that committed cleanly (render, DOM commit, and effects) with no
// error caught in the pass.
func (parseRt *Runtime) resetCleanBoundaryRecoveryCounts() {
	if parseRt == nil || len(parseRt.pendingCleanBoundaries) == 0 {
		return
	}
	for _, parseBoundary := range parseRt.pendingCleanBoundaries {
		if parseBoundary == nil {
			continue
		}
		if boundaryCapturedError(parseBoundary) != nil {
			continue
		}
		if boundaryRecoveredThisPass(parseBoundary) {
			if parseCount := boundaryRecoveryCount(parseBoundary); parseCount > 0 {
				parseRt.setBoundaryRecoveryCount(parseBoundary, parseCount, false)
			}
			continue
		}
		parseRt.setBoundaryRecoveryCount(parseBoundary, 0, false)
	}
	clear(parseRt.pendingCleanBoundaries)
	parseRt.pendingCleanBoundaries = parseRt.pendingCleanBoundaries[:0]
}

// invokeBoundaryOnError is a core package helper.
func (parseRt *Runtime) invokeBoundaryOnError(parseBoundary *Fiber, parseErr error) {
	if parseBoundary == nil || parseBoundary.props == nil || parseErr == nil {
		return
	}
	parseOnError, _ := parseBoundary.props["onError"].(func(error))
	if parseOnError == nil {
		return
	}
	defer func() {
		if parseRecovered := recover(); parseRecovered != nil {
			ReportDiagnosticWithContext(
				"runtime",
				DiagnosticWarning,
				fmt.Sprintf("error boundary onError callback panicked: %v\n%s", parseRecovered, string(debug.Stack())),
				diagnosticPathForFiber(parseBoundary),
				diagnosticComponentStack(parseBoundary),
			)
		}
	}()
	parseOnError(parseErr)
}

// boundaryResetKeys is a core package helper.
func boundaryResetKeys(parseProps map[string]any) []any {
	if parseProps == nil {
		return nil
	}
	parseKeys, _ := parseProps["resetKeys"].([]any)
	return parseKeys
}

// boundaryResetKeysChanged is a core package helper.
func boundaryResetKeysChanged(parseFiber *Fiber) bool {
	if parseFiber == nil || parseFiber.alternate == nil {
		return false
	}
	return !areDepsEqual(boundaryResetKeys(parseFiber.alternate.props), boundaryResetKeys(parseFiber.props))
}

// pruneReusedBoundaryFallbackDeletions removes previously queued deletion
// records for fallback fibers that were immediately reused in the same render
// pass after resetting a boundary child that panicked again.
func (parseRt *Runtime) pruneReusedBoundaryFallbackDeletions(parseBoundary *Fiber) {
	if parseRt == nil || parseBoundary == nil || len(parseRt.deletions) == 0 {
		return
	}
	parseKept := parseRt.deletions[:0]
	for _, parseDel := range parseRt.deletions {
		parseReused := false
		for parseChild := parseBoundary.child; parseChild != nil; parseChild = parseChild.sibling {
			if parseChild == parseDel || parseChild.alternate == parseDel {
				parseReused = true
				break
			}
		}
		if parseReused {
			if parseDel.effectTag == effectTagDeletion {
				parseDel.effectTag = effectTagNone
			}
			continue
		}
		parseKept = append(parseKept, parseDel)
	}
	clear(parseRt.deletions[len(parseKept):])
	parseRt.deletions = parseKept
}

// resetBoundary is a core package helper.
func (parseRt *Runtime) resetBoundary(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	parseRt.clearBoundaryError(parseBoundary)
	parseRt.requestBoundaryRecovery(parseBoundary)
}

// requestBoundaryRecovery is a core package helper.
func (parseRt *Runtime) requestBoundaryRecovery(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}
	parseAlreadyScheduled := parseRt.updateScheduled
	parseRt.ScheduleUpdateForFiberWithOrigin(parseBoundary, "error-boundary")
	if parseAlreadyScheduled {
		parseRt.pendingBoundaryRecovery = true
	}
}

// renderBoundaryChildren is a core package helper.
func (parseRt *Runtime) renderBoundaryChildren(parseBoundary *Fiber) {
	if parseBoundary == nil {
		return
	}

	// Only reset on resetKeys change when the captured error came from a
	// previous committed generation (alternate), not when this boundary just
	// caught a fresh failure during the current render pass.
	if parseBoundary.getBoundaryError() == nil && boundaryCapturedError(parseBoundary) != nil && boundaryResetKeysChanged(parseBoundary) {
		parseRt.clearBoundaryError(parseBoundary)
	}

	if parseErr := boundaryCapturedError(parseBoundary); parseErr != nil {
		cold := parseBoundary.ensureCold()
		cold.boundaryError = parseErr
		if cold.boundaryPhase == "" && parseBoundary.alternate != nil {
			cold.boundaryPhase = parseBoundary.alternate.getBoundaryPhase()
		}
		parseFallback := parseRt.renderBoundaryFallback(parseBoundary, parseErr)
		if parseFallback != nil {
			parseRt.reconcileChildren(parseBoundary, []any{parseFallback})
			return
		}
		parseRt.reconcileChildren(parseBoundary, emptyChildren)
		return
	}

	if parseCount := boundaryRecoveryCount(parseBoundary); parseCount > 0 {
		parseRt.setBoundaryRecoveryCount(parseBoundary, parseCount, false)
	}
	if parseRt != nil && boundaryRecoveryCount(parseBoundary) > 0 {
		parseRt.pendingCleanBoundaries = append(parseRt.pendingCleanBoundaries, parseBoundary)
	}

	if parseChildren := getFiberChildren(parseBoundary); parseChildren != nil {
		parseRt.reconcileChildren(parseBoundary, parseChildren)
		return
	}
	parseRt.reconcileChildren(parseBoundary, emptyChildren)
}

// renderBoundaryFallback is a core package helper.
func (parseRt *Runtime) renderBoundaryFallback(parseBoundary *Fiber, parseErr error) (parseFallback *Element) {
	if parseBoundary == nil || parseBoundary.props == nil {
		return nil
	}

	if parseStaticFallback, parseOk := parseBoundary.props["fallback"].(*Element); parseOk && parseStaticFallback != nil {
		return parseStaticFallback
	}

	parseFallbackFn, _ := parseBoundary.props["errorFallback"].(func(error, func()) *Element)
	if parseFallbackFn == nil {
		return nil
	}

	defer func() {
		if parseRecovered := recover(); parseRecovered != nil {
			parseOuter, parseHandled := parseRt.recoverBoundaryError(parseBoundary.parent, parseRecovered, boundaryPhaseRender)
			if parseHandled {
				if parseOuter != nil && parseOuter != parseBoundary {
					parseFallback = nil
				}
				return
			}
			panic(markUnhandledPanic(parseBoundary, boundaryPhaseRender, parseRecovered))
		}
	}()

	return parseFallbackFn(parseErr, func() { parseRt.resetBoundary(parseBoundary) })
}
