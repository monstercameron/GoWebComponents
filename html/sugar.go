package html

import (
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

const reactiveTextGetterProp = "__gwc_reactive_text_getter"

// Text creates a text node from a string-like value.
func Text(content any) ui.Node {
	switch value := content.(type) {
	case nil:
		return nil
	case ui.Node:
		return value
	case string:
		return ui.Text(value)
	case bool:
		return ui.Text(strconv.FormatBool(value))
	case int:
		return ui.Text(strconv.Itoa(value))
	case int8:
		return ui.Text(strconv.FormatInt(int64(value), 10))
	case int16:
		return ui.Text(strconv.FormatInt(int64(value), 10))
	case int32:
		return ui.Text(strconv.FormatInt(int64(value), 10))
	case int64:
		return ui.Text(strconv.FormatInt(value, 10))
	case uint:
		return ui.Text(strconv.FormatUint(uint64(value), 10))
	case uint8:
		return ui.Text(strconv.FormatUint(uint64(value), 10))
	case uint16:
		return ui.Text(strconv.FormatUint(uint64(value), 10))
	case uint32:
		return ui.Text(strconv.FormatUint(uint64(value), 10))
	case uint64:
		return ui.Text(strconv.FormatUint(value, 10))
	case uintptr:
		return ui.Text(strconv.FormatUint(uint64(value), 10))
	case float32:
		return ui.Text(strconv.FormatFloat(float64(value), 'g', -1, 32))
	case float64:
		return ui.Text(strconv.FormatFloat(value, 'g', -1, 64))
	case fmt.Stringer:
		return ui.Text(formatStringerText(value))
	case func() string:
		// v5 PA.2(a): the map literal is constructed here and has no other
		// reference, so the caller-may-retain contract CreateElement's clone
		// protects cannot apply. Owned skips a map allocation per reactive text
		// node.
		return runtime.CreateElementOwned(runtime.ReactiveTextNodeType, map[string]any{
			reactiveTextGetterProp: value,
		})
	default:
		return ui.Text(fmt.Sprint(value))
	}
}

// formatStringerText returns parseValue.String(), or "" when parseValue is a nil
// pointer/map/slice/func held in the interface, whose String method would
// otherwise dereference nil and panic the render.
func formatStringerText(parseValue fmt.Stringer) string {
	switch parseReflected := reflect.ValueOf(parseValue); parseReflected.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface:
		if parseReflected.IsNil() {
			return ""
		}
	}
	return parseValue.String()
}

// Textf formats a text node without requiring an explicit fmt.Sprintf call first.
func Textf(format string, parseArgs ...any) ui.Node {
	return Text(fmt.Sprintf(format, parseArgs...))
}

// TextIf emits a text node only when the condition is true.
func TextIf(isCondition bool, parseContent any) ui.Node {
	if !isCondition {
		return nil
	}
	return Text(parseContent)
}

// Children normalizes mixed shorthand child inputs into the existing []ui.Node builder contract.
func Children(parseValues ...any) []ui.Node {
	if len(parseValues) == 0 {
		return nil
	}

	parseNodes := make([]ui.Node, 0, len(parseValues))
	for _, parseValue := range parseValues {
		appendNormalizedChild(&parseNodes, parseValue)
	}
	if len(parseNodes) == 0 {
		return nil
	}
	return parseNodes
}

// When returns a class fragment only when the condition is true.
func When(isCondition bool, parseClassName string) string {
	if !isCondition {
		return ""
	}
	return strings.TrimSpace(parseClassName)
}

// ClassNames joins class fragments while dropping empty values and normalizing whitespace.
func ClassNames(parseParts ...any) string {
	if len(parseParts) == 0 {
		return ""
	}

	parseFragments := make([]string, 0, len(parseParts))
	appendClassFragments(&parseFragments, parseParts...)
	return strings.Join(parseFragments, " ")
}

// ClassMap returns a deterministic class string from true-valued map entries.
func ClassMap(parseValues map[string]bool) string {
	if len(parseValues) == 0 {
		return ""
	}
	parseClasses := make([]string, 0, len(parseValues))
	for parseClass, parseEnabled := range parseValues {
		if parseEnabled {
			parseClass = strings.TrimSpace(parseClass)
			if parseClass != "" {
				parseClasses = append(parseClasses, parseClass)
			}
		}
	}
	sort.Strings(parseClasses)
	return strings.Join(parseClasses, " ")
}

// If returns the node only when the condition is true.
func If(isCondition bool, parseNode ui.Node) ui.Node {
	if isCondition {
		return parseNode
	}
	return nil
}

// IfElse selects between two node branches inline.
func IfElse(isCondition bool, parseWhenTrue ui.Node, parseWhenFalse ui.Node) ui.Node {
	if isCondition {
		return parseWhenTrue
	}
	return parseWhenFalse
}

// Unless returns the node only when the condition is false.
func Unless(isCondition bool, parseNode ui.Node) ui.Node {
	if isCondition {
		return nil
	}
	return parseNode
}

// Map renders a typed slice into ui.Node values while preserving order.
func Map[T any](parseItems []T, render func(T) ui.Node) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	defer runtime.BeginListRender()()
	parseNodes := make([]ui.Node, 0, len(parseItems))
	for _, parseItem := range parseItems {
		parseNodes = append(parseNodes, render(parseItem))
	}
	return parseNodes
}

// applyStringKey assigns a string key to node without boxing it into any when
// the node uses the map-free fast lane.
func applyStringKey(node ui.Node, key string) ui.Node {
	if node == nil {
		return nil
	}
	// Typed fast-lane nodes carry string keys on the dedicated field, keeping
	// their map-free shape; other keys go through the legacy props map (with
	// the host-prop view refreshed so the reconciler sees the mutation).
	if node.Props == nil {
		node.Key = key
		return node
	}
	return applyAnyKey(node, key)
}

// applyAnyKey writes an arbitrary reconciliation key into node's props map.
func applyAnyKey(node ui.Node, key any) ui.Node {
	runtime.EnsureElementProps(node)
	if node.Props == nil {
		node.Props = make(map[string]any, 1)
	}
	node.Props["key"] = key
	// The typed key field would otherwise shadow the map override during
	// reconciliation.
	node.Key = ""
	runtime.RefreshElementHostProps(node)
	return node
}

