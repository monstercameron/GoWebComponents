//go:build !js || !wasm

package diagnostics

import (
	"bytes"
	"errors"
	"io"
	"runtime/metrics"
	"runtime/pprof"
	"runtime/trace"
	"sync"
)

// FlightRecorder wraps runtime/trace.FlightRecorder to maintain a bounded
// continuous execution trace ring buffer for post-mortem diagnostics.
type FlightRecorder struct {
	recorder *trace.FlightRecorder
	writeMu  sync.Mutex
}

// NewFlightRecorder creates a FlightRecorder configured with cfg.
func NewFlightRecorder(cfg FlightRecorderConfig) (*FlightRecorder, error) {
	recorder := trace.NewFlightRecorder(trace.FlightRecorderConfig{
		MinAge:   cfg.MinAge,
		MaxBytes: cfg.MaxBytes,
	})
	return &FlightRecorder{recorder: recorder}, nil
}

// Start activates the flight recorder so trailing trace data is captured.
func (r *FlightRecorder) Start() error {
	if r == nil || r.recorder == nil {
		return errors.New("diagnostics: flight recorder is nil")
	}
	return r.recorder.Start()
}

// Stop deactivates the flight recorder after any active WriteTo completes.
func (r *FlightRecorder) Stop() {
	if r == nil || r.recorder == nil {
		return
	}
	r.recorder.Stop()
}

// Enabled reports whether the flight recorder is currently active.
func (r *FlightRecorder) Enabled() bool {
	if r == nil || r.recorder == nil {
		return false
	}
	return r.recorder.Enabled()
}

// WriteTo writes the current trailing flight-recorder snapshot to w.
func (r *FlightRecorder) WriteTo(w io.Writer) (int64, error) {
	if r == nil || r.recorder == nil {
		return 0, errors.New("diagnostics: flight recorder is nil")
	}
	if w == nil {
		return 0, errors.New("diagnostics: writer is nil")
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	return r.recorder.WriteTo(w)
}

// CaptureSnapshot captures the current trailing flight-recorder trace as bytes.
func (r *FlightRecorder) CaptureSnapshot() ([]byte, error) {
	if r == nil || r.recorder == nil {
		return nil, errors.New("diagnostics: flight recorder is nil")
	}
	var buf bytes.Buffer
	if _, err := r.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// InspectGoroutineLeaks queries Go's goroutineleak pprof profile and returns
// the leaked goroutine count and formatted stacks.
func InspectGoroutineLeaks() (GoroutineLeakReport, error) {
	profile := pprof.Lookup("goroutineleak")
	if profile == nil {
		return GoroutineLeakReport{}, ErrGoroutineLeakUnavailable
	}
	var buf bytes.Buffer
	if err := profile.WriteTo(&buf, 1); err != nil {
		return GoroutineLeakReport{}, err
	}
	return GoroutineLeakReport{
		Count:  profile.Count(),
		Stacks: buf.String(),
	}, nil
}

// InspectProcessMemory reads Go runtime memory class metrics and probes the
// optional Go 1.28+ runtime/pprof rss profile when present.
func InspectProcessMemory() (ProcessMemoryReport, error) {
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/os-stacks:bytes"},
	}
	metrics.Read(samples)

	report := ProcessMemoryReport{
		TotalBytes:        readUint64Metric(samples[0]),
		HeapObjectsBytes:  readUint64Metric(samples[1]),
		HeapReleasedBytes: readUint64Metric(samples[2]),
		OSStacksBytes:     readUint64Metric(samples[3]),
	}

	if rssProfile := pprof.Lookup("rss"); rssProfile != nil {
		report.RSSAvailable = true
		report.RSSSampleCount = rssProfile.Count()
		var buf bytes.Buffer
		if err := rssProfile.WriteTo(&buf, 1); err != nil {
			return ProcessMemoryReport{}, err
		}
		report.RSSProfile = buf.String()
	}

	return report, nil
}

func readUint64Metric(sample metrics.Sample) uint64 {
	if sample.Value.Kind() == metrics.KindUint64 {
		return sample.Value.Uint64()
	}
	return 0
}
