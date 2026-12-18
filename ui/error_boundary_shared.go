package ui

import (
	"reflect"

	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

// createErrorBoundaryElement builds an error-boundary element from typed or untyped props.
func createErrorBoundaryElement(parseBoundary runtimeErrorBoundaryComponent, parseRawProps any) Node {
	runtimeBoundary := parseBoundary.runtimeErrorBoundary()
	if runtimeBoundary == nil {
		return nil
	}

	switch props := parseRawProps.(type) {
	case ErrorBoundaryProps:
		return createTypedErrorBoundaryElement(runtimeBoundary, &props)
	case *ErrorBoundaryProps:
		if props == nil {
			return runtime.CreateElementOwned(runtimeBoundary, map[string]any{})
		}
		return createTypedErrorBoundaryElement(runtimeBoundary, props)
	}

	propsMap := map[string]any{}
	if fallback, ok := extractErrorBoundaryFallback(parseRawProps); ok {
		propsMap["fallback"] = fallback
	}
	if fallback, ok := extractErrorBoundaryErrorFallback(parseRawProps); ok {
		propsMap["errorFallback"] = fallback
	}
	if onError, ok := extractErrorBoundaryOnError(parseRawProps); ok {
		propsMap["onError"] = onError
	}
	if keys := extractErrorBoundaryResetKeys(parseRawProps); len(keys) > 0 {
		propsMap["resetKeys"] = keys
	}

	children := extractErrorBoundaryChildren(parseRawProps)
	return runtime.CreateElementOwned(runtimeBoundary, propsMap, children...)
}

// createTypedErrorBoundaryElement builds an error-boundary element from ErrorBoundaryProps without reflection.
func createTypedErrorBoundaryElement(runtimeBoundary *runtime.ErrorBoundaryType, props *ErrorBoundaryProps) Node {
	propsMap := map[string]any{}
	if props.Fallback != nil {
		propsMap["fallback"] = props.Fallback
	}
	if props.ErrorFallback != nil {
		propsMap["errorFallback"] = props.ErrorFallback
	}
	if props.OnError != nil {
		propsMap["onError"] = props.OnError
	}
	if len(props.ResetKeys) > 0 {
		propsMap["resetKeys"] = props.ResetKeys
	}
	children := coalesceTypedChildren(props.Child, props.Children)
	return runtime.CreateElementOwned(runtimeBoundary, propsMap, children...)
}

// coalesceTypedChildren flattens typed Child and Children fields into an ordered []any without reflection.
func coalesceTypedChildren(child Node, children []Node) []any {
	if child == nil && len(children) == 0 {
		return nil
	}
	capacity := len(children)
	if child != nil {
		capacity++
	}
	out := make([]any, 0, capacity)
	if child != nil {
		out = append(out, child)
	}
	return appendNonNilNodes(out, children)
}

// extractErrorBoundaryFallback is a core package helper.
func extractErrorBoundaryFallback(parseRawProps any) (Node, bool) {
	if parseRawProps == nil {
		return nil, false
	}
	switch props := parseRawProps.(type) {
	case map[string]any:
		return mapBoundaryNode(props, "fallback", "Fallback")
	case ErrorBoundaryProps:
		return props.Fallback, props.Fallback != nil
	case *ErrorBoundaryProps:
		if props == nil {
			return nil, false
		}
		return props.Fallback, props.Fallback != nil
	}
	parseValue := dereferenceStructValue(parseRawProps)
	if !parseValue.IsValid() {
		return nil, false
	}
	parseField := parseValue.FieldByName("Fallback")
	if !parseField.IsValid() || !parseField.CanInterface() {
		return nil, false
	}
	fallback, ok := reflect.TypeAssert[*runtime.Element](parseField)
	return fallback, ok && fallback != nil
}

// extractErrorBoundaryErrorFallback is a core package helper.
func extractErrorBoundaryErrorFallback(parseRawProps any) (func(error, func()) Node, bool) {
	if parseRawProps == nil {
		return nil, false
	}
	switch props := parseRawProps.(type) {
	case map[string]any:
		return mapBoundaryFallback(props, "errorFallback", "ErrorFallback")
	case ErrorBoundaryProps:
		return props.ErrorFallback, props.ErrorFallback != nil
	case *ErrorBoundaryProps:
		if props == nil {
			return nil, false
		}
		return props.ErrorFallback, props.ErrorFallback != nil
	}
	parseValue := dereferenceStructValue(parseRawProps)
	if !parseValue.IsValid() {
		return nil, false
	}
	parseField := parseValue.FieldByName("ErrorFallback")
	if !parseField.IsValid() || !parseField.CanInterface() {
		return nil, false
	}
	fallback, ok := reflect.TypeAssert[func(error, func()) *runtime.Element](parseField)
	return fallback, ok && fallback != nil
}

// extractErrorBoundaryOnError is a core package helper.
func extractErrorBoundaryOnError(parseRawProps any) (func(error), bool) {
	if parseRawProps == nil {
		return nil, false
	}
	switch props := parseRawProps.(type) {
	case map[string]any:
		return mapBoundaryOnError(props, "onError", "OnError")
	case ErrorBoundaryProps:
		return props.OnError, props.OnError != nil
	case *ErrorBoundaryProps:
		if props == nil {
			return nil, false
		}
		return props.OnError, props.OnError != nil
	}
	parseValue := dereferenceStructValue(parseRawProps)
	if !parseValue.IsValid() {
		return nil, false
	}
	parseField := parseValue.FieldByName("OnError")
	if !parseField.IsValid() || !parseField.CanInterface() {
		return nil, false
	}
	onError, ok := reflect.TypeAssert[func(error)](parseField)
	return onError, ok && onError != nil
}

// extractErrorBoundaryResetKeys is a core package helper.
func extractErrorBoundaryResetKeys(parseRawProps any) []any {
	if parseRawProps == nil {
		return nil
	}
	switch props := parseRawProps.(type) {
	case map[string]any:
		for _, key := range []string{"resetKeys", "ResetKeys"} {
			if keys, ok := props[key].([]any); ok {
				return keys
			}
		}
		return nil
	case ErrorBoundaryProps:
		return props.ResetKeys
	case *ErrorBoundaryProps:
		if props == nil {
			return nil
		}
		return props.ResetKeys
	}
	parseValue := dereferenceStructValue(parseRawProps)
	if !parseValue.IsValid() {
		return nil
	}
	parseField := parseValue.FieldByName("ResetKeys")
	if !parseField.IsValid() || !parseField.CanInterface() {
		return nil
	}
	keys, _ := reflect.TypeAssert[[]any](parseField)
	return keys
}

// extractErrorBoundaryChildren resolves the ErrorBoundary's Child/Children props. The shared
// coalesceChildren helper does the work (one extraction implementation across all boundaries).
func extractErrorBoundaryChildren(parseRawProps any) []any {
	switch props := parseRawProps.(type) {
	case ErrorBoundaryProps:
		return coalesceTypedChildren(props.Child, props.Children)
	case *ErrorBoundaryProps:
		if props == nil {
			return nil
		}
		return coalesceTypedChildren(props.Child, props.Children)
	}
	return coalesceChildren(parseRawProps)
}

// dereferenceStructValue is a core package helper.
func dereferenceStructValue(parseRawProps any) reflect.Value {
	parseValue := reflect.ValueOf(parseRawProps)
	for parseValue.IsValid() && parseValue.Kind() == reflect.Pointer {
		if parseValue.IsNil() {
			return reflect.Value{}
		}
		parseValue = parseValue.Elem()
	}
	if !parseValue.IsValid() || parseValue.Kind() != reflect.Struct {
		return reflect.Value{}
	}
	return parseValue
}

// mapBoundaryNode is a core package helper.
func mapBoundaryNode(parseProps map[string]any, parseKeys ...string) (Node, bool) {
	for _, parseKey := range parseKeys {
		parseFallback, parseOk := parseProps[parseKey].(*runtime.Element)
		if parseOk && parseFallback != nil {
			return parseFallback, true
		}
	}
	return nil, false
}

// mapBoundaryFallback is a core package helper.
func mapBoundaryFallback(parseProps map[string]any, parseKeys ...string) (func(error, func()) Node, bool) {
	for _, parseKey := range parseKeys {
		parseFallback, parseOk := parseProps[parseKey].(func(error, func()) *runtime.Element)
		if parseOk && parseFallback != nil {
			return parseFallback, true
		}
	}
	return nil, false
}

// mapBoundaryOnError is a core package helper.
func mapBoundaryOnError(parseProps map[string]any, parseKeys ...string) (func(error), bool) {
	for _, parseKey := range parseKeys {
		parseOnError, parseOk := parseProps[parseKey].(func(error))
		if parseOk && parseOnError != nil {
			return parseOnError, true
		}
	}
	return nil, false
}
