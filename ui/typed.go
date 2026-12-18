package ui

import (
	"reflect"
	"unsafe"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

// Typed registers a props-taking component once and returns a constructor
// that creates its elements without any reflection on the render path.
//
// A component passed to CreateElement with a custom props struct renders
// through a reflect.Value.Call trampoline on every render — measurable
// overhead in wasm, where reflection is expensive. Typed builds a statically
// dispatched renderer instead:
//
//	var HookCell = ui.Typed(renderHookCell) // package level, once
//	...
//	HookCell(HookCellProps{Index: i})       // in render bodies
//
// The returned constructor is equivalent to
// ui.CreateElement(component, props): same component identity (handle
// cache), same reconciliation, hooks work unchanged. Mixing is safe — plain
// CreateElement calls for the same function value keep the static renderer
// (the implementation-identity guard skips re-registration).
//
// PASS A STABLE FUNCTION VALUE — a declared func, resolved once at package
// level, as shown above. Typed owns its handle for the process lifetime and
// installs a renderer on it, which is the deliberate form of the swap that
// getComponentHandle refuses to do accidentally (see the identity discussion in
// component_handle_shared.go). Calling Typed with a freshly built closure — or
// calling it per render — registers a separate handle each time: correct output,
// but it re-does the registration work Typed exists to do once, and the
// no-reflection renderer stops being shared.
func Typed[P any](parseComponent func(P) Node) func(P) Node {
	handle := getComponentHandleWithRenderer(parseComponent, buildTypedMapRenderer[P])
	configureTypedComponentHandle(handle, parseComponent)
	return func(props P) Node {
		return runtime.CreateTypedComponentElement(handle, props)
	}
}

// CreateElementTyped resolves and caches a typed component handle and creates a
// component element without wrapping props in a map or invoking reflection.
func CreateElementTyped[P any](component func(P) Node, props P) Node {
	if component == nil {
		return nil
	}
	handle := getComponentHandleWithRenderer(component, buildTypedMapRenderer[P])
	if _, configured := handle.EqualTypedProps(nil, nil); !configured {
		configureTypedComponentHandle(handle, component)
	}
	return runtime.CreateTypedComponentElement(handle, props)
}

func configureTypedComponentHandle[P any](handle *runtime.ComponentType, component func(P) Node) {
	// Set the renderers before the props comparer so concurrent callers observing
	// EqualTypedProps as configured always see both renderers initialized.
	handle.SetImplementationRenderer(component, buildTypedMapRenderer[P]())
	handle.SetImplementationTypedRenderer(component, buildTypedPropsRenderer[P]())
	handle.SetTypedPropsEqual(buildTypedPropsEqual[P]())
}

func buildTypedMapRenderer[P any]() func(any, map[string]any) *runtime.Element {
	return func(implementation any, rawProps map[string]any) *runtime.Element {
		typedImpl, ok := implementation.(func(P) Node)
		if !ok {
			// Hot reload swapped in a different implementation shape; fall
			// back to the generic renderer rather than dropping the render.
			return renderComponent(implementation, rawProps)
		}
		var props P
		if provided, ok := rawProps[propsKey].(P); ok {
			props = provided
		}
		return typedImpl(props)
	}
}

func buildTypedPropsRenderer[P any]() func(any, any) *runtime.Element {
	return func(implementation any, rawProps any) *runtime.Element {
		typedImpl, ok := implementation.(func(P) Node)
		if !ok {
			return renderComponent(implementation, map[string]any{propsKey: rawProps})
		}
		props, _ := rawProps.(P)
		return typedImpl(props)
	}
}

// buildTypedPropsEqual constructs one comparer per Typed registration. Values
// with ordinary comparable types retain exact Go equality. Structs/arrays that
// contain slices, maps, pointers, or functions use conservative shallow
// identity for those reference fields and exact equality for scalar fields.
// A false result merely rerenders; a true result always means the observable
// typed payload is unchanged under the framework's shallow dependency model.
func buildTypedPropsEqual[P any]() func(any, any) bool {
	propsType := reflect.TypeFor[P]()
	comparableKind := classifyTypedPropsComparability(propsType)
	if comparableKind == typedPropsAlwaysComparable {
		return func(left, right any) bool {
			if _, leftOK := left.(P); !leftOK {
				return false
			}
			if _, rightOK := right.(P); !rightOK {
				return false
			}
			return left == right
		}
	}
	if comparableKind == typedPropsNeverComparable && propsType != nil && propsType.Kind() == reflect.Struct {
		if fieldPlan, ok := compileTypedStructEq(propsType); ok {
			// Structs larger than a pointer are never direct-iface in Go, so
			// the interface data word points directly to the value without
			// copying or heap-escaping left/right.
			if propsType.Size() > unsafe.Sizeof(uintptr(0)) {
				return func(left, right any) bool {
					if _, leftOK := left.(P); !leftOK {
						return false
					}
					if _, rightOK := right.(P); !rightOK {
						return false
					}
					lh := (*[2]unsafe.Pointer)(unsafe.Pointer(&left))
					rh := (*[2]unsafe.Pointer)(unsafe.Pointer(&right))
					if lh[1] == rh[1] {
						return true
					}
					return compareCompiledStructFields(fieldPlan, lh[1], rh[1])
				}
			}
			return func(left, right any) bool {
				leftTyped, leftOK := left.(P)
				rightTyped, rightOK := right.(P)
				if !leftOK || !rightOK {
					return false
				}
				return compareCompiledStructFields(fieldPlan, unsafe.Pointer(&leftTyped), unsafe.Pointer(&rightTyped))
			}
		}
	}
	return func(left, right any) bool {
		leftTyped, leftOK := left.(P)
		rightTyped, rightOK := right.(P)
		if !leftOK || !rightOK {
			return false
		}
		leftValue := reflect.ValueOf(leftTyped)
		rightValue := reflect.ValueOf(rightTyped)
		if comparableKind == typedPropsDynamicComparability && leftValue.Comparable() && rightValue.Comparable() {
			return left == right
		}
		return shallowTypedPropsEqualValue(leftValue, rightValue)
	}
}

type typedFieldEqKind uint8

const (
	typedFieldString typedFieldEqKind = iota
	typedFieldBool
	typedFieldInt
	typedFieldInt8
	typedFieldInt16
	typedFieldInt32
	typedFieldInt64
	typedFieldUint
	typedFieldUint8
	typedFieldUint16
	typedFieldUint32
	typedFieldUint64
	typedFieldUintptr
	typedFieldFloat32
	typedFieldFloat64
	typedFieldComplex64
	typedFieldComplex128
	typedFieldSlice
	typedFieldPtrLike
	typedFieldFunc
)

type typedFieldEq struct {
	offset uintptr
	kind   typedFieldEqKind
}

type rawSliceHeader struct {
	data unsafe.Pointer
	len  int
	cap  int
}

func compileTypedStructEq(t reflect.Type) ([]typedFieldEq, bool) {
	var plan []typedFieldEq
	if !appendCompiledStructFields(&plan, t, 0) {
		return nil, false
	}
	return plan, true
}

func appendCompiledStructFields(plan *[]typedFieldEq, t reflect.Type, baseOffset uintptr) bool {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		off := baseOffset + f.Offset
		switch f.Type.Kind() {
		case reflect.Struct:
			if !appendCompiledStructFields(plan, f.Type, off) {
				return false
			}
		case reflect.String:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldString})
		case reflect.Bool:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldBool})
		case reflect.Int:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldInt})
		case reflect.Int8:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldInt8})
		case reflect.Int16:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldInt16})
		case reflect.Int32:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldInt32})
		case reflect.Int64:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldInt64})
		case reflect.Uint:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUint})
		case reflect.Uint8:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUint8})
		case reflect.Uint16:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUint16})
		case reflect.Uint32:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUint32})
		case reflect.Uint64:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUint64})
		case reflect.Uintptr:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldUintptr})
		case reflect.Float32:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldFloat32})
		case reflect.Float64:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldFloat64})
		case reflect.Complex64:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldComplex64})
		case reflect.Complex128:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldComplex128})
		case reflect.Slice:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldSlice})
		case reflect.Map, reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldPtrLike})
		case reflect.Func:
			*plan = append(*plan, typedFieldEq{offset: off, kind: typedFieldFunc})
		default:
			return false
		}
	}
	return true
}