// WithKey applies a reconciliation key to an existing node explicitly.
func WithKey(node ui.Node, key any) ui.Node {
	if node == nil {
		return nil
	}
	if keyText, isKeyText := key.(string); isKeyText {
		return applyStringKey(node, keyText)
	}
	return applyAnyKey(node, key)
}

// MapKeyed renders a typed slice into keyed ui.Node values while preserving order.
func MapKeyed[T any](parseItems []T, parseKey func(T) any, render func(T) ui.Node) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	defer runtime.BeginListRender()()
	parseNodes := make([]ui.Node, 0, len(parseItems))
	for _, parseItem := range parseItems {
		parseNodes = append(parseNodes, WithKey(render(parseItem), parseKey(parseItem)))
	}
	return parseNodes
}

// mapItemProps carries one item and its render func into the stable per-row
// component used by MapKeyedComponent.
type mapItemProps[T any] struct {
	item   T
	render func(T) ui.Node
}

var mapItemComponentCache sync.Map // map[reflect.Type]func(mapItemProps[T]) ui.Node

// getMapItemComponent returns a cached ui.Typed constructor for mapItemComponent[T].
func getMapItemComponent[T any]() func(mapItemProps[T]) ui.Node {
	itemType := reflect.TypeFor[T]()
	if cached, ok := mapItemComponentCache.Load(itemType); ok {
		return cached.(func(mapItemProps[T]) ui.Node)
	}
	ctor := ui.Typed(mapItemComponent[T])
	actual, _ := mapItemComponentCache.LoadOrStore(itemType, ctor)
	return actual.(func(mapItemProps[T]) ui.Node)
}

// mapItemComponent is a single, stable component identity (per type T) that
// renders one row. Because every row shares this identity and differs only by
// props + key, the reconciler gives each row its OWN fiber with isolated,
// position-stable hook storage.
func mapItemComponent[T any](props mapItemProps[T]) ui.Node {
	return props.render(props.item)
}

// MapKeyedComponent renders each item as its own keyed component (its own fiber),
// so the render func may legally use hooks and On* event handlers directly —
// including UseState/UseEvent — without the "no hooks in a variable-length loop"
// gotcha (G1). It is the sanctioned alternative to hand-extracting a row
// component: per-row hook state is isolated and persists across renders by key.
//
//	MapKeyedComponent(rows, func(r Row) any { return r.ID }, func(r Row) ui.Node {
//	    open := ui.UseState(false)                       // legal: own fiber
//	    return Button(OnClick(func() { open.Set(!open.Get()) }), r.Name)
//	})
func MapKeyedComponent[T any](items []T, key func(T) any, render func(T) ui.Node) []ui.Node {
	if len(items) == 0 {
		return nil
	}
	buildRow := getMapItemComponent[T]()
	nodes := make([]ui.Node, 0, len(items))
	for _, item := range items {
		element := buildRow(mapItemProps[T]{item: item, render: render})
		nodes = append(nodes, WithKey(element, key(item)))
	}
	return nodes
}

// MapSeq renders an iter.Seq into ui.Node values while preserving iteration order.
func MapSeq[T any](seq iter.Seq[T], render func(T) ui.Node) []ui.Node {
	if seq == nil {
		return nil
	}

	defer runtime.BeginListRender()()
	var nodes []ui.Node
	for item := range seq {
		if nodes == nil {
			nodes = make([]ui.Node, 0, 8)
		}
		nodes = append(nodes, render(item))
	}
	return nodes
}

// MapKeyedSeq renders an iter.Seq into string-keyed ui.Node values while preserving order.
func MapKeyedSeq[T any](seq iter.Seq[T], key func(T) string, render func(T) ui.Node) []ui.Node {
	if seq == nil {
		return nil
	}

	defer runtime.BeginListRender()()
	var nodes []ui.Node
	for item := range seq {
		if nodes == nil {
			nodes = make([]ui.Node, 0, 8)
		}
		nodes = append(nodes, applyStringKey(render(item), key(item)))
	}
	return nodes
}

// FlatMapSeq renders each item in an iter.Seq into zero or more nodes and flattens the results.
func FlatMapSeq[T any](seq iter.Seq[T], render func(T) []ui.Node) []ui.Node {
	if seq == nil {
		return nil
	}

	var nodes []ui.Node
	for item := range seq {
		batch := render(item)
		if len(batch) > 0 {
			nodes = append(nodes, batch...)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	return nodes
}

// FilterMapSeq renders each item in an iter.Seq conditionally and preserves order for realized nodes.
func FilterMapSeq[T any](seq iter.Seq[T], render func(T) (ui.Node, bool)) []ui.Node {
	if seq == nil {
		return nil
	}

	var nodes []ui.Node
	for item := range seq {
		node, ok := render(item)
		if ok && node != nil {
			if nodes == nil {
				nodes = make([]ui.Node, 0, 8)
			}
			nodes = append(nodes, node)
		}
	}
	return nodes
}

// FlatMap renders each item into zero or more nodes and flattens the results.
func FlatMap[T any](parseItems []T, render func(T) []ui.Node) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	var parseNodes []ui.Node
	for _, parseItem := range parseItems {
		parseNodes = append(parseNodes, render(parseItem)...)
	}
	if len(parseNodes) == 0 {
		return nil
	}
	return parseNodes
}

// FilterMap renders each item conditionally and preserves order for realized nodes.
func FilterMap[T any](parseItems []T, render func(T) (ui.Node, bool)) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	var parseNodes []ui.Node
	for _, parseItem := range parseItems {
		parseNode, parseOk := render(parseItem)
		if parseOk && parseNode != nil {
			parseNodes = append(parseNodes, parseNode)
		}
	}
	if len(parseNodes) == 0 {
		return nil
	}
	return parseNodes
}

// Join inserts a separator between realized nodes only.
func Join(parseSeparator ui.Node, parseNodes ...ui.Node) []ui.Node {
	if len(parseNodes) == 0 {
		return nil
	}

	parseJoined := make([]ui.Node, 0, len(parseNodes)*2)
	parseRealized := 0
	for _, parseNode := range parseNodes {
		if parseNode == nil {
			continue
		}
		if parseRealized > 0 && parseSeparator != nil {
			parseJoined = append(parseJoined, parseSeparator)
		}
		parseJoined = append(parseJoined, parseNode)
		parseRealized++
	}
	if len(parseJoined) == 0 {
		return nil
	}
	return parseJoined
}

