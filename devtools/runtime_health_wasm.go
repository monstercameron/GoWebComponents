//go:build js && wasm

package devtools

// CaptureRuntimeHealth returns nil on js/wasm where host pprof/metrics profiles
// are unavailable, avoiding extra Wasm binary weight.
func CaptureRuntimeHealth() *RuntimeHealthSnapshot {
	return nil
}
