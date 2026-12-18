package diagnostics

import (
	"errors"
	"time"
)

var (
	// ErrFlightRecorderUnavailable indicates runtime/trace FlightRecorder is not supported on the current target.
	ErrFlightRecorderUnavailable = errors.New("diagnostics: flight recorder is unavailable on this target")
	// ErrGoroutineLeakUnavailable indicates the runtime/pprof goroutineleak profile is not available on the current target.
	ErrGoroutineLeakUnavailable = errors.New("diagnostics: goroutineleak profile is unavailable on this target")
	// ErrProcessMemoryUnavailable indicates process-level memory inspection is not available on the current target.
	ErrProcessMemoryUnavailable = errors.New("diagnostics: process memory inspection is unavailable on this target")
)

// FlightRecorderConfig configures a continuous execution trace ring buffer.
type FlightRecorderConfig struct {
	// MinAge is a lower bound on how long events remain in the trace window.
	MinAge time.Duration
	// MaxBytes hints at the upper bound in bytes for the buffered trace window.
	MaxBytes uint64
}

// GoroutineLeakReport summarizes leaked goroutines reported by runtime/pprof.
type GoroutineLeakReport struct {
	// Count is the number of leaked goroutines reported by the profile.
	Count int
	// Stacks holds the formatted goroutineleak profile output.
	Stacks string
}

// ProcessMemoryReport summarizes runtime memory classes and optional RSS profile data.
type ProcessMemoryReport struct {
	// TotalBytes is /memory/classes/total:bytes from runtime/metrics.
	TotalBytes uint64
	// HeapObjectsBytes is /memory/classes/heap/objects:bytes from runtime/metrics.
	HeapObjectsBytes uint64
	// HeapReleasedBytes is /memory/classes/heap/released:bytes from runtime/metrics.
	HeapReleasedBytes uint64
	// OSStacksBytes is /memory/classes/os-stacks:bytes from runtime/metrics.
	OSStacksBytes uint64
	// RSSAvailable reports whether runtime/pprof exposes the rss profile (Go 1.28+).
	RSSAvailable bool
	// RSSSampleCount holds the sample count reported by the rss profile when available.
	RSSSampleCount int
	// RSSProfile holds the formatted rss profile output when available.
	RSSProfile string
}
