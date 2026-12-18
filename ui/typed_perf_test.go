package ui

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/monstercameron/GoWebComponents/v8/internal/platform/mockdom"
	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

type typedPerfComparableProps struct {
	Title  string
	Count  int
	Active bool
}

type typedPerfSliceProps struct {
	Label string
	Items []int
	OnRun func()
}

type typedPerfCustomBoundaryProps struct {
	Fallback      Node
	ErrorFallback func(error, func()) Node
	OnError       func(error)
	Child         Node
	Children      []Node
	ResetKeys     []any
}

type typedPerfCustomContextProps struct {
	Value    string
	Child    Node
	Children []Node
}

type typedPerfStateModel struct {
	Name  string
	Items []int
}

func renderTypedPerfCard(props typedPerfComparableProps) Node {
	return runtime.CreateElement("div", map[string]any{"data-active": props.Active},
		Text(fmt.Sprintf("%s:%d", props.Title, props.Count)),
	)
}

func renderTypedPerfMixedFirst(props typedPerfComparableProps) Node {
	return Text(props.Title)
}

func renderTypedPerfConcurrent(props typedPerfComparableProps) Node {
	return Text(props.Title)
}

func collectMockDOMText(adapter *mockdom.MockDOMAdapter, root runtime.DOMNode) string {
	var walk func(node *mockdom.MockDOMNode) string
	walk = func(node *mockdom.MockDOMNode) string {
		if node == nil {
			return ""
		}
		out := node.TextContent
		for _, child := range node.Children {
			out += walk(child)
		}
		return out
	}
	out := ""
	for _, child := range adapter.GetChildren(root) {
		if node, ok := child.(*mockdom.MockDOMNode); ok {
			out += walk(node)
		}
	}
	return out
}

func TestBuildTypedPropsEqualComparableFastPath(t *testing.T) {
	eqComparable := buildTypedPropsEqual[typedPerfComparableProps]()
	left := typedPerfComparableProps{Title: "ok", Count: 2, Active: true}
	right := typedPerfComparableProps{Title: "ok", Count: 2, Active: true}
	if !eqComparable(left, right) {
		t.Fatal("expected equal comparable structs to return true")
	}
	right.Count = 3
	if eqComparable(left, right) {
		t.Fatal("expected unequal comparable structs to return false")
	}
	if eqComparable(left, "wrong-type") {
		t.Fatal("expected mismatched payload type to return false")
	}
	if eqComparable(nil, right) {
		t.Fatal("expected nil payload to return false")
	}

	eqSlice := buildTypedPropsEqual[typedPerfSliceProps]()
	shared := []int{1, 2, 3}
	if !eqSlice(typedPerfSliceProps{Label: "a", Items: shared}, typedPerfSliceProps{Label: "a", Items: shared}) {
		t.Fatal("expected identical slice identity and nil func to return true")
	}
	if eqSlice(typedPerfSliceProps{Label: "a", Items: shared}, typedPerfSliceProps{Label: "a", Items: []int{1, 2, 3}}) {
		t.Fatal("expected distinct slice instances to return false")
	}
	fn := func() {}
	if eqSlice(typedPerfSliceProps{Label: "a", Items: shared, OnRun: fn}, typedPerfSliceProps{Label: "a", Items: shared, OnRun: fn}) {
		t.Fatal("expected non-nil func fields to compare unequal conservatively")
	}
}