// Maybe renders a node only when a pointer value is present.
func Maybe[T any](parseValue *T, render func(T) ui.Node) ui.Node {
	if parseValue == nil {
		return nil
	}
	return render(*parseValue)
}

// OrElse returns the pointed value when present, otherwise the fallback.
func OrElse[T any](parseValue *T, parseFallback T) T {
	if parseValue == nil {
		return parseFallback
	}
	return *parseValue
}

// Coalesce returns the first non-nil pointer in order.
func Coalesce[T any](parseValues ...*T) *T {
	for _, parseValue := range parseValues {
		if parseValue != nil {
			return parseValue
		}
	}
	return nil
}

// SwitchBranch describes one branch in a Switch expression helper.
type SwitchBranch struct {
	value     any
	node      ui.Node
	isDefault bool
}

// Case creates a value-matching branch for Switch.
func Case(parseValue any, parseNode ui.Node) SwitchBranch {
	return SwitchBranch{value: parseValue, node: parseNode}
}

// Default creates the fallback branch for Switch.
func Default(parseNode ui.Node) SwitchBranch {
	return SwitchBranch{node: parseNode, isDefault: true}
}

// matchesSwitchValue compares a branch value to the target value, fast-pathing
// comparable types without panicking on uncomparable dynamic values before
// falling back to reflect.DeepEqual.
func matchesSwitchValue(branchValue any, target any) bool {
	if branchValue == nil || target == nil {
		return branchValue == target
	}
	switch targetVal := target.(type) {
	case string:
		branchVal, ok := branchValue.(string)
		return ok && branchVal == targetVal
	case int:
		branchVal, ok := branchValue.(int)
		return ok && branchVal == targetVal
	case bool:
		branchVal, ok := branchValue.(bool)
		return ok && branchVal == targetVal
	case int64:
		branchVal, ok := branchValue.(int64)
		return ok && branchVal == targetVal
	case float64:
		branchVal, ok := branchValue.(float64)
		return ok && branchVal == targetVal
	case uint:
		branchVal, ok := branchValue.(uint)
		return ok && branchVal == targetVal
	case uint64:
		branchVal, ok := branchValue.(uint64)
		return ok && branchVal == targetVal
	case int32:
		branchVal, ok := branchValue.(int32)
		return ok && branchVal == targetVal
	case uint32:
		branchVal, ok := branchValue.(uint32)
		return ok && branchVal == targetVal
	case float32:
		branchVal, ok := branchValue.(float32)
		return ok && branchVal == targetVal
	case int8:
		branchVal, ok := branchValue.(int8)
		return ok && branchVal == targetVal
	case int16:
		branchVal, ok := branchValue.(int16)
		return ok && branchVal == targetVal
	case uint8:
		branchVal, ok := branchValue.(uint8)
		return ok && branchVal == targetVal
	case uint16:
		branchVal, ok := branchValue.(uint16)
		return ok && branchVal == targetVal
	case uintptr:
		branchVal, ok := branchValue.(uintptr)
		return ok && branchVal == targetVal
	}
	branchType := reflect.TypeOf(branchValue)
	targetType := reflect.TypeOf(target)
	if branchType != targetType {
		return false
	}
	branchRV := reflect.ValueOf(branchValue)
	targetRV := reflect.ValueOf(target)
	if branchRV.Comparable() && targetRV.Comparable() {
		if branchValue == target {
			return true
		}
		// Distinct pointers/structs containing pointers can still be DeepEqual;
		// scalar kinds cannot.
		switch targetType.Kind() {
		case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
			return false
		}
	}
	return reflect.DeepEqual(branchValue, target)
}

// Switch selects the first matching branch and otherwise falls back to Default.
func Switch(value any, branches ...SwitchBranch) ui.Node {
	var fallback ui.Node
	for _, branch := range branches {
		if branch.isDefault {
			if fallback == nil {
				fallback = branch.node
			}
			continue
		}
		if matchesSwitchValue(branch.value, value) {
			return branch.node
		}
	}
	return fallback
}

// PropOption mutates Props through an explicit additive helper.
type PropOption interface {
	apply(*Props)
}

type optionFunc func(*Props)

// apply is a core package helper.
func (parseF optionFunc) apply(parseProps *Props) {
	parseF(parseProps)
}

// PropsOf builds Props from additive prop options using last-write-wins semantics.
func PropsOf(parseOptions ...PropOption) Props {
	var parseProps Props
	for _, parseOption := range parseOptions {
		if parseOption == nil {
			continue
		}
		parseOption.apply(&parseProps)
	}
	return parseProps
}

// WithProps applies additive prop options onto an existing Props value.
func WithProps(parseBase Props, parseOptions ...PropOption) Props {
	parseProps := cloneProps(parseBase)
	ApplyPropOptions(&parseProps, parseOptions...)
	return parseProps
}

// ApplyPropOptions applies options to parseProps in place, without the
// defensive clone WithProps performs.  Callers must own parseProps (and any
// maps it references): accumulation loops that build one fresh Props per
// element use this to avoid paying a full Props clone per option argument.
func ApplyPropOptions(parseProps *Props, parseOptions ...PropOption) {
	if parseProps == nil {
		return
	}
	for _, parseOption := range parseOptions {
		if parseOption == nil {
			continue
		}
		parseOption.apply(parseProps)
	}
}

// ID sets the id attribute on a Props.
func ID(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.ID = parseValue })
}

// Class sets the class attribute on a Props.
func Class(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Class = parseValue })
}

// For sets the for attribute on a Props.
func For(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.For = parseValue })
}

// Name sets the name attribute on a Props.
func Name(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Name = parseValue })
}

// Title sets the title attribute on a Props.
func Title(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Title = parseValue })
}

// Value sets the value attribute on a Props.
//
// When parseValue is the empty string the key is written into Raw["value"] so
// that toRuntimeProps emits it even for an empty controlled input.  Using
// Props.Value="" directly is silently dropped by toRuntimeProps; prefer
// html.Value("") or html.Attr("value","") when you need to clear a controlled
// input via the typed-builder path.
func Value(parseValue string) PropOption {
	if parseValue == "" {
		return optionFunc(func(parseProps *Props) {
			parseProps.Raw = mergeAnyMap(parseProps.Raw, map[string]any{"value": ""})
		})
	}
	return optionFunc(func(parseProps *Props) {
		// Drop a value="" stashed in Raw by an earlier Value(""), which would
		// otherwise override this later write when the map lane copies Raw last.
		if parseStale, hasStale := parseProps.Raw["value"]; hasStale && parseStale == "" {
			delete(parseProps.Raw, "value")
		}
		parseProps.Value = parseValue
	})
}

