//go:build js && wasm

package ui

import "context"

func resolveStreamCorrelationID(_ context.Context) string {
	return ""
}