func compareCompiledStructFields(plan []typedFieldEq, left, right unsafe.Pointer) bool {
	for i := range plan {
		f := plan[i]
		la := unsafe.Add(left, f.offset)
		ra := unsafe.Add(right, f.offset)
		switch f.kind {
		case typedFieldString:
			if *(*string)(la) != *(*string)(ra) {
				return false
			}
		case typedFieldBool:
			if *(*bool)(la) != *(*bool)(ra) {
				return false
			}
		case typedFieldInt:
			if *(*int)(la) != *(*int)(ra) {
				return false
			}
		case typedFieldInt8:
			if *(*int8)(la) != *(*int8)(ra) {
				return false
			}
		case typedFieldInt16:
			if *(*int16)(la) != *(*int16)(ra) {
				return false
			}
		case typedFieldInt32:
			if *(*int32)(la) != *(*int32)(ra) {
				return false
			}
		case typedFieldInt64:
			if *(*int64)(la) != *(*int64)(ra) {
				return false
			}
		case typedFieldUint:
			if *(*uint)(la) != *(*uint)(ra) {
				return false
			}
		case typedFieldUint8:
			if *(*uint8)(la) != *(*uint8)(ra) {
				return false
			}
		case typedFieldUint16:
			if *(*uint16)(la) != *(*uint16)(ra) {
				return false
			}
		case typedFieldUint32:
			if *(*uint32)(la) != *(*uint32)(ra) {
				return false
			}
		case typedFieldUint64:
			if *(*uint64)(la) != *(*uint64)(ra) {
				return false
			}
		case typedFieldUintptr:
			if *(*uintptr)(la) != *(*uintptr)(ra) {
				return false
			}
		case typedFieldFloat32:
			if *(*float32)(la) != *(*float32)(ra) {
				return false
			}
		case typedFieldFloat64:
			if *(*float64)(la) != *(*float64)(ra) {
				return false
			}
		case typedFieldComplex64:
			if *(*complex64)(la) != *(*complex64)(ra) {
				return false
			}
		case typedFieldComplex128:
			if *(*complex128)(la) != *(*complex128)(ra) {
				return false
			}
		case typedFieldSlice:
			ls := (*rawSliceHeader)(la)
			rs := (*rawSliceHeader)(ra)
			if ls.len != rs.len || ls.data != rs.data {
				return false
			}
		case typedFieldPtrLike:
			if *(*unsafe.Pointer)(la) != *(*unsafe.Pointer)(ra) {
				return false
			}
		case typedFieldFunc:
			if *(*unsafe.Pointer)(la) != nil || *(*unsafe.Pointer)(ra) != nil {
				return false
			}
		}
	}
	return true
}