// Placeholder sets the placeholder attribute on a Props.
func Placeholder(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Placeholder = parseValue })
}

// Type sets the type attribute on a Props.
func Type(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Type = parseValue })
}

// Href sets the href attribute on a Props.
func Href(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Href = parseValue })
}

// Src sets the src attribute on a Props.
func Src(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Src = parseValue })
}

// Alt sets the alt attribute on a Props.
func Alt(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Alt = parseValue })
}

// Role sets the role attribute on a Props.
func Role(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Role = parseValue })
}

// Lang sets the lang attribute on a Props.
func Lang(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Lang = parseValue })
}

// Dir sets the dir attribute on a Props.
func Dir(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Dir = parseValue })
}

// Target sets the target attribute on a Props.
func Target(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Target = parseValue })
}

// Rel sets the rel attribute on a Props.
func Rel(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Rel = parseValue })
}

// Accept sets the accept attribute on a Props.
func Accept(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Accept = parseValue })
}

// AutoComplete sets the autocomplete attribute on a Props.
func AutoComplete(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.AutoComplete = parseValue })
}

// Min sets the min attribute on a Props.
func Min(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Min = parseValue })
}

// Max sets the max attribute on a Props.
func Max(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Max = parseValue })
}

// Step sets the step attribute on a Props.
func Step(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Step = parseValue })
}

// Pattern sets the pattern attribute on a Props.
func Pattern(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Pattern = parseValue })
}

// MaxLength sets the maxLength property on a Props.
func MaxLength(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.MaxLength = parseValue })
}

// MinLength sets the minLength property on a Props.
func MinLength(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.MinLength = parseValue })
}

// ColSpan sets the colSpan property on a Props.
func ColSpan(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.ColSpan = parseValue })
}

// RowSpan sets the rowSpan property on a Props.
func RowSpan(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.RowSpan = parseValue })
}

// Width sets the width attribute on a Props.
func Width(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Width = parseValue })
}

// Height sets the height attribute on a Props.
func Height(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Height = parseValue })
}

// Loading sets the loading attribute on a Props.
func Loading(parseValue string) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Loading = parseValue })
}

// Rows sets the rows attribute on a Props.
func Rows(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Rows = parseValue })
}

// Cols sets the cols attribute on a Props.
func Cols(parseValue int) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.Cols = parseValue })
}

// TabIndex sets the tabindex attribute on a Props. TabIndex(0) is meaningful and is
// emitted: it puts the element into the natural tab order at its DOM position, which
// is the only way to make a non-interactive element (a scroll container, a
// roving-tabindex item) keyboard-reachable.
//
// It maps 0 onto the Props.TabIndex sentinel rather than injecting Raw["tabIndex"],
// so the value stays in the typed field where PropsOf/merge semantics treat it like
// any other tabindex — and so a later Attr("tabIndex", …) still overrides it through
// the normal Raw-wins path instead of colliding with this option inside Raw.
func TabIndex(parseValue int) PropOption {
	if parseValue == 0 {
		parseValue = TabIndexZero
	}
	return optionFunc(func(parseProps *Props) { parseProps.TabIndex = parseValue })
}

// Disabled sets the disabled boolean on a Props; passes true when no argument is given.
func Disabled(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Disabled = isParseEnabled })
}

// Checked sets the checked boolean on a Props; passes true when no argument is given.
func Checked(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Checked = isParseEnabled })
}

// Selected sets the selected boolean on a Props; passes true when no argument is given.
func Selected(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Selected = isParseEnabled })
}

// Required sets the required boolean on a Props; passes true when no argument is given.
func Required(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Required = isParseEnabled })
}

// ReadOnly sets the readonly boolean on a Props; passes true when no argument is given.
func ReadOnly(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.ReadOnly = isParseEnabled })
}

// AutoFocus sets the autofocus boolean on a Props; passes true when no argument is given.
func AutoFocus(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.AutoFocus = isParseEnabled })
}

// Multiple sets the multiple boolean on a Props; passes true when no argument is given.
func Multiple(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Multiple = isParseEnabled })
}

// Open sets the open boolean on a Props; passes true when no argument is given.
func Open(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Open = isParseEnabled })
}

// Hidden sets the hidden boolean on a Props; passes true when no argument is given.
func Hidden(parseValues ...bool) PropOption {
	isParseEnabled := true
	if len(parseValues) > 0 {
		isParseEnabled = parseValues[0]
	}
	return optionFunc(func(parseProps *Props) { parseProps.Hidden = isParseEnabled })
}

// DisabledIf sets the disabled boolean conditionally on a Props.
func DisabledIf(isCondition bool) PropOption { return Disabled(isCondition) }

// ReadOnlyIf sets the readonly boolean conditionally on a Props.
func ReadOnlyIf(isCondition bool) PropOption { return ReadOnly(isCondition) }

// SelectedIf sets the selected boolean conditionally on a Props.
func SelectedIf(isCondition bool) PropOption { return Selected(isCondition) }

// Style merges the given CSS style map into the Props Style field.
func Style(parseValues map[string]string) PropOption {
	parseClone := cloneStringMap(parseValues)
	return optionFunc(func(parseProps *Props) {
		parseProps.Style = mergeStringMap(parseProps.Style, parseClone)
	})
}

// setDataAttribute stores one data-* attribute into Props.DataAttr or
// Props.DataAttrs without allocating a map when Props.Data is nil. When
// Props.Data is already allocated, it writes directly to Props.Data so the map's
// final-precedence rule preserves last-write-wins ordering.
func setDataAttribute(props *Props, name string, value string) {
	if name == "" || props.Data != nil {
		if props.Data == nil {
			props.Data = map[string]string{name: value}
			return
		}
		props.Data[name] = value
		return
	}
	if props.DataAttr.Name == "" {
		props.DataAttr = DataAttribute{Name: name, Value: value}
		return
	}
	for i := range props.DataAttrs {
		if props.DataAttrs[i].Name == name {
			props.DataAttrs[i].Value = value
			return
		}
	}
	if props.DataAttr.Name == name {
		props.DataAttr.Value = value
		return
	}
	props.DataAttrs = append(props.DataAttrs, DataAttribute{Name: name, Value: value})
}

