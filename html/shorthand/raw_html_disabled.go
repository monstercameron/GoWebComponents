//go:build gwc_norawhtml

package shorthand

import (
	"github.com/monstercameron/GoWebComponents/v8/html"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// RawHTML delegates to [html.RawHTML] (stubbed under -tags gwc_norawhtml).
func RawHTML(markup string) []ui.Node { return html.RawHTML(markup) }

// RawHTMLUnsafe delegates to [html.RawHTMLUnsafe] (stubbed under -tags gwc_norawhtml).
func RawHTMLUnsafe(markup string) []ui.Node { return html.RawHTMLUnsafe(markup) }
