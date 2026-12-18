//go:build !js || !wasm

package devtools

import "github.com/monstercameron/GoWebComponents/v8/diagnostics"

// CaptureRuntimeHealth collects host goroutine-leak and memory-class telemetry
// using Go 1.27+ runtime/pprof and runtime/metrics.
func CaptureRuntimeHealth() *RuntimeHealthSnapshot {
	snap := &RuntimeHealthSnapshot{}
	if leaks, err := diagnostics.InspectGoroutineLeaks(); err == nil {
		snap.GoroutineLeakCount = leaks.Count
		snap.GoroutineLeaks = redactSupportString(leaks.Stacks)
	}
	if mem, err := diagnostics.InspectProcessMemory(); err == nil {
		snap.TotalMemoryBytes = mem.TotalBytes
		snap.HeapObjectsBytes = mem.HeapObjectsBytes
		snap.HeapReleasedBytes = mem.HeapReleasedBytes
		snap.OSStacksBytes = mem.OSStacksBytes
		snap.RSSProfileActive = mem.RSSAvailable
	}
	return snap
}