func TestCreateElementTypedRendersAndSharesIdentity(t *testing.T) {
	typedNode := CreateElementTyped(renderTypedPerfCard, typedPerfComparableProps{
		Title:  "alpha",
		Count:  7,
		Active: true,
	})
	if typedNode == nil {
		t.Fatal("expected CreateElementTyped to build a node")
	}
	markup, err := RenderToString(typedNode)
	if err != nil {
		t.Fatalf("RenderToString(CreateElementTyped): %v", err)
	}
	if !strings.Contains(markup, "alpha:7") {
		t.Fatalf("expected rendered markup to contain alpha:7, got %q", markup)
	}

	// Mixing CreateElement first, then CreateElementTyped, then Typed must share one handle.
	plainFirst := CreateElement(renderTypedPerfMixedFirst, typedPerfComparableProps{Title: "plain"})
	typedElem := CreateElementTyped(renderTypedPerfMixedFirst, typedPerfComparableProps{Title: "typed"})
	typedCtor := Typed(renderTypedPerfMixedFirst)
	ctorElem := typedCtor(typedPerfComparableProps{Title: "ctor"})

	if plainFirst.Type != typedElem.Type || typedElem.Type != ctorElem.Type {
		t.Fatalf("expected shared component handle across CreateElement/CreateElementTyped/Typed, got %p vs %p vs %p",
			plainFirst.Type, typedElem.Type, ctorElem.Type)
	}

	typedMarkup, err := RenderToString(typedElem)
	if err != nil {
		t.Fatalf("RenderToString(typedElem): %v", err)
	}
	if typedMarkup != "typed" {
		t.Fatalf("expected typed markup %q, got %q", "typed", typedMarkup)
	}

	if CreateElementTyped[typedPerfComparableProps](nil, typedPerfComparableProps{}) != nil {
		t.Fatal("expected nil component in CreateElementTyped to return nil")
	}
}

func TestCreateElementTypedReconcilesAndIsolatesClosures(t *testing.T) {
	adapter := mockdom.NewMockDOMAdapter()
	rt := runtime.NewRuntime(runtime.Config{DOMAdapter: adapter, Reset: true})
	root := adapter.CreateElement("div")

	var childRenders atomic.Int32
	childComp := func(props typedPerfComparableProps) Node {
		childRenders.Add(1)
		return runtime.CreateElement("span", nil, fmt.Sprintf("%s#%d", props.Title, props.Count))
	}

	var setProps func(any)
	parent := func() Node {
		get, set := runtime.GoUseState(rt, typedPerfComparableProps{Title: "one", Count: 1})
		setProps = set
		return CreateElementTyped(childComp, get())
	}

	if err := rt.RenderInto(root, CreateElement(parent)); err != nil {
		t.Fatalf("RenderInto: %v", err)
	}
	if got := collectMockDOMText(adapter, root); got != "one#1" {
		t.Fatalf("initial text = %q, want one#1", got)
	}
	if childRenders.Load() != 1 {
		t.Fatalf("initial childRenders = %d, want 1", childRenders.Load())
	}

	// Setting equal comparable props should skip child re-render via buildTypedPropsEqual.
	setProps(typedPerfComparableProps{Title: "one", Count: 1})
	if childRenders.Load() != 1 {
		t.Fatalf("expected equal comparable props to skip child re-render, got %d renders", childRenders.Load())
	}

	// Setting changed props should re-render and update DOM.
	setProps(typedPerfComparableProps{Title: "two", Count: 2})
	if got := collectMockDOMText(adapter, root); got != "two#2" {
		t.Fatalf("updated text = %q, want two#2", got)
	}
	if childRenders.Load() != 2 {
		t.Fatalf("updated childRenders = %d, want 2", childRenders.Load())
	}

	// Distinct closures from one literal must stay isolated across sibling CreateElementTyped calls.
	makeSibling := func(captured string) Node {
		return CreateElementTyped(func(props typedPerfComparableProps) Node {
			return Text(captured + ":" + props.Title)
		}, typedPerfComparableProps{Title: "v"})
	}
	siblingMarkup, err := RenderToString(Fragment(
		makeSibling("first"),
		makeSibling("second"),
		makeSibling("third"),
	))
	if err != nil {
		t.Fatalf("RenderToString(siblings): %v", err)
	}
	if siblingMarkup != "first:vsecond:vthird:v" {
		t.Fatalf("closure isolation failed: got %q, want %q", siblingMarkup, "first:vsecond:vthird:v")
	}
}

