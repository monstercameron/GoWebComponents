//go:build js && wasm

package diagnostics

import "io"

// FlightRecorder is a js/wasm stub matching the native FlightRecorder API.
type FlightRecorder struct{}

// NewFlightRecorder returns ErrFlightRecorderUnavailable on js/wasm targets.
func NewFlightRecorder(cfg FlightRecorderConfig) (*FlightRecorder, error) {
	_ = cfg
	return nil, ErrFlightRecorderUnavailable
}

// Start returns ErrFlightRecorderUnavailable on js/wasm targets.
func (r *FlightRecorder) Start() error {
	_ = r
	return ErrFlightRecorderUnavailable
}

// Stop is a no-op on js/wasm targets.
func (r *FlightRecorder) Stop() {
	_ = r
}

// Enabled always returns false on js/wasm targets.
func (r *FlightRecorder) Enabled() bool {
	_ = r
	return false
}

// WriteTo returns ErrFlightRecorderUnavailable on js/wasm targets.
func (r *FlightRecorder) WriteTo(w io.Writer) (int64, error) {
	_ = r
	_ = w
	return 0, ErrFlightRecorderUnavailable
}

// CaptureSnapshot returns ErrFlightRecorderUnavailable on js/wasm targets.
func (r *FlightRecorder) CaptureSnapshot() ([]byte, error) {
	_ = r
	return nil, ErrFlightRecorderUnavailable
}

// InspectGoroutineLeaks returns ErrGoroutineLeakUnavailable on js/wasm targets.
func InspectGoroutineLeaks() (GoroutineLeakReport, error) {
	return GoroutineLeakReport{}, ErrGoroutineLeakUnavailable
}

// InspectProcessMemory returns ErrProcessMemoryUnavailable on js/wasm targets.
func InspectProcessMemory() (ProcessMemoryReport, error) {
	return ProcessMemoryReport{}, ErrProcessMemoryUnavailable
}