// Data sets a single data-* attribute on the Props.
func Data(name string, value string) PropOption {
	return optionFunc(func(props *Props) {
		setDataAttribute(props, name, value)
	})
}

// Dataset merges multiple data-* attributes into the Props.
func Dataset(parseValues map[string]string) PropOption {
	parseClone := cloneStringMap(parseValues)
	return optionFunc(func(parseProps *Props) {
		parseProps.Data = mergeStringMap(parseProps.Data, parseClone)
	})
}

// Aria sets a single aria-* attribute on the Props.
func Aria(name string, value string) PropOption {
	return optionFunc(func(props *Props) {
		if props.Aria == nil {
			props.Aria = map[string]string{name: value}
			return
		}
		props.Aria[name] = value
	})
}

// AriaSet merges multiple aria-* attributes into the Props.
func AriaSet(parseValues map[string]string) PropOption {
	parseClone := cloneStringMap(parseValues)
	return optionFunc(func(parseProps *Props) {
		parseProps.Aria = mergeStringMap(parseProps.Aria, parseClone)
	})
}

// Attr sets a single raw HTML attribute on the Props.
func Attr(parseKey string, parseValue any) PropOption {
	return optionFunc(func(parseProps *Props) {
		parseProps.Raw = mergeAnyMap(parseProps.Raw, map[string]any{parseKey: parseValue})
	})
}

// Attrs merges multiple raw HTML attributes into the Props.
func Attrs(parseValues map[string]any) PropOption {
	parseClone := cloneAnyMap(parseValues)
	return optionFunc(func(parseProps *Props) {
		parseProps.Raw = mergeAnyMap(parseProps.Raw, parseClone)
	})
}

// OnClick registers an onclick event handler on the Props.
func OnClick(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnClick = toHandler(parseCallback) })
}

// OnClickParallel registers one local click handler and marks the node as a public parallel-region click slot.
func OnClickParallel(slotID string, callback any) PropOption {
	return optionFunc(func(props *Props) {
		props.OnClick = toHandler(callback)
		setDataAttribute(props, parallelRegionClickSlotDataKey, slotID)
	})
}

// OnSubmit registers an onsubmit event handler on the Props.
func OnSubmit(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnSubmit = toHandler(parseCallback) })
}

// OnKeyDown registers an onkeydown event handler on the Props.
func OnKeyDown(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnKeyDown = toHandler(parseCallback) })
}

// OnKeyUp registers an onkeyup event handler on the Props.
func OnKeyUp(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnKeyUp = toHandler(parseCallback) })
}

// OnMouseUp registers an onmouseup event handler on the Props.
func OnMouseUp(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnMouseUp = toHandler(parseCallback) })
}

// OnMouseDown registers an onmousedown event handler on the Props.
func OnMouseDown(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnMouseDown = toHandler(parseCallback) })
}

// OnFocus registers an onfocus event handler on the Props.
func OnFocus(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnFocus = toHandler(parseCallback) })
}

// OnBlur registers an onblur event handler on the Props.
func OnBlur(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnBlur = toHandler(parseCallback) })
}

// OnScroll registers an onscroll event handler on the Props.
func OnScroll(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnScroll = toHandler(parseCallback) })
}

// OnPointerDown registers an onpointerdown event handler on the Props.
func OnPointerDown(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnPointerDown = toHandler(parseCallback) })
}

// OnPointerMove registers an onpointermove event handler on the Props.
func OnPointerMove(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnPointerMove = toHandler(parseCallback) })
}

// OnPointerUp registers an onpointerup event handler on the Props.
func OnPointerUp(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnPointerUp = toHandler(parseCallback) })
}

// OnTouchStart registers an ontouchstart event handler on the Props.
func OnTouchStart(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnTouchStart = toHandler(parseCallback) })
}

// OnTouchMove registers an ontouchmove event handler on the Props.
func OnTouchMove(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnTouchMove = toHandler(parseCallback) })
}

// OnTouchEnd registers an ontouchend event handler on the Props.
func OnTouchEnd(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnTouchEnd = toHandler(parseCallback) })
}

// OnDragStart registers an ondragstart event handler on the Props.
func OnDragStart(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnDragStart = toHandler(parseCallback) })
}

// OnDragOver registers an ondragover event handler on the Props.
func OnDragOver(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnDragOver = toHandler(parseCallback) })
}

// OnDrop registers an ondrop event handler on the Props.
func OnDrop(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnDrop = toHandler(parseCallback) })
}

// OnDragEnd registers an ondragend event handler on the Props.
func OnDragEnd(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnDragEnd = toHandler(parseCallback) })
}

// OnMouseEnter registers an onmouseenter event handler on the Props.
func OnMouseEnter(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnMouseEnter = toHandler(parseCallback) })
}

// OnMouseLeave registers an onmouseleave event handler on the Props.
func OnMouseLeave(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnMouseLeave = toHandler(parseCallback) })
}

// OnDoubleClick registers an ondblclick event handler on the Props.
func OnDoubleClick(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnDoubleClick = toHandler(parseCallback) })
}

// OnContextMenu registers an oncontextmenu event handler on the Props.
func OnContextMenu(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnContextMenu = toHandler(parseCallback) })
}

// OnWheel registers an onwheel event handler on the Props.
func OnWheel(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnWheel = toHandler(parseCallback) })
}

// OnTransitionEnd registers an ontransitionend event handler on the Props.
func OnTransitionEnd(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnTransitionEnd = toHandler(parseCallback) })
}

// OnAnimationEnd registers an onanimationend event handler on the Props.
func OnAnimationEnd(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnAnimationEnd = toHandler(parseCallback) })
}

// OnLoad registers an onload event handler on the Props.
func OnLoad(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnLoad = toHandler(parseCallback) })
}

// OnError registers an onerror event handler on the Props.
func OnError(parseCallback any) PropOption {
	return optionFunc(func(parseProps *Props) { parseProps.OnError = toHandler(parseCallback) })
}