func TestCreateElementTypedConcurrentFirstUse(t *testing.T) {
	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	nodes := make([]Node, workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			nodes[idx] = CreateElementTyped(renderTypedPerfConcurrent, typedPerfComparableProps{
				Title: fmt.Sprintf("w-%d", idx),
				Count: idx,
			})
		}(i)
	}
	wg.Wait()

	firstType := nodes[0].Type
	for i, node := range nodes {
		if node == nil {
			t.Fatalf("worker %d produced nil node", i)
		}
		if node.Type != firstType {
			t.Fatalf("worker %d produced different handle %p vs %p", i, node.Type, firstType)
		}
	}
}

func TestErrorBoundaryTypedFastPathAndFallbacks(t *testing.T) {
	var onErrorCalls atomic.Int32
	panickingChild := CreateElement(func() Node {
		panic(errors.New("boom"))
	})

	valueProps := ErrorBoundaryProps{
		Fallback: Text("static-fallback"),
		ErrorFallback: func(err error, reset func()) Node {
			return Text("typed-err:" + err.Error())
		},
		OnError:   func(error) { onErrorCalls.Add(1) },
		ResetKeys: []any{"rk1"},
		Child:     panickingChild,
	}

	// Value ErrorBoundaryProps fast path in RenderToString.
	markup, err := RenderToString(CreateElement(ErrorBoundary, valueProps))
	if err != nil {
		t.Fatalf("RenderToString(ErrorBoundaryProps): %v", err)
	}
	if markup != "typed-err:boom" {
		t.Fatalf("RenderToString(ErrorBoundaryProps) = %q, want typed-err:boom", markup)
	}

	// Pointer *ErrorBoundaryProps fast path in RenderToString.
	ptrProps := &ErrorBoundaryProps{
		ErrorFallback: func(err error, reset func()) Node {
			return Text("ptr-err:" + err.Error())
		},
		Child:    Text("first-"),
		Children: []Node{nil, panickingChild},
	}
	ptrMarkup, err := RenderToString(CreateElement(ErrorBoundary, ptrProps))
	if err != nil {
		t.Fatalf("RenderToString(*ErrorBoundaryProps): %v", err)
	}
	if ptrMarkup != "ptr-err:boom" {
		t.Fatalf("RenderToString(*ErrorBoundaryProps) = %q, want ptr-err:boom", ptrMarkup)
	}

	// Non-panicking Child + Children preserves Child-first ordering and skips nils.
	orderedNode := createErrorBoundaryElement(ErrorBoundary, ErrorBoundaryProps{
		Fallback: Text("fb"),
		Child:    Text("A"),
		Children: []Node{nil, Text("B"), Text("C")},
	})
	orderedMarkup, err := RenderToString(orderedNode)
	if err != nil {
		t.Fatalf("RenderToString(ordered): %v", err)
	}
	if orderedMarkup != "ABC" {
		t.Fatalf("ordered boundary markup = %q, want ABC", orderedMarkup)
	}

	// Nil *ErrorBoundaryProps creates an empty boundary safely without panicking.
	nilNode := createErrorBoundaryElement(ErrorBoundary, (*ErrorBoundaryProps)(nil))
	if nilNode == nil {
		t.Fatal("expected non-nil node for nil *ErrorBoundaryProps")
	}

	// Direct helper extraction on ErrorBoundaryProps and *ErrorBoundaryProps.
	if got, ok := extractErrorBoundaryFallback(valueProps); !ok || got != valueProps.Fallback {
		t.Fatalf("extractErrorBoundaryFallback(value) = %v, %t", got, ok)
	}
	if got, ok := extractErrorBoundaryFallback(&valueProps); !ok || got != valueProps.Fallback {
		t.Fatalf("extractErrorBoundaryFallback(ptr) = %v, %t", got, ok)
	}
	if got, ok := extractErrorBoundaryErrorFallback(&valueProps); !ok || got == nil {
		t.Fatalf("extractErrorBoundaryErrorFallback(ptr) = %T, %t", got, ok)
	}
	if got, ok := extractErrorBoundaryOnError(&valueProps); !ok || got == nil {
		t.Fatalf("extractErrorBoundaryOnError(ptr) = %T, %t", got, ok)
	}
	if keys := extractErrorBoundaryResetKeys(&valueProps); len(keys) != 1 || keys[0] != "rk1" {
		t.Fatalf("extractErrorBoundaryResetKeys(ptr) = %#v", keys)
	}
	if children := extractErrorBoundaryChildren(&valueProps); len(children) != 1 {
		t.Fatalf("extractErrorBoundaryChildren(ptr) len = %d, want 1", len(children))
	}

	// Runtime mount triggers OnError and ErrorFallback with ErrorBoundaryProps.
	adapter := mockdom.NewMockDOMAdapter()
	rt := runtime.NewRuntime(runtime.Config{DOMAdapter: adapter, Reset: true})
	root := adapter.CreateElement("div")
	runtimeProps := ErrorBoundaryProps{
		ErrorFallback: valueProps.ErrorFallback,
		OnError:       valueProps.OnError,
		ResetKeys:     valueProps.ResetKeys,
		Child:         panickingChild,
	}
	if err := rt.RenderInto(root, NewErrorBoundary(runtimeProps)); err != nil {
		t.Fatalf("RenderInto(NewErrorBoundary): %v", err)
	}
	if got := collectMockDOMText(adapter, root); got != "typed-err:boom" {
		t.Fatalf("runtime error boundary text = %q, want typed-err:boom", got)
	}
	if onErrorCalls.Load() == 0 {
		t.Fatal("expected OnError callback to be invoked")
	}

	// Runtime mount also renders static Fallback when ErrorFallback is omitted.
	staticAdapter := mockdom.NewMockDOMAdapter()
	staticRT := runtime.NewRuntime(runtime.Config{DOMAdapter: staticAdapter, Reset: true})
	staticRoot := staticAdapter.CreateElement("div")
	if err := staticRT.RenderInto(staticRoot, NewErrorBoundary(ErrorBoundaryProps{
		Fallback: Text("static-fallback"),
		Child:    panickingChild,
	})); err != nil {
		t.Fatalf("RenderInto(static Fallback): %v", err)
	}
	if got := collectMockDOMText(staticAdapter, staticRoot); got != "static-fallback" {
		t.Fatalf("runtime static fallback text = %q, want static-fallback", got)
	}

	// Reflection fallback for untyped custom struct remains intact.
	customMarkup, err := RenderToString(createErrorBoundaryElement(ErrorBoundary, typedPerfCustomBoundaryProps{
		Fallback: Text("custom-fb"),
		ErrorFallback: func(err error, reset func()) Node {
			return Text("custom-err:" + err.Error())
		},
		OnError:   func(error) {},
		ResetKeys: []any{"c1"},
		Child:     panickingChild,
	}))
	if err != nil {
		t.Fatalf("RenderToString(custom boundary struct): %v", err)
	}
	if customMarkup != "custom-err:boom" {
		t.Fatalf("custom boundary markup = %q, want custom-err:boom", customMarkup)
	}

	// Map fallback remains intact.
	mapMarkup, err := RenderToString(createErrorBoundaryElement(ErrorBoundary, map[string]any{
		"errorFallback": func(err error, reset func()) Node {
			return Text("map-err:" + err.Error())
		},
		"child": panickingChild,
	}))
	if err != nil {
		t.Fatalf("RenderToString(map boundary): %v", err)
	}
	if mapMarkup != "map-err:boom" {
		t.Fatalf("map boundary markup = %q, want map-err:boom", mapMarkup)
	}
}

