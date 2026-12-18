//go:build js && wasm && production

package hotreload

import "github.com/monstercameron/GoWebComponents/v8/exp/deprecation"

// Configure is disabled in production builds.
func Configure(parseConfig Config) {
	_ = parseConfig
}

// Disable is a no-op in production builds.
func Disable() {}

// Enabled always reports false in production builds.
func Enabled() bool { return false }

// IsEnabled reports whether hot reload is enabled.
//
// Deprecated: use Enabled.
func IsEnabled() bool {
	deprecation.Warn("hotreload.IsEnabled", "hotreload.Enabled")
	return Enabled()
}

// GetSnapshot returns an empty payload in production builds.
func GetSnapshot() (string, error) { return "", nil }

// ApplySnapshot is a no-op in production builds.
func ApplySnapshot(parsePayload string) error {
	_ = parsePayload
	return nil
}

// Prepare is a no-op in production builds.
func Prepare() {}
