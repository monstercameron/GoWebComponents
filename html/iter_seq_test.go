package html

import (
	"fmt"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/monstercameron/GoWebComponents/v8/internal/platform/mockdom"
	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

type switchCustomStatus int

const (
	switchStatusIdle switchCustomStatus = iota
	switchStatusActive
)

type switchComparableStruct struct {
	ID   int
	Name string
}

type switchUncomparableSliceStruct struct {
	Items []int
}

type switchUncomparableInterfaceStruct struct {
	Payload any
}

func TestTextPrimitiveFastPathsMatchFmtSprint(t *testing.T) {
	samples := []any{
		true,
		false,
		int(0),
		int(-42),
		int(math.MaxInt),
		int8(-128),
		int8(127),
		int16(-32768),
		int16(32767),
		int32(math.MinInt32),
		int32(math.MaxInt32),
		int64(math.MinInt64),
		int64(math.MaxInt64),
		uint(0),
		uint(99),
		uint8(255),
		uint16(65535),
		uint32(math.MaxUint32),
		uint64(math.MaxUint64),
		uintptr(4096),
		float32(0),
		float32(-3.25),
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
		float32(math.NaN()),
		float64(0),
		math.Copysign(0, -1),
		float64(12345.6789),
		math.Inf(1),
		math.Inf(-1),
		math.NaN(),
	}

	for _, sample := range samples {
		node := Text(sample)
		if node == nil || node.Type != "TEXT_ELEMENT" {
			t.Fatalf("Text(%T=%v) returned invalid node: %#v", sample, sample, node)
		}
		want := fmt.Sprint(sample)
		if node.TextContent != want {
			t.Fatalf("Text(%T=%v) = %q, want %q", sample, sample, node.TextContent, want)
		}
	}
}

func TestSwitchComparableFastPathAndUncomparableSafety(t *testing.T) {
	// Scalar comparable types including matching, non-matching, and NaN.
	if got := Switch("beta", Case("alpha", Text("a")), Case("beta", Text("b")), Default(Text("d"))); got == nil || got.TextContent != "b" {
		t.Fatalf("Switch(string) got %#v", got)
	}
	if got := Switch(42, Case("42", Text("str")), Case(42, Text("int")), Default(Text("d"))); got == nil || got.TextContent != "int" {
		t.Fatalf("Switch(int vs string) got %#v", got)
	}
	if got := Switch(true, Case(false, Text("f")), Case(true, Text("t"))); got == nil || got.TextContent != "t" {
		t.Fatalf("Switch(bool) got %#v", got)
	}
	if got := Switch(int64(7), Case(int(7), Text("int")), Case(int64(7), Text("int64"))); got == nil || got.TextContent != "int64" {
		t.Fatalf("Switch(int64) got %#v", got)
	}
	if got := Switch(uint(5), Case(uint(5), Text("u"))); got == nil || got.TextContent != "u" {
		t.Fatalf("Switch(uint) got %#v", got)
	}
	if got := Switch(uint64(9), Case(uint64(9), Text("u64"))); got == nil || got.TextContent != "u64" {
		t.Fatalf("Switch(uint64) got %#v", got)
	}
	if got := Switch(float64(1.5), Case(float64(1.5), Text("f64"))); got == nil || got.TextContent != "f64" {
		t.Fatalf("Switch(float64) got %#v", got)
	}
	if got := Switch(math.NaN(), Case(math.NaN(), Text("nan")), Default(Text("not-equal"))); got == nil || got.TextContent != "not-equal" {
		t.Fatalf("Switch(NaN) must not match NaN, got %#v", got)
	}
	if got := Switch(nil, Case(1, Text("one")), Case(nil, Text("nil")), Default(Text("d"))); got == nil || got.TextContent != "nil" {
		t.Fatalf("Switch(nil) got %#v", got)
	}

	// Custom named comparable scalar and comparable struct.
	if got := Switch(switchStatusActive, Case(switchStatusIdle, Text("idle")), Case(switchStatusActive, Text("active"))); got == nil || got.TextContent != "active" {
		t.Fatalf("Switch(custom int) got %#v", got)
	}
	if got := Switch(switchComparableStruct{ID: 2, Name: "ok"},
		Case(switchComparableStruct{ID: 1, Name: "no"}, Text("no")),
		Case(switchComparableStruct{ID: 2, Name: "ok"}, Text("yes")),
	); got == nil || got.TextContent != "yes" {
		t.Fatalf("Switch(comparable struct) got %#v", got)
	}

	// Distinct pointers with equal underlying values must match via DeepEqual fallback.
	leftPtr := 99
	rightPtr := 99
	if got := Switch(&leftPtr, Case(&rightPtr, Text("ptr-match")), Default(Text("miss"))); got == nil || got.TextContent != "ptr-match" {
		t.Fatalf("Switch(pointer deep equal) got %#v", got)
	}

	// Uncomparable types (slice, map, func, struct with slice, struct with interface holding slice) must not panic.
	if got := Switch([]int{1, 2}, Case([]int{1, 3}, Text("no")), Case([]int{1, 2}, Text("slice"))); got == nil || got.TextContent != "slice" {
		t.Fatalf("Switch(slice) got %#v", got)
	}
	if got := Switch(map[string]int{"a": 1}, Case(map[string]int{"a": 1}, Text("map"))); got == nil || got.TextContent != "map" {
		t.Fatalf("Switch(map) got %#v", got)
	}
	fn := func() {}
	if got := Switch(fn, Case(fn, Text("fn")), Default(Text("fn-default"))); got == nil || got.TextContent != "fn-default" {
		t.Fatalf("Switch(func) got %#v", got)
	}
	if got := Switch(switchUncomparableSliceStruct{Items: []int{1}},
		Case(switchUncomparableSliceStruct{Items: []int{1}}, Text("struct-slice")),
	); got == nil || got.TextContent != "struct-slice" {
		t.Fatalf("Switch(struct with slice) got %#v", got)
	}
	if got := Switch(switchUncomparableInterfaceStruct{Payload: []int{1}},
		Case(switchUncomparableInterfaceStruct{Payload: []int{1}}, Text("iface-slice")),
	); got == nil || got.TextContent != "iface-slice" {
		t.Fatalf("Switch(struct with interface holding slice) got %#v", got)
	}
}

func serializeMockNode(node *mockdom.MockDOMNode, b *strings.Builder) {
	if node == nil {
		return
	}
	if node.Tag == "#text" {
		b.WriteString(node.TextContent)
		return
	}
	b.WriteByte('<')
	b.WriteString(node.Tag)
	if id, ok := node.Attrs["id"]; ok {
		b.WriteString(` id="`)
		b.WriteString(id)
		b.WriteByte('"')
	}
	b.WriteByte('>')
	if node.TextContent != "" {
		b.WriteString(node.TextContent)
	}
	for _, child := range node.Children {
		serializeMockNode(child, b)
	}
	b.WriteString("</")
	b.WriteString(node.Tag)
	b.WriteByte('>')
}

func TestMapKeyedComponentTypedCacheKeyingAndHookIsolation(t *testing.T) {
	if MapKeyedComponent([]int{}, func(v int) any { return v }, func(v int) ui.Node { return Text(v) }) != nil {
		t.Fatal("expected empty MapKeyedComponent to return nil")
	}

	// Verify SSR rendering across distinct T types and string/int keys.
	type rowItem struct {
		ID   string
		Name string
	}
	rows := []rowItem{
		{ID: "r1", Name: "Alpha"},
		{ID: "r2", Name: "Beta"},
	}
	nodes := MapKeyedComponent(rows, func(r rowItem) any { return r.ID }, func(r rowItem) ui.Node {
		return Li(Props{}, Text(r.Name))
	})
	if len(nodes) != 2 || nodes[0].Key != "r1" || nodes[1].Key != "r2" {
		t.Fatalf("expected string keys on MapKeyedComponent nodes, got %#v", nodes)
	}
	if nodes[0].Props != nil || nodes[1].Props != nil {
		t.Fatalf("expected typed component elements with string keys to remain map-free")
	}

	markup, err := ui.RenderToString(Ul(Props{}, nodes...))
	if err != nil {
		t.Fatalf("RenderToString(MapKeyedComponent) failed: %v", err)
	}
	if markup != "<ul><li>Alpha</li><li>Beta</li></ul>" {
		t.Fatalf("unexpected MapKeyedComponent SSR markup: %q", markup)
	}

	// Verify concurrent resolution of typed constructor per T.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			built := MapKeyedComponent([]int{id}, func(v int) any { return v }, func(v int) ui.Node {
				return Li(Props{}, Text(v))
			})
			if len(built) != 1 || built[0].Props["key"] != id {
				t.Errorf("unexpected non-string keyed element: %#v", built)
			}
		}(i)
	}
	wg.Wait()

	// Verify per-row hook isolation and key preservation across reorders using mockdom.
	adapter := mockdom.NewMockDOMAdapter()
	container := adapter.CreateElement("section")
	rt := runtime.NewRuntime(runtime.Config{DOMAdapter: adapter})

	setters := map[string]func(any){}
	renderRoot := func(currentOrder []string) ui.Node {
		return Ul(Props{}, MapKeyedComponent(currentOrder,
			func(id string) any { return id },
			func(id string) ui.Node {
				getCount, setCount := runtime.GoUseState(rt, 0)
				setters[id] = setCount
				return Li(Props{ID: "row-" + id}, Text(id+":"+strconv.Itoa(getCount())))
			},
		)...)
	}

	rt.Render(ui.CreateElement(renderRoot, []string{"a", "b", "c"}), container)

	// Mutate state on row "a" and row "c" independently, then reorder rows.
	setters["a"](func(prev int) int { return prev + 10 })
	setters["c"](func(prev int) int { return prev + 30 })
	rt.Render(ui.CreateElement(renderRoot, []string{"c", "a", "b"}), container)

	var renderedBuilder strings.Builder
	for _, child := range container.(*mockdom.MockDOMNode).Children {
		serializeMockNode(child, &renderedBuilder)
	}
	rendered := renderedBuilder.String()
	wantOrder := `<ul><li id="row-c">c:30</li><li id="row-a">a:10</li><li id="row-b">b:0</li></ul>`
	if rendered != wantOrder {
		t.Fatalf("MapKeyedComponent hook isolation/reorder mismatch:\ngot:  %s\nwant: %s", rendered, wantOrder)
	}
}