func TestContextProviderTypedFastPathAndProvide(t *testing.T) {
	themeCtx := CreateContext("light")
	consumer := func() Node {
		return Text(UseContext(themeCtx))
	}

	// Context.Provide fast path with nested override and Child+Children order.
	node := themeCtx.Provide(ContextProviderProps[string]{
		Value: "dark",
		Child: CreateElement(consumer),
		Children: []Node{
			Text("|"),
			themeCtx.Provide(ContextProviderProps[string]{
				Value: "solarized",
				Child: CreateElement(consumer),
			}),
		},
	})
	markup, err := RenderToString(node)
	if err != nil {
		t.Fatalf("RenderToString(Provide): %v", err)
	}
	if markup != "dark|solarized" {
		t.Fatalf("Provide markup = %q, want dark|solarized", markup)
	}

	// CreateElement(ctx.Provider, ContextProviderProps[T]) including explicit zero value.
	zeroMarkup, err := RenderToString(CreateElement(themeCtx.Provider, ContextProviderProps[string]{
		Value: "",
		Child: CreateElement(consumer),
	}))
	if err != nil {
		t.Fatalf("RenderToString(zero ContextProviderProps): %v", err)
	}
	if zeroMarkup != "" {
		t.Fatalf("zero ContextProviderProps markup = %q, want empty string override", zeroMarkup)
	}

	// CreateElement(ctx.Provider, *ContextProviderProps[T]) fast path.
	ptrMarkup, err := RenderToString(CreateElement(themeCtx.Provider, &ContextProviderProps[string]{
		Value: "midnight",
		Child: CreateElement(consumer),
	}))
	if err != nil {
		t.Fatalf("RenderToString(*ContextProviderProps): %v", err)
	}
	if ptrMarkup != "midnight" {
		t.Fatalf("*ContextProviderProps markup = %q, want midnight", ptrMarkup)
	}

	// Nil *ContextProviderProps[T] does not panic and creates an empty provider node.
	if createContextProviderElement(themeCtx.Provider, (*ContextProviderProps[string])(nil)) == nil {
		t.Fatal("expected non-nil node for nil *ContextProviderProps")
	}

	// Nil *Context[T] returns nil from Provide.
	if (*Context[string])(nil).Provide(ContextProviderProps[string]{Value: "x"}) != nil {
		t.Fatal("expected nil Context.Provide to return nil")
	}

	// Map and untyped struct fallbacks remain intact.
	mapMarkup, err := RenderToString(CreateElement(themeCtx.Provider, map[string]any{
		"value": "from-map",
		"child": CreateElement(consumer),
	}))
	if err != nil {
		t.Fatalf("RenderToString(map provider): %v", err)
	}
	if mapMarkup != "from-map" {
		t.Fatalf("map provider markup = %q, want from-map", mapMarkup)
	}

	customMarkup, err := RenderToString(CreateElement(themeCtx.Provider, typedPerfCustomContextProps{
		Value: "from-custom",
		Child: CreateElement(consumer),
	}))
	if err != nil {
		t.Fatalf("RenderToString(custom struct provider): %v", err)
	}
	if customMarkup != "from-custom" {
		t.Fatalf("custom struct provider markup = %q, want from-custom", customMarkup)
	}
}

