package router

// Location is a snapshot of the active route used by the reactive UseRoute /
// UseLocation hooks (G6). Unlike InspectCurrentRoute (a non-reactive read), a
// component that calls UseRoute subscribes to navigation and re-renders when the
// location changes — so memoized chrome (active-nav highlight, breadcrumb) stays
// in sync without threading the path down as a prop.
type Location struct {
	// Path is the current logical route path (no query string).
	Path string
	// Query is the encoded query string (without the leading '?').
	Query string
	// Params are the params captured by the matched route pattern.
	Params map[string]string

	// revision bumps when loader data changes without a path change, so
	// subscribers of UseRouteData re-render on revalidation.
	revision int //nolint:unused // read by use_route_wasm.go.
}

// Param returns the captured route param for key, or "" if absent.
func (parseLoc Location) Param(parseKey string) string {
	if parseLoc.Params == nil {
		return ""
	}
	return parseLoc.Params[parseKey]
}

// ParamAs decodes the captured route param for name into V, returning an error
// when the param is absent or cannot be parsed as V.
func (loc Location) ParamAs[V ParamValue](name string) (V, error) {
	return Params{values: loc.Params}.As[V](name)
}

// DecodeQuery decodes Location.Query into the struct T using `query:"name"` tags
// and `validate:"..."` rules.
func (loc Location) DecodeQuery[T any]() (T, error) {
	values, err := parseLocationQuery(loc.Query)
	if err != nil {
		var zero T
		return zero, err
	}
	return DecodeQuery[T](values)
}