// Passive marks an event callback to be attached as a passive listener when the
// runtime adapter supports listener options.
func Passive(parseCallback any) any {
	if parsePassive, parseOk := parseCallback.(runtime.PassiveEventHandler); parseOk {
		return parsePassive
	}
	return runtime.PassiveEventHandler{Handler: parseCallback}
}

// Prevent wraps a callback so the event default is prevented before callback execution.
func Prevent(parseCallback any) any {
	return func(parseEvent ui.Event) {
		parseEvent.PreventDefault()
		invokeEventCallback(parseCallback, parseEvent)
	}
}

// Stop wraps a callback so propagation is stopped before callback execution.
func Stop(parseCallback any) any {
	return func(parseEvent ui.Event) {
		parseEvent.StopPropagation()
		invokeEventCallback(parseCallback, parseEvent)
	}
}

// Debounce delays callback execution until no newer event has arrived for delay.
func Debounce(parseDelay time.Duration, parseCallback any) any {
	if parseDelay <= 0 {
		return parseCallback
	}

	var parseMu sync.Mutex
	var parseTimer *time.Timer
	var parseLatest ui.Event

	return func(parseEvent ui.Event) {
		parseMu.Lock()
		parseLatest = parseEvent
		if parseTimer != nil {
			parseTimer.Stop()
		}
		parseTimer = time.AfterFunc(parseDelay, func() {
			parseMu.Lock()
			parseEventCopy := parseLatest
			parseTimer = nil
			parseMu.Unlock()
			invokeEventCallback(parseCallback, parseEventCopy)
		})
		parseMu.Unlock()
	}
}

// Throttle invokes immediately and then at most once per interval with the latest pending event.
func Throttle(parseInterval time.Duration, parseCallback any) any {
	if parseInterval <= 0 {
		return parseCallback
	}

	var parseMu sync.Mutex
	var parseTimer *time.Timer
	var parseLatest ui.Event
	var isPending bool
	var parseLastInvoke time.Time

	return func(parseEvent ui.Event) {
		parseMu.Lock()
		parseNow := time.Now()
		parseLatest = parseEvent
		if parseLastInvoke.IsZero() || parseNow.Sub(parseLastInvoke) >= parseInterval {
			parseLastInvoke = parseNow
			isPending = false
			if parseTimer != nil {
				parseTimer.Stop()
				parseTimer = nil
			}
			parseMu.Unlock()
			invokeEventCallback(parseCallback, parseEvent)
			return
		}

		isPending = true
		parseWait := parseInterval - parseNow.Sub(parseLastInvoke)
		if parseTimer != nil {
			parseTimer.Stop()
		}
		parseTimer = time.AfterFunc(parseWait, func() {
			parseMu.Lock()
			if !isPending {
				parseTimer = nil
				parseMu.Unlock()
				return
			}
			parseEventCopy := parseLatest
			isPending = false
			parseLastInvoke = time.Now()
			parseTimer = nil
			parseMu.Unlock()
			invokeEventCallback(parseCallback, parseEventCopy)
		})
		parseMu.Unlock()
	}
}

// appendNormalizedChild is a core package helper.
func appendNormalizedChild(parseDst *[]ui.Node, parseValue any) {
	switch parseTyped := parseValue.(type) {
	case nil:
		return
	case ui.Node:
		// A typed-nil node (for example the result of If(false, ...)) is a
		// non-child, exactly like an untyped nil.
		if parseTyped != nil {
			*parseDst = append(*parseDst, parseTyped)
		}
	case string:
		*parseDst = append(*parseDst, Text(parseTyped))
	case fmt.Stringer:
		*parseDst = append(*parseDst, Text(formatStringerText(parseTyped)))
	case func() string:
		*parseDst = append(*parseDst, Text(parseTyped))
	case []ui.Node:
		for _, parseChild := range parseTyped {
			appendNormalizedChild(parseDst, parseChild)
		}
	case []string:
		for _, parseChild2 := range parseTyped {
			appendNormalizedChild(parseDst, parseChild2)
		}
	case []any:
		for _, parseChild3 := range parseTyped {
			appendNormalizedChild(parseDst, parseChild3)
		}
	default:
		parseValueOf := reflect.ValueOf(parseValue)
		if parseValueOf.IsValid() {
			switch parseValueOf.Kind() {
			case reflect.Slice, reflect.Array:
				for parseIndex := 0; parseIndex < parseValueOf.Len(); parseIndex++ {
					appendNormalizedChild(parseDst, parseValueOf.Index(parseIndex).Interface())
				}
				return
			}
		}
		*parseDst = append(*parseDst, Text(parseTyped))
	}
}

// appendClassFragments is a core package helper.
func appendClassFragments(parseDst *[]string, parseValues ...any) {
	for _, parseValue := range parseValues {
		switch parseTyped := parseValue.(type) {
		case nil:
			continue
		case string:
			for parseFragment := range strings.FieldsSeq(parseTyped) {
				if parseFragment != "" {
					*parseDst = append(*parseDst, parseFragment)
				}
			}
		case fmt.Stringer:
			appendClassFragments(parseDst, formatStringerText(parseTyped))
		case []string:
			for _, parseEntry := range parseTyped {
				appendClassFragments(parseDst, parseEntry)
			}
		case []any:
			appendClassFragments(parseDst, parseTyped...)
		default:
			parseValueOf := reflect.ValueOf(parseValue)
			if parseValueOf.IsValid() {
				switch parseValueOf.Kind() {
				case reflect.Slice, reflect.Array:
					for parseIndex := 0; parseIndex < parseValueOf.Len(); parseIndex++ {
						appendClassFragments(parseDst, parseValueOf.Index(parseIndex).Interface())
					}
					continue
				}
			}
			appendClassFragments(parseDst, fmt.Sprint(parseTyped))
		}
	}
}

// toHandler is a core package helper.
func toHandler(parseCallback any) ui.Handler {
	switch parseTyped := parseCallback.(type) {
	case nil:
		return ui.Handler{}
	case ui.Handler:
		return parseTyped
	case runtime.PassiveEventHandler:
		parseWrapped := toHandler(parseTyped.Handler)
		if parseWrapped.Value() == nil {
			return ui.Handler{}
		}
		return ui.WrapHandler(runtime.PassiveEventHandler{Handler: parseWrapped.Value()})
	}
	return ui.UseEvent(parseCallback)
}

