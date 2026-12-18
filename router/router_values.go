package router

import (
	"fmt"
	"iter"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/monstercameron/GoWebComponents/v8/internal/errcode"
)

// Attrs holds route props and loader attributes passed to route components.
type Attrs map[string]any

// As returns the typed value for key if present in the attributes and assignable to T.
func (a Attrs) As[T any](key string) (T, bool) {
	var zero T
	if a == nil {
		return zero, false
	}
	raw, ok := a[key]
	if !ok {
		return zero, false
	}
	typed, ok := raw.(T)
	if !ok {
		return zero, false
	}
	return typed, true
}

// Query provides read-only access to parsed query values.
type Query struct {
	values url.Values
}

// SearchParams provides query values plus navigation helpers that preserve the current path.
type SearchParams struct {
	values   url.Values
	navigate func(url.Values)
	replace  func(url.Values)
}

// Params provides read-only access to matched route params.
type Params struct {
	values map[string]string
}

// ParamValue is the set of scalar types Params.As, Query.As, SearchParams.As,
// and Location.ParamAs can decode a parameter into.
type ParamValue interface {
	~string | ~bool | ~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~float32 | ~float64
}

// Get returns the first value for a query key or an empty string.
func (q Query) Get(parseKey string) string {
	if q.values == nil {
		return ""
	}
	return q.values.Get(parseKey)
}

// Has reports whether a query key is present.
func (q Query) Has(parseKey string) bool {
	if q.values == nil {
		return false
	}
	_, ok := q.values[parseKey]
	return ok
}

// Values returns a copy of the parsed query values.
func (q Query) Values() url.Values {
	return copyQueryValues(q.values)
}

// Encode serializes the current query values using net/url encoding.
func (q Query) Encode() string {
	if q.values == nil {
		return ""
	}
	return q.values.Encode()
}

// Int parses the query value for key as an int; ok is false when the key is absent or unparseable.
// Mirrors Params.Int so route params and query params read the same way.
func (q Query) Int(parseKey string) (int, bool) {
	raw := strings.TrimSpace(q.Get(parseKey))
	if raw == "" {
		return 0, false
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return value, true
}

// Bool parses the query value for key as a bool; ok is false when the key is absent or unparseable.
func (q Query) Bool(parseKey string) (bool, bool) {
	raw := strings.TrimSpace(q.Get(parseKey))
	if raw == "" {
		return false, false
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return value, true
}

// Decode decodes the query into the struct T using `query:"name"` tags and
// `validate:"..."` rules; it is DecodeQuery applied to this Query.
//
//	list, err := router.UseQuery().Decode[ListQuery]()
func (q Query) Decode[T any]() (T, error) {
	return DecodeQuery[T](q.values)
}

// As decodes the query param for name into V, returning an error when absent or invalid.
func (q Query) As[V ParamValue](name string) (V, error) {
	var result V
	err := decodeQueryValueInto(q, name, reflect.ValueOf(&result).Elem())
	return result, err
}

// All returns an iterator over query key-value pairs in sorted key order.
func (q Query) All() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, key := range slices.Sorted(maps.Keys(q.values)) {
			vals := q.values[key]
			if len(vals) == 0 {
				if !yield(key, "") {
					return
				}
				continue
			}
			for _, val := range vals {
				if !yield(key, val) {
					return
				}
			}
		}
	}
}

// Get returns the first value for a query key or an empty string.
func (s SearchParams) Get(parseKey string) string {
	return Query{values: s.values}.Get(parseKey)
}

// Has reports whether a query key is present.
func (s SearchParams) Has(parseKey string) bool {
	return Query{values: s.values}.Has(parseKey)
}

// Values returns a copy of the current search params.
func (s SearchParams) Values() url.Values {
	return Query{values: s.values}.Values()
}

// Encode serializes the current search params using net/url encoding.
func (s SearchParams) Encode() string {
	return Query{values: s.values}.Encode()
}

// Int parses the search-param value for key as an int; ok is false when absent or unparseable.
func (s SearchParams) Int(parseKey string) (int, bool) {
	return Query{values: s.values}.Int(parseKey)
}

// Bool parses the search-param value for key as a bool; ok is false when absent or unparseable.
func (s SearchParams) Bool(parseKey string) (bool, bool) {
	return Query{values: s.values}.Bool(parseKey)
}

// As decodes the search param for name into V, returning an error when absent or invalid.
func (s SearchParams) As[V ParamValue](name string) (V, error) {
	return Query{values: s.values}.As[V](name)
}

// Decode decodes the search params into the struct T using `query:"name"` tags and
// `validate:"..."` rules.
func (s SearchParams) Decode[T any]() (T, error) {
	return DecodeQuery[T](s.values)
}

// All returns an iterator over search-param key-value pairs in sorted key order.
func (s SearchParams) All() iter.Seq2[string, string] {
	return Query{values: s.values}.All()
}

// Set pushes a navigation update with key assigned to value.
func (s SearchParams) Set(parseKey, parseValue string) {
	if s.navigate == nil {
		return
	}
	next := s.Values()
	next.Set(parseKey, parseValue)
	s.navigate(next)
}

