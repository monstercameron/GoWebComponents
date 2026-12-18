//go:build !js || !wasm

package diagnostics

import (
	"bytes"
	"context"
	"runtime/trace"
	"strings"
	"testing"
	"time"
)

func TestFlightRecorderLifecycleAndSnapshot(t *testing.T) {
	recorder, err := NewFlightRecorder(FlightRecorderConfig{
		MinAge:   time.Second,
		MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatalf("NewFlightRecorder: %v", err)
	}
	if recorder.Enabled() {
		t.Fatal("expected flight recorder to start disabled")
	}

	if err := recorder.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer recorder.Stop()

	if !recorder.Enabled() {
		t.Fatal("expected flight recorder to report enabled after Start")
	}

	trace.Log(context.Background(), "diagnostics", "flight-recorder-probe")

	snapshot, err := recorder.CaptureSnapshot()
	if err != nil {
		t.Fatalf("CaptureSnapshot: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatal("expected non-empty flight recorder snapshot")
	}

	var buf bytes.Buffer
	written, err := recorder.WriteTo(&buf)
	if err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	if written == 0 || buf.Len() == 0 {
		t.Fatalf("expected non-empty WriteTo output, got written=%d len=%d", written, buf.Len())
	}

	if _, err := recorder.WriteTo(nil); err == nil {
		t.Fatal("expected WriteTo(nil) to fail")
	}

	recorder.Stop()
	if recorder.Enabled() {
		t.Fatal("expected flight recorder to report disabled after Stop")
	}
	if _, err := recorder.CaptureSnapshot(); err == nil {
		t.Fatal("expected CaptureSnapshot after Stop to fail")
	}

	var nilRecorder *FlightRecorder
	if nilRecorder.Enabled() {
		t.Fatal("nil recorder must not report enabled")
	}
	if err := nilRecorder.Start(); err == nil {
		t.Fatal("nil recorder Start must fail")
	}
	if _, err := nilRecorder.CaptureSnapshot(); err == nil {
		t.Fatal("nil recorder CaptureSnapshot must fail")
	}
	nilRecorder.Stop()
}

func TestInspectGoroutineLeaks(t *testing.T) {
	report, err := InspectGoroutineLeaks()
	if err != nil {
		t.Fatalf("InspectGoroutineLeaks: %v", err)
	}
	if report.Count < 0 {
		t.Fatalf("unexpected negative leak count: %d", report.Count)
	}
	if strings.TrimSpace(report.Stacks) == "" {
		t.Fatalf("expected non-empty goroutineleak profile output, got %+v", report)
	}
}

func TestInspectProcessMemory(t *testing.T) {
	report, err := InspectProcessMemory()
	if err != nil {
		t.Fatalf("InspectProcessMemory: %v", err)
	}
	if report.TotalBytes == 0 {
		t.Fatalf("expected TotalBytes > 0, got %+v", report)
	}
	if report.HeapObjectsBytes == 0 {
		t.Fatalf("expected HeapObjectsBytes > 0, got %+v", report)
	}
	if report.TotalBytes < report.HeapObjectsBytes {
		t.Fatalf("expected TotalBytes >= HeapObjectsBytes, got %+v", report)
	}
	if report.RSSAvailable && report.RSSSampleCount < 0 {
		t.Fatalf("unexpected negative RSSSampleCount: %+v", report)
	}
}
