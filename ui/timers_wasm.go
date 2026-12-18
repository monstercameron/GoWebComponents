//go:build js && wasm

package ui

import (
	"syscall/js"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

// defaultScheduleTimer schedules a managed setTimeout/setInterval and returns a
// cancel func that clears it and releases the js.Func.
func defaultScheduleTimer(parseFn func(), parseDelay time.Duration, parseRepeat bool) func() {
	parseGlobal := js.Global()
	parseMillis := int(parseDelay / time.Millisecond)
	parsePath, parseComponentStack := runtime.CurrentDiagnosticComponentContext()
	parseSubject := "UseTimer callback"
	if len(parseComponentStack) > 0 {
		parseSubject = parseComponentStack[len(parseComponentStack)-1] + " (UseTimer callback)"
	}
	parseCallback := js.FuncOf(func(parseThis js.Value, parseArgs []js.Value) any {
		defer func() {
			if parseRecovered := recover(); parseRecovered != nil {
				runtime.ContainPanicWithContext("ui", runtime.PanicPhaseAsync, parseSubject, parsePath, parseComponentStack, parseRecovered)
			}
		}()
		parseFn()
		return nil
	})
	parseSetName, parseClearName := "setTimeout", "clearTimeout"
	if parseRepeat {
		parseSetName, parseClearName = "setInterval", "clearInterval"
	}
	parseHandle := parseGlobal.Call(parseSetName, parseCallback, parseMillis)
	return func() {
		parseGlobal.Call(parseClearName, parseHandle)
		parseCallback.Release()
	}
}