// Delete pushes a navigation update with key removed.
func (s SearchParams) Delete(parseKey string) {
	if s.navigate == nil {
		return
	}
	next := s.Values()
	next.Del(parseKey)
	s.navigate(next)
}

// Replace updates the current history entry with key assigned to value.
func (s SearchParams) Replace(parseKey, parseValue string) {
	if s.replace == nil {
		return
	}
	next := s.Values()
	next.Set(parseKey, parseValue)
	s.replace(next)
}

// Navigate applies the provided query values as a pushed navigation update.
func (s SearchParams) Navigate(parseValues url.Values) {
	if s.navigate != nil {
		s.navigate(copyQueryValues(parseValues))
	}
}

// ReplaceAll replaces the current history entry with the provided query values.
func (s SearchParams) ReplaceAll(parseValues url.Values) {
	if s.replace != nil {
		s.replace(copyQueryValues(parseValues))
	}
}

// NavigateMap applies the provided single-value query map as a pushed navigation update.
func (s SearchParams) NavigateMap(values map[string]string) {
	if s.navigate != nil {
		s.navigate(mapToQueryValues(values))
	}
}

// ReplaceMap replaces the current history entry with the provided single-value query map.
func (s SearchParams) ReplaceMap(values map[string]string) {
	if s.replace != nil {
		s.replace(mapToQueryValues(values))
	}
}

// Get returns the captured route param for key or an empty string.
func (p Params) Get(parseKey string) string {
	if p.values == nil {
		return ""
	}
	return p.values[parseKey]
}

// Has reports whether the route param key exists.
func (p Params) Has(parseKey string) bool {
	if p.values == nil {
		return false
	}
	_, ok := p.values[parseKey]
	return ok
}

// Values returns a copy of the current route params.
func (p Params) Values() map[string]string {
	return copyParams(p.values)
}

// Int parses the route param for key as an int.
func (p Params) Int(parseKey string) (int, bool) {
	raw := p.Get(parseKey)
	if raw == "" {
		return 0, false
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	return value, true
}

// Bool parses the route param for key as a bool.
func (p Params) Bool(parseKey string) (bool, bool) {
	raw := p.Get(parseKey)
	if raw == "" {
		return false, false
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, false
	}
	return value, true
}

// As decodes the route param for name into V. It returns an error when the param
// is absent or cannot be parsed as V, instead of the silent false of Int and Bool.
//
//	id, err := router.UseParams().As[int]("id")
func (p Params) As[V ParamValue](parseName string) (V, error) {
	var result V
	err := decodeParamInto(p, parseName, reflect.ValueOf(&result).Elem())
	return result, err
}

// All returns an iterator over route param key-value pairs in sorted key order.
func (p Params) All() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, key := range slices.Sorted(maps.Keys(p.values)) {
			if !yield(key, p.values[key]) {
				return
			}
		}
	}
}

// decodeParamInto is the non-generic body of Params.As, kept out of the generic
// method so only one copy lands in the wasm binary.
func decodeParamInto(p Params, name string, target reflect.Value) error {
	if !p.Has(name) {
		return errcode.New(errcode.RouterRouteParamsInvalid, fmt.Sprintf("router: route param %q is not captured by the matched route", name))
	}
	if err := setQueryField(target, []string{strings.TrimSpace(p.Get(name))}); err != nil {
		return errcode.New(errcode.RouterRouteParamsInvalid, fmt.Sprintf("router: route param %q: %v", name, err))
	}
	return nil
}

// decodeQueryValueInto is the non-generic body of Query.As, kept out of the generic
// method so only one copy lands in the wasm binary.
func decodeQueryValueInto(q Query, name string, target reflect.Value) error {
	if !q.Has(name) {
		return errcode.New(errcode.RouterQueryParamInvalid, fmt.Sprintf("router: query param %q is not present", name))
	}
	if err := setQueryField(target, []string{strings.TrimSpace(q.Get(name))}); err != nil {
		return errcode.New(errcode.RouterQueryParamInvalid, fmt.Sprintf("router: query param %q: %v", name, err))
	}
	return nil
}

// parseLocationQuery parses an encoded Location.Query string into url.Values.
func parseLocationQuery(raw string) (url.Values, error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "?")
	if trimmed == "" {
		return url.Values{}, nil
	}
	values, err := url.ParseQuery(trimmed)
	if err != nil {
		return nil, errcode.New(errcode.RouterQueryParamInvalid, fmt.Sprintf("router: invalid location query %q: %v", raw, err))
	}
	return values, nil
}

// copyParams clones a route params map.
func copyParams(params map[string]string) map[string]string {
	if len(params) == 0 {
		return map[string]string{}
	}
	clone := make(map[string]string, len(params))
	maps.Copy(clone, params)
	return clone
}

// copyQueryValues clones url.Values.
func copyQueryValues(values url.Values) url.Values {
	clone := make(url.Values, len(values))
	for key, vals := range values {
		clone[key] = append([]string(nil), vals...)
	}
	return clone
}

// mapToQueryValues converts a flat string map to url.Values.
func mapToQueryValues(values map[string]string) url.Values {
	out := make(url.Values, len(values))
	for key, val := range values {
		out.Set(key, val)
	}
	return out
}
