package hookcheck

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func check(t *testing.T, parseSrc string) []Finding {
	t.Helper()
	parseFindings, parseErr := CheckSource("x.go", []byte("package p\n"+parseSrc))
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	return parseFindings
}

func TestFlagsHookInRangeLoop(t *testing.T) {
	parseFindings := check(t, `
func Row(items []int) {
	for _, x := range items {
		_ = x
		s := UseState(0)
		_ = s
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseState" {
		t.Fatalf("expected one UseState finding, got %v", parseFindings)
	}
}

func TestFlagsQualifiedHookInForLoop(t *testing.T) {
	parseFindings := check(t, `
func Row(n int) {
	for i := 0; i < n; i++ {
		ui.UseEffect(func() func() { return nil }, i)
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseEffect" {
		t.Fatalf("expected one UseEffect finding, got %v", parseFindings)
	}
}

func TestFlagsUseEventBehindHandlerInLoop(t *testing.T) {
	// The classic gotcha: an On* handler wrapped in ui.UseEvent inside the loop.
	parseFindings := check(t, `
func List(items []int) {
	for range items {
		_ = Button(Props{OnClick: ui.UseEvent(func() {})})
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseEvent" {
		t.Fatalf("expected one UseEvent finding, got %v", parseFindings)
	}
}

func TestCleanTopLevelHooksNotFlagged(t *testing.T) {
	parseFindings := check(t, `
func Comp(items []int) {
	a := UseState(0)
	b := ui.UseRef(0)
	_ = a
	_ = b
	for _, x := range items {
		_ = Div(Text(x)) // no hooks in the loop
	}
}`)
	if len(parseFindings) != 0 {
		t.Fatalf("top-level hooks + hookless loop should be clean, got %v", parseFindings)
	}
}

func TestExtractedRowComponentNotFlagged(t *testing.T) {
	// The sanctioned fix: the per-row hook lives in its own component; the loop
	// only creates elements.
	parseFindings := check(t, `
func row(p rowProps) { s := UseState(0); _ = s }
func List(items []int) {
	for _, x := range items {
		_ = CreateElement(row, rowProps{n: x})
	}
}`)
	if len(parseFindings) != 0 {
		t.Fatalf("extracted-row pattern should be clean, got %v", parseFindings)
	}
}

func TestFuncLitBoundaryResetsLoopContext(t *testing.T) {
	// A hook inside an event-handler closure is in a new scope; a loop OUTSIDE the
	// closure must not flag a non-hook call, but a hook called directly in the
	// loop still must. Here the closure body has no hook → only the (none) direct
	// loop hooks count.
	parseFindings := check(t, `
func List(items []int) {
	for range items {
		_ = Button(Props{OnClick: ui.UseEvent(func() {
			doStuff() // not a hook; closure scope
		})})
	}
}`)
	// Only UseEvent (called in the loop) is flagged; doStuff is not a hook.
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseEvent" {
		t.Fatalf("expected only UseEvent, got %v", parseFindings)
	}
}

func TestHookInLoopInsideEffectClosureIsFlagged(t *testing.T) {
	// A real violation: a hook inside a loop that is itself inside an effect body.
	parseFindings := check(t, `
func Comp(items []int) {
	UseEffect(func() func() {
		for range items {
			_ = UseState(0)
		}
		return nil
	}, items)
}`)
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseState" {
		t.Fatalf("expected the inner UseState flagged, got %v", parseFindings)
	}
}

func TestNonHookUsePrefixNotFlagged(t *testing.T) {
	// "User"/"Used" are not hooks (Use must be followed by an uppercase letter).
	parseFindings := check(t, `
func Comp(items []int) {
	for range items {
		_ = User()
		_ = Used()
		_ = useThing()
	}
}`)
	if len(parseFindings) != 0 {
		t.Fatalf("Use-prefixed non-hooks should not be flagged, got %v", parseFindings)
	}
}

func TestNestedLoopsFlagOncePerHook(t *testing.T) {
	parseFindings := check(t, `
func Grid(rows, cols []int) {
	for range rows {
		for range cols {
			_ = UseState(0)
		}
	}
}`)
	if len(parseFindings) != 1 {
		t.Fatalf("expected one finding for the single hook, got %v", parseFindings)
	}
}

func TestIgnoreDirectiveSuppresses(t *testing.T) {
	// Same line.
	parseSameLine := check(t, `
func L(xs []int) {
	for range xs {
		_ = UseState(0) //hookcheck:ignore
	}
}`)
	if len(parseSameLine) != 0 {
		t.Fatalf("same-line ignore should suppress, got %v", parseSameLine)
	}
	// Line above.
	parseLineAbove := check(t, `
func L(xs []int) {
	for range xs {
		//hookcheck:ignore
		_ = UseState(0)
	}
}`)
	if len(parseLineAbove) != 0 {
		t.Fatalf("line-above ignore should suppress, got %v", parseLineAbove)
	}
	// Ignore on one hook does not suppress another.
	parseMixed := check(t, `
func L(xs []int) {
	for range xs {
		_ = UseState(0) //hookcheck:ignore
		_ = UseRef(0)
	}
}`)
	if len(parseMixed) != 1 || parseMixed[0].Hook != "UseRef" {
		t.Fatalf("only the un-ignored hook should remain, got %v", parseMixed)
	}
}

func TestCheckDirSkipsTestdataAndAggregates(t *testing.T) {
	parseDir := t.TempDir()
	parseGood := "package p\nfunc C(){ _ = UseState(0) }\n"
	parseBad := "package p\nfunc L(xs []int){ for range xs { _ = UseRef(0) } }\n"
	if parseErr := os.WriteFile(filepath.Join(parseDir, "good.go"), []byte(parseGood), 0o644); parseErr != nil {
		t.Fatal(parseErr)
	}
	if parseErr := os.WriteFile(filepath.Join(parseDir, "bad.go"), []byte(parseBad), 0o644); parseErr != nil {
		t.Fatal(parseErr)
	}
	// A testdata dir must be skipped even though it contains a violation.
	parseTD := filepath.Join(parseDir, "testdata")
	if parseErr := os.MkdirAll(parseTD, 0o755); parseErr != nil {
		t.Fatal(parseErr)
	}
	if parseErr := os.WriteFile(filepath.Join(parseTD, "skip.go"), []byte(parseBad), 0o644); parseErr != nil {
		t.Fatal(parseErr)
	}

	parseFindings, parseErr := CheckDir(parseDir)
	if parseErr != nil {
		t.Fatalf("CheckDir: %v", parseErr)
	}
	if len(parseFindings) != 1 || parseFindings[0].Hook != "UseRef" {
		t.Fatalf("expected exactly one UseRef finding (testdata skipped), got %v", parseFindings)
	}
	if !strings.Contains(parseFindings[0].String(), "bad.go") {
		t.Fatalf("finding should point at bad.go: %s", parseFindings[0])
	}
}

// --- conditional-hook detection (C3) ---

func TestFlagsHookInIfBody(t *testing.T) {
	parseFindings := check(t, `
func Comp(show bool) {
	if show {
		s := UseState(0)
		_ = s
	}
}`)
	if len(parseFindings) != 1 {
		t.Fatalf("expected one conditional finding, got %v", parseFindings)
	}
	parseF := parseFindings[0]
	if parseF.Hook != "UseState" || parseF.Kind != KindConditional {
		t.Fatalf("expected conditional UseState finding, got %+v", parseF)
	}
	if parseF.Func != "Comp" {
		t.Fatalf("expected enclosing symbol Comp, got %q", parseF.Func)
	}
}

func TestFlagsHookInElseBody(t *testing.T) {
	parseFindings := check(t, `
func Comp(show bool) {
	if show {
		_ = 1
	} else {
		_ = ui.UseRef(0)
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Kind != KindConditional || parseFindings[0].Hook != "UseRef" {
		t.Fatalf("expected one conditional UseRef finding, got %v", parseFindings)
	}
}

func TestFlagsHookInSwitchCase(t *testing.T) {
	parseFindings := check(t, `
func Comp(mode int) {
	switch mode {
	case 1:
		_ = UseState(0)
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Kind != KindConditional {
		t.Fatalf("expected one conditional finding in a switch case, got %v", parseFindings)
	}
}

func TestHookInIfConditionNotFlagged(t *testing.T) {
	// A hook in the *condition* runs every render in stable order — not a violation.
	parseFindings := check(t, `
func Comp() {
	if UseToggle() {
		_ = 1
	}
}`)
	if len(parseFindings) != 0 {
		t.Fatalf("a hook in an if-condition runs every render and must not be flagged, got %v", parseFindings)
	}
}

func TestLoopFindingCarriesKindAndSymbol(t *testing.T) {
	parseFindings := check(t, `
func Row(items []int) {
	for range items {
		_ = UseState(0)
	}
}`)
	if len(parseFindings) != 1 {
		t.Fatalf("expected one finding, got %v", parseFindings)
	}
	if parseFindings[0].Kind != KindLoop || parseFindings[0].Func != "Row" {
		t.Fatalf("expected loop kind + Row symbol, got %+v", parseFindings[0])
	}
}

func TestConditionalFindingMessageNamesSymbolAndFix(t *testing.T) {
	parseFindings := check(t, `
func ProfileCard(open bool) {
	if open {
		_ = UseState(0)
	}
}`)
	if len(parseFindings) != 1 {
		t.Fatalf("expected one finding, got %v", parseFindings)
	}
	parseMsg := parseFindings[0].String()
	for _, parseWant := range []string{"UseState", "conditionally", "ProfileCard", "top level"} {
		if !strings.Contains(parseMsg, parseWant) {
			t.Fatalf("message missing %q:\n%s", parseWant, parseMsg)
		}
	}
	parseFix := parseFindings[0].Remediation()
	if !strings.Contains(parseFix, "UseState") || !strings.Contains(parseFix, "unconditionally") {
		t.Fatalf("remediation should name the hook and the fix: %s", parseFix)
	}
}

func TestTopLevelHooksHaveNoConditionalFinding(t *testing.T) {
	parseFindings := check(t, `
func Comp(show bool) {
	a := UseState(0)
	b := ui.UseRef(0)
	_ = a
	_ = b
	_ = show
}`)
	if len(parseFindings) != 0 {
		t.Fatalf("top-level hooks must not be flagged, got %v", parseFindings)
	}
}

func TestFlagsInlineHandlerInRangeLoop(t *testing.T) {
	parseFindings := check(t, `
func List(items []int) {
	for range items {
		_ = html.Button(html.OnClick(func() {}))
	}
}`)
	if len(parseFindings) != 1 || parseFindings[0].Kind != KindInlineHandler || parseFindings[0].Hook != "html.OnClick" {
		t.Fatalf("expected one inline-handler finding, got %v", parseFindings)
	}
	if !strings.Contains(parseFindings[0].String(), "MapKeyedComponent") {
		t.Fatalf("message must name MapKeyedComponent: %s", parseFindings[0])
	}
}

func TestFlagsInlineHandlerInMapKeyedCallback(t *testing.T) {
	parseFindings := check(t, `
func List(items []int) {
	_ = Div(html.MapKeyed(items, key, func(i int) Node {
		return Button(OnClick(func() {}))
	})...)
}`)
	if len(parseFindings) != 1 || parseFindings[0].Hook != "OnClick" || parseFindings[0].Func != "List" {
		t.Fatalf("expected one OnClick finding in List, got %v", parseFindings)
	}
}

func TestInlineHandlerFalsePositivesStayQuiet(t *testing.T) {
	parseFindings := check(t, `
func List(items []int) {
	parseH := UseEvent(func() {})
	_ = Button(OnClick(func() {}))                       // top level
	for range items {
		_ = Button(OnClick(parseH))                      // prebuilt handler
		_ = func() Node { return Button(OnClick(func() {})) } // nested closure
		other.OnClick(func() {})                         // another package
		_ = Button(OnClick(func() {})) //hookcheck:ignore
	}
	_ = MapKeyedComponent(items, key, func(i int) Node { return Button(OnClick(func() {})) })
}`)
	for _, parseFinding := range parseFindings {
		if parseFinding.Kind == KindInlineHandler {
			t.Fatalf("unexpected inline-handler finding: %v", parseFinding)
		}
	}
}

func TestCheckASTFileAndTokenPos(t *testing.T) {
	if findings := CheckASTFile(nil, nil, nil); len(findings) != 0 {
		t.Fatalf("expected nil input to produce no findings, got %v", findings)
	}

	src := []byte(`package p

func List(items []int, show bool) {
	for range items {
		_ = ui.UseState(0)
		_ = html.Button(html.OnClick(func() {}))
	}
	if show {
		//hookcheck:ignore
		_ = UseRef(0)
	}
}
`)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "virtual.go", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse AST: %v", err)
	}

	findings := CheckASTFile(fset, file, src)
	if len(findings) != 2 {
		t.Fatalf("expected 2 findings from CheckASTFile, got %+v", findings)
	}

	// Verify both findings carry valid token spans matching their recorded Positions.
	for _, f := range findings {
		if !f.TokenPos.IsValid() || !f.TokenEnd.IsValid() || f.TokenEnd <= f.TokenPos {
			t.Fatalf("expected valid non-empty TokenPos..TokenEnd range, got %+v", f)
		}
		gotPos := fset.Position(f.TokenPos)
		if gotPos != f.Pos {
			t.Fatalf("fset.Position(TokenPos) = %+v, want %+v", gotPos, f.Pos)
		}
	}
	if findings[0].Hook != "UseState" || findings[0].Kind != KindLoop {
		t.Fatalf("expected first finding to be loop UseState, got %+v", findings[0])
	}
	if findings[1].Hook != "html.OnClick" || findings[1].Kind != KindInlineHandler {
		t.Fatalf("expected second finding to be inline-handler html.OnClick, got %+v", findings[1])
	}
	spanText := string(src[fset.Position(findings[0].TokenPos).Offset:fset.Position(findings[0].TokenEnd).Offset])
	if spanText != "ui.UseState(0)" {
		t.Fatalf("unexpected token span text %q", spanText)
	}
}