type typedPropsComparability uint8

const (
	typedPropsNeverComparable typedPropsComparability = iota
	typedPropsAlwaysComparable
	typedPropsDynamicComparability
)

// classifyTypedPropsComparability moves type-stable work to Typed registration.
// Interface-containing comparable types still need a per-value check because
// their dynamic values may be uncomparable.
func classifyTypedPropsComparability(parseType reflect.Type) typedPropsComparability {
	if parseType == nil {
		return typedPropsNeverComparable
	}
	if !parseType.Comparable() {
		return typedPropsNeverComparable
	}
	if typedPropsContainsInterface(parseType) {
		return typedPropsDynamicComparability
	}
	return typedPropsAlwaysComparable
}

func typedPropsContainsInterface(parseType reflect.Type) bool {
	switch parseType.Kind() {
	case reflect.Interface:
		return true
	case reflect.Struct:
		for parseIndex := 0; parseIndex < parseType.NumField(); parseIndex++ {
			if typedPropsContainsInterface(parseType.Field(parseIndex).Type) {
				return true
			}
		}
	case reflect.Array:
		return typedPropsContainsInterface(parseType.Elem())
	}
	return false
}

func shallowTypedPropsEqualValue(parseLeft, parseRight reflect.Value) bool {
	if !parseLeft.IsValid() || !parseRight.IsValid() {
		return parseLeft.IsValid() == parseRight.IsValid()
	}
	if parseLeft.Type() != parseRight.Type() {
		return false
	}
	switch parseLeft.Kind() {
	case reflect.Interface:
		if parseLeft.IsNil() || parseRight.IsNil() {
			return parseLeft.IsNil() && parseRight.IsNil()
		}
		return shallowTypedPropsEqualValue(parseLeft.Elem(), parseRight.Elem())
	case reflect.Struct:
		for parseIndex := 0; parseIndex < parseLeft.NumField(); parseIndex++ {
			if !shallowTypedPropsEqualValue(parseLeft.Field(parseIndex), parseRight.Field(parseIndex)) {
				return false
			}
		}
		return true
	case reflect.Array:
		for parseIndex := 0; parseIndex < parseLeft.Len(); parseIndex++ {
			if !shallowTypedPropsEqualValue(parseLeft.Index(parseIndex), parseRight.Index(parseIndex)) {
				return false
			}
		}
		return true
	case reflect.Slice:
		return parseLeft.IsNil() == parseRight.IsNil() && parseLeft.Len() == parseRight.Len() && parseLeft.Pointer() == parseRight.Pointer()
	case reflect.Map, reflect.Pointer, reflect.Chan, reflect.UnsafePointer:
		return parseLeft.IsNil() == parseRight.IsNil() && parseLeft.Pointer() == parseRight.Pointer()
	case reflect.Func:
		return parseLeft.IsNil() && parseRight.IsNil()
	case reflect.String:
		return parseLeft.String() == parseRight.String()
	case reflect.Bool:
		return parseLeft.Bool() == parseRight.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return parseLeft.Int() == parseRight.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return parseLeft.Uint() == parseRight.Uint()
	case reflect.Float32, reflect.Float64:
		return parseLeft.Float() == parseRight.Float()
	case reflect.Complex64, reflect.Complex128:
		return parseLeft.Complex() == parseRight.Complex()
	default:
		return false
	}
}