// invokeEventCallback is a core package helper.
func invokeEventCallback(parseCallback any, parseEvent ui.Event) {
	if parseCallback == nil {
		return
	}
	parseValue := reflect.ValueOf(parseCallback)
	if !parseValue.IsValid() || parseValue.Kind() != reflect.Func {
		return
	}
	parseCallbackType := parseValue.Type()
	switch parseCallbackType.NumIn() {
	case 0:
		parseValue.Call(nil)
	case 1:
		parseEventValue := reflect.ValueOf(parseEvent)
		parseArgType := parseCallbackType.In(0)
		if parseEventValue.Type().AssignableTo(parseArgType) {
			parseValue.Call([]reflect.Value{parseEventValue})
			return
		}
		if parseEventValue.Type().ConvertibleTo(parseArgType) {
			parseValue.Call([]reflect.Value{parseEventValue.Convert(parseArgType)})
		}
	}
}

// cloneStringMap is a core package helper.
func cloneStringMap(parseInput map[string]string) map[string]string {
	if len(parseInput) == 0 {
		return nil
	}
	parseClone := make(map[string]string, len(parseInput))
	maps.Copy(parseClone, parseInput)
	return parseClone
}

// cloneProps is a core package helper.
func cloneProps(parseInput Props) Props {
	parseClone := parseInput
	parseClone.Style = cloneStringMap(parseInput.Style)
	parseClone.Data = cloneStringMap(parseInput.Data)
	parseClone.Aria = cloneStringMap(parseInput.Aria)
	parseClone.Raw = cloneAnyMap(parseInput.Raw)
	parseClone.DataAttrs = slices.Clone(parseInput.DataAttrs)
	return parseClone
}

// mergeStringMap is a core package helper.
func mergeStringMap(parseDst map[string]string, parseValues map[string]string) map[string]string {
	if len(parseValues) == 0 {
		return parseDst
	}
	if parseDst == nil {
		parseDst = make(map[string]string, len(parseValues))
	}
	maps.Copy(parseDst, parseValues)
	return parseDst
}

// cloneAnyMap is a core package helper.
func cloneAnyMap(parseInput map[string]any) map[string]any {
	if len(parseInput) == 0 {
		return nil
	}
	parseClone := make(map[string]any, len(parseInput))
	maps.Copy(parseClone, parseInput)
	return parseClone
}

// mergeAnyMap is a core package helper.
func mergeAnyMap(parseDst map[string]any, parseValues map[string]any) map[string]any {
	if len(parseValues) == 0 {
		return parseDst
	}
	if parseDst == nil {
		parseDst = make(map[string]any, len(parseValues))
	}
	maps.Copy(parseDst, parseValues)
	return parseDst
}

// MapIndexed renders a typed slice into ui.Node values with the element index,
// preserving order. It is Map with the index threaded into the render callback.
func MapIndexed[T any](parseItems []T, render func(parseIndex int, parseItem T) ui.Node) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	parseNodes := make([]ui.Node, 0, len(parseItems))
	for parseIndex, parseItem := range parseItems {
		parseNodes = append(parseNodes, render(parseIndex, parseItem))
	}
	return parseNodes
}

// MapKeyedIndexed renders a typed slice into keyed ui.Node values with the
// element index threaded into both the key and the render callback.
func MapKeyedIndexed[T any](parseItems []T, parseKey func(parseIndex int, parseItem T) any, render func(parseIndex int, parseItem T) ui.Node) []ui.Node {
	if len(parseItems) == 0 {
		return nil
	}

	parseNodes := make([]ui.Node, 0, len(parseItems))
	for parseIndex, parseItem := range parseItems {
		parseNodes = append(parseNodes, WithKey(render(parseIndex, parseItem), parseKey(parseIndex, parseItem)))
	}
	return parseNodes
}

// MapOr renders the mapped slice as a fragment when items exist, otherwise the
// fallback node. It removes the hand-written IfElse(len==0, empty, Map(...))
// empty-state idiom.
func MapOr[T any](parseItems []T, render func(T) ui.Node, parseFallback ui.Node) ui.Node {
	if len(parseItems) == 0 {
		return parseFallback
	}
	return Fragment(Map(parseItems, render)...)
}

// MapKeyedOr renders the keyed mapped slice as a fragment when items exist,
// otherwise the fallback node. It is MapOr with per-item reconciliation keys,
// for empty-state lists whose rows must keep identity across reorders and
// removals.
func MapKeyedOr[T any](parseItems []T, parseKey func(T) any, render func(T) ui.Node, parseFallback ui.Node) ui.Node {
	if len(parseItems) == 0 {
		return parseFallback
	}
	return Fragment(MapKeyed(parseItems, parseKey, render)...)
}

// Range renders parseCount nodes, invoking render with each index from 0 to
// parseCount-1. A non-positive count renders nothing.
func Range(parseCount int, render func(parseIndex int) ui.Node) []ui.Node {
	if parseCount <= 0 {
		return nil
	}

	parseNodes := make([]ui.Node, 0, parseCount)
	for parseIndex := range parseCount {
		parseNodes = append(parseNodes, render(parseIndex))
	}
	return parseNodes
}

// Repeat renders the same node parseCount times. A non-positive count renders
// nothing. Use Range when each instance must differ or carry a distinct key.
func Repeat(parseCount int, parseNode ui.Node) []ui.Node {
	if parseCount <= 0 {
		return nil
	}

	parseNodes := make([]ui.Node, 0, parseCount)
	for range parseCount {
		parseNodes = append(parseNodes, parseNode)
	}
	return parseNodes
}

// MaybeOr renders from the pointed value when present, otherwise the fallback
// node. It is Maybe with an else branch.
func MaybeOr[T any](parseValue *T, render func(T) ui.Node, parseFallback ui.Node) ui.Node {
	if parseValue == nil {
		return parseFallback
	}
	return render(*parseValue)
}

// CondBranch describes one boolean branch in a Cond expression helper.
type CondBranch struct {
	isCondition bool
	node        ui.Node
	isDefault   bool
}

// Match creates a boolean branch for Cond. The first branch whose condition is
// true wins.
func Match(isCondition bool, parseNode ui.Node) CondBranch {
	return CondBranch{isCondition: isCondition, node: parseNode}
}