func TestDataAndAriaPropOptionsAvoidSingleEntryMaps(t *testing.T) {
	// Single Data option writes into Props.DataAttr with nil Data map.
	single := PropsOf(Data("row-id", "42"))
	if single.Data != nil || single.DataAttr != (DataAttribute{Name: "row-id", Value: "42"}) || len(single.DataAttrs) != 0 {
		t.Fatalf("expected single Data option to populate DataAttr only, got %#v", single)
	}

	// Updating same key overwrites DataAttr in place without allocating Data or DataAttrs.
	updatedSingle := PropsOf(Data("row-id", "42"), Data("row-id", "99"))
	if updatedSingle.Data != nil || updatedSingle.DataAttr != (DataAttribute{Name: "row-id", Value: "99"}) || len(updatedSingle.DataAttrs) != 0 {
		t.Fatalf("expected repeated Data key to update DataAttr in place, got %#v", updatedSingle)
	}

	// Additional distinct Data keys append to DataAttrs without allocating Data map.
	multi := PropsOf(Data("first", "1"), Data("second", "2"), Data("third", "3"), Data("second", "2b"))
	if multi.Data != nil || multi.DataAttr != (DataAttribute{Name: "first", Value: "1"}) {
		t.Fatalf("expected multi Data options to avoid Data map, got %#v", multi)
	}
	if len(multi.DataAttrs) != 2 || multi.DataAttrs[0] != (DataAttribute{Name: "second", Value: "2b"}) || multi.DataAttrs[1] != (DataAttribute{Name: "third", Value: "3"}) {
		t.Fatalf("expected in-place DataAttrs update, got %#v", multi.DataAttrs)
	}

	// Last-write-wins when Dataset is combined before or after Data.
	datasetBefore := PropsOf(Dataset(map[string]string{"mode": "a", "keep": "k"}), Data("mode", "b"), Data("extra", "e"))
	elemBefore := Div(datasetBefore)
	if elemBefore.Props != nil {
		t.Fatalf("expected compact lane for Div with Data/Dataset, got map props %#v", elemBefore.Props)
	}
	runtimeBefore := toRuntimePropsWithEvents(&datasetBefore, nil)
	if runtimeBefore["data-mode"] != "b" || runtimeBefore["data-keep"] != "k" || runtimeBefore["data-extra"] != "e" {
		t.Fatalf("unexpected Dataset+Data merge result: %#v", runtimeBefore)
	}

	dataBefore := PropsOf(Data("mode", "a"), Dataset(map[string]string{"mode": "b"}))
	runtimeAfter := toRuntimePropsWithEvents(&dataBefore, nil)
	if runtimeAfter["data-mode"] != "b" {
		t.Fatalf("expected Dataset after Data to win, got %#v", runtimeAfter)
	}

	// WithProps / cloneProps keeps DataAttrs unaliased from base.
	base := PropsOf(Data("a", "1"), Data("b", "2"))
	derived := WithProps(base, Data("b", "changed"))
	if base.DataAttrs[0].Value != "2" || derived.DataAttrs[0].Value != "changed" {
		t.Fatalf("expected WithProps to isolate DataAttrs, base=%#v derived=%#v", base.DataAttrs, derived.DataAttrs)
	}

	// Aria single & multiple writes + map-lane internPrefixedAttrName in toRuntimePropsWithEvents.
	ariaProps := PropsOf(Aria("label", "Close"), Aria("expanded", "true"), Aria("label", "Dismiss"), Data("state", "open"))
	runtimeMap := toRuntimePropsWithEvents(&ariaProps, nil)
	if runtimeMap["aria-label"] != "Dismiss" || runtimeMap["aria-expanded"] != "true" || runtimeMap["data-state"] != "open" {
		t.Fatalf("unexpected runtime props for Aria/Data: %#v", runtimeMap)
	}

	// Zero-alloc check for applying a single Data PropOption into Props.DataAttr.
	dataOpt := Data("row-id", "7")
	var reusableProps Props
	allocs := testing.AllocsPerRun(100, func() {
		reusableProps = Props{}
		dataOpt.apply(&reusableProps)
		if reusableProps.DataAttr.Value != "7" {
			t.Fatal("unexpected DataAttr value")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for applying Data PropOption into DataAttr, got %.2f", allocs)
	}
}

func TestSeqHelpersOrderEmptyAndKeying(t *testing.T) {
	// Nil sequences return nil without panicking.
	if MapSeq[int](nil, func(v int) ui.Node { return Text(v) }) != nil {
		t.Fatal("expected MapSeq(nil, ...) to return nil")
	}
	if MapKeyedSeq[int](nil, func(v int) string { return strconv.Itoa(v) }, func(v int) ui.Node { return Text(v) }) != nil {
		t.Fatal("expected MapKeyedSeq(nil, ...) to return nil")
	}
	if FlatMapSeq[int](nil, func(v int) []ui.Node { return []ui.Node{Text(v)} }) != nil {
		t.Fatal("expected FlatMapSeq(nil, ...) to return nil")
	}
	if FilterMapSeq[int](nil, func(v int) (ui.Node, bool) { return Text(v), true }) != nil {
		t.Fatal("expected FilterMapSeq(nil, ...) to return nil")
	}

	// Empty sequences return nil.
	emptySeq := slices.Values([]int(nil))
	if MapSeq(emptySeq, func(v int) ui.Node { return Text(v) }) != nil {
		t.Fatal("expected empty MapSeq to return nil")
	}
	if MapKeyedSeq(emptySeq, func(v int) string { return strconv.Itoa(v) }, func(v int) ui.Node { return Text(v) }) != nil {
		t.Fatal("expected empty MapKeyedSeq to return nil")
	}
	if FlatMapSeq(emptySeq, func(v int) []ui.Node { return []ui.Node{Text(v)} }) != nil {
		t.Fatal("expected empty FlatMapSeq to return nil")
	}
	if FilterMapSeq(emptySeq, func(v int) (ui.Node, bool) { return Text(v), true }) != nil {
		t.Fatal("expected empty FilterMapSeq to return nil")
	}

	// MapSeq preserves order and renders cleanly.
	seq := slices.Values([]string{"one", "two", "three"})
	mapped := MapSeq(seq, func(s string) ui.Node { return Li(Props{}, Text(s)) })
	markup, err := ui.RenderToString(Ul(Props{}, mapped...))
	if err != nil {
		t.Fatalf("RenderToString(MapSeq) failed: %v", err)
	}
	if markup != "<ul><li>one</li><li>two</li><li>three</li></ul>" {
		t.Fatalf("unexpected MapSeq markup: %q", markup)
	}

	// MapKeyedSeq sets fast-lane string Key when Props == nil and Props["key"] when Props != nil.
	keyed := MapKeyedSeq(seq, func(s string) string { return "k:" + s }, func(s string) ui.Node {
		return Li(Props{}, Text(s))
	})
	if len(keyed) != 3 || keyed[0].Key != "k:one" || keyed[1].Key != "k:two" || keyed[2].Key != "k:three" {
		t.Fatalf("expected string keys on fast-lane nodes, got %#v", keyed)
	}
	if keyed[0].Props != nil {
		t.Fatalf("expected keyed fast-lane node to stay map-free, got %#v", keyed[0].Props)
	}

	mapLaneKeyed := MapKeyedSeq(slices.Values([]int{1, 2}), func(v int) string { return strconv.Itoa(v) }, func(v int) ui.Node {
		if v == 1 {
			return nil
		}
		return Li(Props{Disabled: true}, Text(v))
	})
	if len(mapLaneKeyed) != 2 || mapLaneKeyed[0] != nil || mapLaneKeyed[1].Props["key"] != "2" {
		t.Fatalf("expected MapKeyedSeq nil passthrough and map-lane key, got %#v", mapLaneKeyed)
	}

	// FlatMapSeq flattens multi-node batches and drops empty batches.
	flat := FlatMapSeq(slices.Values([]int{1, 2, 3, 4}), func(v int) []ui.Node {
		if v%2 == 1 {
			return nil
		}
		return []ui.Node{Span(Props{}, Text(v)), Text("-")}
	})
	flatMarkup, err := ui.RenderToString(Div(Props{}, flat...))
	if err != nil {
		t.Fatalf("RenderToString(FlatMapSeq) failed: %v", err)
	}
	if flatMarkup != "<div><span>2</span>-<span>4</span>-</div>" {
		t.Fatalf("unexpected FlatMapSeq markup: %q", flatMarkup)
	}
	if FlatMapSeq(slices.Values([]int{1, 2}), func(int) []ui.Node { return nil }) != nil {
		t.Fatal("expected FlatMapSeq with all empty batches to return nil")
	}

	// FilterMapSeq drops false and nil results while preserving order.
	filtered := FilterMapSeq(slices.Values([]int{1, 2, 3, 4}), func(v int) (ui.Node, bool) {
		if v == 2 {
			return nil, true
		}
		if v%2 == 0 {
			return Li(Props{}, Text(v)), true
		}
		return nil, false
	})
	filteredMarkup, err := ui.RenderToString(Ul(Props{}, filtered...))
	if err != nil {
		t.Fatalf("RenderToString(FilterMapSeq) failed: %v", err)
	}
	if len(filtered) != 1 || filteredMarkup != "<ul><li>4</li></ul>" {
		t.Fatalf("expected FilterMapSeq to keep only non-nil realized nodes, got len=%d markup=%q", len(filtered), filteredMarkup)
	}
	if FilterMapSeq(slices.Values([]int{1, 2}), func(int) (ui.Node, bool) { return nil, false }) != nil {
		t.Fatal("expected FilterMapSeq with no kept items to return nil")
	}
}

func TestSeqHelpersEmitListHookDiagnosticsLikeMap(t *testing.T) {
	runtime.ClearDiagnostics()
	defer runtime.ClearDiagnostics()

	adapter := mockdom.NewMockDOMAdapter()
	container := adapter.CreateElement("section")
	seqComp := func() *runtime.Element {
		return Ul(Props{}, MapSeq(slices.Values([]int{1, 2}), func(v int) ui.Node {
			runtime.GoUseFunc(func() {})
			return Li(Props{}, Text(v))
		})...)
	}
	runtime.NewRuntime(runtime.Config{DOMAdapter: adapter}).
		Render(runtime.CreateElement(seqComp, nil), container)

	count := 0
	for _, diag := range runtime.GetDiagnostics() {
		if diag.Code == "GWC-RUNTIME-HOOK-IN-LIST" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected MapSeq list-hook diagnostic count 1, got %d", count)
	}
}

var (
	benchmarkTextSink  ui.Node
	benchmarkNodesSink []ui.Node
)

func BenchmarkTextPrimitives(b *testing.B) {
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		benchmarkTextSink = Text(i)
		benchmarkTextSink = Text(int64(i))
		benchmarkTextSink = Text(true)
		benchmarkTextSink = Text(float64(i) + 0.5)
	}
}

func BenchmarkMapKeyedComponent64(b *testing.B) {
	type benchRow struct {
		ID   string
		Name string
	}
	rows := make([]benchRow, 64)
	for i := range rows {
		rows[i] = benchRow{ID: "row-" + strconv.Itoa(i), Name: "Item " + strconv.Itoa(i)}
	}
	keyFn := func(r benchRow) any { return r.ID }
	renderFn := func(r benchRow) ui.Node {
		return Li(Props{Class: "row", Text: r.Name})
	}
	// Warm the typed constructor cache before measurement.
	_ = MapKeyedComponent(rows[:1], keyFn, renderFn)

	b.ReportAllocs()
	for b.Loop() {
		benchmarkNodesSink = MapKeyedComponent(rows, keyFn, renderFn)
	}
}

func BenchmarkMapSeq64(b *testing.B) {
	rows := make([]int, 64)
	for i := range rows {
		rows[i] = i
	}
	seq := iter.Seq[int](func(yield func(int) bool) {
		for _, v := range rows {
			if !yield(v) {
				return
			}
		}
	})
	renderFn := func(v int) ui.Node {
		return Li(Props{Class: "row"}, Text(v))
	}

	b.ReportAllocs()
	for b.Loop() {
		benchmarkNodesSink = MapSeq(seq, renderFn)
	}
}