func newTestState[T any](initial T) State[T] {
	val := initial
	return State[T]{
		get: func() T { return val },
		set: func(next any) {
			if fn, ok := next.(func(T) T); ok {
				val = fn(val)
				return
			}
			if typed, ok := next.(T); ok {
				val = typed
			}
		},
	}
}

func TestStateSelect(t *testing.T) {
	state := newTestState(typedPerfStateModel{
		Name:  "alpha",
		Items: []int{10, 20, 30},
	})

	count := state.Select(func(m typedPerfStateModel) int {
		return len(m.Items)
	})
	if count != 3 {
		t.Fatalf("initial Select count = %d, want 3", count)
	}

	state.Update(func(prev typedPerfStateModel) typedPerfStateModel {
		prev.Name = "beta"
		prev.Items = append(prev.Items, 40)
		return prev
	})

	name := state.Select(func(m typedPerfStateModel) string {
		return m.Name
	})
	if name != "beta" {
		t.Fatalf("updated Select name = %q, want beta", name)
	}
	if got := state.Select(func(m typedPerfStateModel) int { return len(m.Items) }); got != 4 {
		t.Fatalf("updated Select count = %d, want 4", got)
	}

	if got := state.Select[int](nil); got != 0 {
		t.Fatalf("Select(nil) = %d, want 0", got)
	}

	var zeroState State[typedPerfStateModel]
	if got := zeroState.Select(func(m typedPerfStateModel) string { return m.Name + "!" }); got != "!" {
		t.Fatalf("zeroState.Select = %q, want !", got)
	}
}

