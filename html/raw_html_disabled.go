//go:build gwc_norawhtml

package html

import (
	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// RawHTML is a slim-build stub compiled when the gwc_norawhtml build tag is set
// to omit golang.org/x/net/html and sanitize from client Wasm binaries.
func RawHTML(_ string) []ui.Node {
	runtime.ReportDiagnostic("html", runtime.DiagnosticWarning, "html.RawHTML called in a gwc_norawhtml slim build; rebuild without -tags gwc_norawhtml to parse raw HTML markup")
	return nil
}

// RawHTMLUnsafe is a slim-build stub compiled when the gwc_norawhtml build tag
// is set to omit golang.org/x/net/html from client Wasm binaries.
func RawHTMLUnsafe(_ string) []ui.Node {
	runtime.ReportDiagnostic("html", runtime.DiagnosticWarning, "html.RawHTMLUnsafe called in a gwc_norawhtml slim build; rebuild without -tags gwc_norawhtml to parse raw HTML markup")
	return nil
}