// Otherwise creates the fallback branch for Cond, taken only when no Match
// condition is true. It is the boolean-chain analogue of Switch's Default.
func Otherwise(parseNode ui.Node) CondBranch {
	return CondBranch{node: parseNode, isDefault: true}
}

// Cond returns the node of the first branch whose condition is true, otherwise
// the Otherwise branch, otherwise nil. It fills the gap between IfElse (two-way)
// and Switch (value-equality) for three-or-more boolean conditions.
func Cond(parseBranches ...CondBranch) ui.Node {
	var parseFallback ui.Node
	for _, parseBranch := range parseBranches {
		if parseBranch.isDefault {
			if parseFallback == nil {
				parseFallback = parseBranch.node
			}
			continue
		}
		if parseBranch.isCondition {
			return parseBranch.node
		}
	}
	return parseFallback
}

// AttrIf applies a raw attribute only when the condition is true, otherwise it
// is a no-op option (nil, which PropsOf/WithProps skip).
func AttrIf(isCondition bool, parseKey string, parseValue any) PropOption {
	if !isCondition {
		return nil
	}
	return Attr(parseKey, parseValue)
}

// ClassIf sets the class attribute only when the condition is true, otherwise it
// is a no-op option. For composing one class string from many conditions use
// ClassNames with When instead.
func ClassIf(isCondition bool, parseClass string) PropOption {
	if !isCondition {
		return nil
	}
	return Class(parseClass)
}

// StyleIf applies inline styles only when the condition is true, otherwise it is
// a no-op option.
func StyleIf(isCondition bool, parseValues map[string]string) PropOption {
	if !isCondition {
		return nil
	}
	return Style(parseValues)
}

// StyleVar sets a single inline style property, typically a CSS custom property
// such as "--accent". It is Style with one entry.
func StyleVar(parseName string, parseValue string) PropOption {
	return Style(map[string]string{parseName: parseValue})
}

// MergeProps overlays parseOverride onto parseBase: each non-zero scalar field of
// parseOverride wins, DataAttrs is replaced as a scalar value, and the
// Style/Data/Aria/Raw maps are unioned with
// parseOverride taking precedence per key. Neither input is mutated. Use it to
// forward and override props through a wrapper component.
//
// The scalar overlay uses reflection DELIBERATELY: Props has ~50 fields (and a
// growing set of ~30 event handlers), so a hand-written field-by-field merge
// would silently drop any newly added field until someone remembered to extend
// it. Reflection auto-covers every field via IsZero. This is not a per-element
// hot path — Tag/CreateElement never call MergeProps; it runs only on explicit
// prop composition (wrappers, DefaultProps) — so the reflection cost is
// negligible. Do NOT "optimize" it into an explicit merge without a full-field
// parity guard (see TestMergePropsCoversEveryField).
func MergeProps(parseBase Props, parseOverride Props) Props {
	parseResult := cloneProps(parseBase)
	parseResultValue := reflect.ValueOf(&parseResult).Elem()
	parseOverrideValue := reflect.ValueOf(parseOverride)
	for parseIndex := 0; parseIndex < parseOverrideValue.NumField(); parseIndex++ {
		parseField := parseOverrideValue.Field(parseIndex)
		if parseField.Kind() == reflect.Map {
			continue // the four maps are unioned explicitly below
		}
		if !parseField.IsZero() && parseResultValue.Field(parseIndex).CanSet() {
			parseResultValue.Field(parseIndex).Set(parseField)
		}
	}
	parseResult.Style = mergeStringMap(parseResult.Style, parseOverride.Style)
	parseResult.Data = mergeStringMap(parseResult.Data, parseOverride.Data)
	parseResult.Aria = mergeStringMap(parseResult.Aria, parseOverride.Aria)
	parseResult.Raw = mergeAnyMap(parseResult.Raw, parseOverride.Raw)
	if parseOverride.Value != "" {
		// An override Value must beat a base value="" kept in Raw (see Value).
		if parseStale, hasStale := parseResult.Raw["value"]; hasStale && parseStale == "" {
			delete(parseResult.Raw, "value")
		}
	}
	return parseResult
}

// DefaultProps returns parseProps with parseDefaults filling only the fields
// parseProps leaves zero. Explicit values in parseProps always win.
func DefaultProps(parseProps Props, parseDefaults Props) Props {
	return MergeProps(parseDefaults, parseProps)
}

// TextLines splits text on newlines into text nodes separated by <br> elements,
// preserving blank lines. A string with no newline yields a single text node.
func TextLines(parseText string) []ui.Node {
	parseSplit := strings.Split(parseText, "\n")
	parseNodes := make([]ui.Node, 0, len(parseSplit)*2)
	for parseIndex, parseLine := range parseSplit {
		if parseIndex > 0 {
			parseNodes = append(parseNodes, Br(Props{}))
		}
		parseNodes = append(parseNodes, Text(parseLine))
	}
	return parseNodes
}

// Show returns the node when the condition is true; otherwise it returns the
// same node with the hidden attribute set so it stays mounted but is not
// displayed. Use If/Unless instead when the node should be removed from the tree.
func Show(isCondition bool, parseNode ui.Node) ui.Node {
	if parseNode == nil || isCondition {
		return parseNode
	}
	parseClone := *parseNode
	if parseNode.Props != nil {
		parseClone.Props = cloneAnyMap(parseNode.Props)
	} else {
		// Typed fast-lane nodes materialize their attribute view first so the
		// hidden flag joins (rather than replaces) the existing attributes.
		parseClone.Props = runtime.EnsureElementProps(&parseClone)
		if parseClone.Props == nil {
			parseClone.Props = make(map[string]any, 1)
		}
	}
	parseClone.Props["hidden"] = true
	runtime.RefreshElementHostProps(&parseClone)
	return &parseClone
}

// WithChildren appends children to an already-built node and returns it. Nil
// children are skipped.
func WithChildren(parseNode ui.Node, parseChildren ...ui.Node) ui.Node {
	if parseNode == nil {
		return nil
	}
	// A single text child may be stored directly on the host element; demote
	// it to an explicit child node before appending more children.
	runtime.DemoteDirectTextChild(parseNode)
	for _, parseChild := range parseChildren {
		if parseChild != nil {
			runtime.MarkElementFragmentChild(parseNode, parseChild)
			parseNode.Children = append(parseNode.Children, parseChild)
		}
	}
	return parseNode
}