func BenchmarkBuildTypedPropsEqualComparable(b *testing.B) {
	eq := buildTypedPropsEqual[typedPerfComparableProps]()
	left := typedPerfComparableProps{Title: "row", Count: 42, Active: true}
	right := typedPerfComparableProps{Title: "row", Count: 42, Active: true}
	b.ReportAllocs()
	for b.Loop() {
		if !eq(left, right) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkBuildTypedPropsEqualInterface(b *testing.B) {
	type ifaceProps struct{ Value any }
	eq := buildTypedPropsEqual[ifaceProps]()
	left := ifaceProps{Value: 42}
	right := ifaceProps{Value: 42}
	b.ReportAllocs()
	for b.Loop() {
		if !eq(left, right) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkBuildTypedPropsEqualSlice(b *testing.B) {
	eq := buildTypedPropsEqual[typedPerfSliceProps]()
	shared := []int{1, 2, 3}
	left := typedPerfSliceProps{Label: "row", Items: shared}
	right := typedPerfSliceProps{Label: "row", Items: shared}
	b.ReportAllocs()
	for b.Loop() {
		if !eq(left, right) {
			b.Fatal("expected equal")
		}
	}
}

func BenchmarkCreateElementMap(b *testing.B) {
	props := typedPerfComparableProps{Title: "bench", Count: 1, Active: true}
	b.ReportAllocs()
	for b.Loop() {
		if CreateElement(renderTypedPerfCard, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkCreateElementTyped(b *testing.B) {
	props := typedPerfComparableProps{Title: "bench", Count: 1, Active: true}
	b.ReportAllocs()
	for b.Loop() {
		if CreateElementTyped(renderTypedPerfCard, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkTypedConstructor(b *testing.B) {
	ctor := Typed(renderTypedPerfCard)
	props := typedPerfComparableProps{Title: "bench", Count: 1, Active: true}
	b.ReportAllocs()
	for b.Loop() {
		if ctor(props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkCreateErrorBoundaryTypedProps(b *testing.B) {
	props := ErrorBoundaryProps{
		Fallback:  Text("fb"),
		ResetKeys: []any{"k"},
		Child:     Text("body"),
	}
	b.ReportAllocs()
	for b.Loop() {
		if createErrorBoundaryElement(ErrorBoundary, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkCreateErrorBoundaryCustomStruct(b *testing.B) {
	props := typedPerfCustomBoundaryProps{
		Fallback:  Text("fb"),
		ResetKeys: []any{"k"},
		Child:     Text("body"),
	}
	b.ReportAllocs()
	for b.Loop() {
		if createErrorBoundaryElement(ErrorBoundary, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkContextProvide(b *testing.B) {
	ctx := CreateContext("light")
	child := Text("body")
	props := ContextProviderProps[string]{Value: "dark", Child: child}
	b.ReportAllocs()
	for b.Loop() {
		if ctx.Provide(props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkCreateElementContextTypedProps(b *testing.B) {
	ctx := CreateContext("light")
	child := Text("body")
	props := ContextProviderProps[string]{Value: "dark", Child: child}
	b.ReportAllocs()
	for b.Loop() {
		if CreateElement(ctx.Provider, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkCreateElementContextCustomStruct(b *testing.B) {
	ctx := CreateContext("light")
	child := Text("body")
	props := typedPerfCustomContextProps{Value: "dark", Child: child}
	b.ReportAllocs()
	for b.Loop() {
		if CreateElement(ctx.Provider, props) == nil {
			b.Fatal("expected node")
		}
	}
}

func BenchmarkStateSelect(b *testing.B) {
	state := newTestState(typedPerfStateModel{Name: "alpha", Items: []int{1, 2, 3}})
	b.ReportAllocs()
	for b.Loop() {
		if state.Select(func(m typedPerfStateModel) int { return len(m.Items) }) != 3 {
			b.Fatal("unexpected projection")
		}
	}
}
