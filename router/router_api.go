//go:build js && wasm

package router

import (
	"net/url"
	"reflect"
	"strings"
	"syscall/js"

	"github.com/monstercameron/GoWebComponents/v8/exp/deprecation"
	"github.com/monstercameron/GoWebComponents/v8/internal/platform/jsdom"
	"github.com/monstercameron/GoWebComponents/v8/internal/runtime"
)

// InspectCurrentRoute returns the current path, query, params, and loading state.
func InspectCurrentRoute() RouteInspection {
	return GetRouter().inspectCurrentRoute()
}

// UseNavigate returns a typed navigation handle for the global router.
func UseNavigate() Navigator {
	return Navigator{
		navigate: Navigate,
		replace:  NavigateReplace,
	}
}

// UseRevalidator returns a handle for manually revalidating the current route loader.
func UseRevalidator() Revalidator {
	return Revalidator{
		revalidate: Revalidate,
		loading: func() bool {
			return GetRouter().IsLoading()
		},
	}
}

// Navigate pushes a new route onto the history stack.
func (parseN Navigator) Navigate(parsePath string) {
	if parseN.navigate != nil {
		parseN.navigate(parsePath)
	}
}

// Replace replaces the current route entry.
func (parseN Navigator) Replace(parsePath string) {
	if parseN.replace != nil {
		parseN.replace(parsePath)
	}
}

// Revalidate forces the current route loader to run again.
func (parseR Revalidator) Revalidate() {
	if parseR.revalidate != nil {
		parseR.revalidate()
	}
}

// Loading reports whether the current route loader is still pending.
func (parseR Revalidator) Loading() bool {
	if parseR.loading == nil {
		return false
	}
	return parseR.loading()
}

// UseQuery returns the current URL query values.
//
// For hash routers it reads the `?` portion after the hash path, for example
// `#/search?q=golang`. For history routers it also supports `window.location.search`.
func UseQuery() Query {
	subscribeRouteLocation()
	return Query{values: getCurrentQueryValues()}
}

// UseSearchParams returns the current query values together with update helpers
// that preserve the active route path while changing the query string.
func UseSearchParams() SearchParams {
	subscribeRouteLocation()
	parseValues := copyQueryValues(getCurrentQueryValues())
	return SearchParams{
		values: parseValues,
		navigate: func(parseNext url.Values) {
			Navigate(buildPathWithQuery(GetCurrentPath(), parseNext))
		},
		replace: func(parseNext2 url.Values) {
			NavigateReplace(buildPathWithQuery(GetCurrentPath(), parseNext2))
		},
	}
}

// UseParams returns the params captured by the current matched route pattern.
func UseParams() Params {
	subscribeRouteLocation()
	return Params{values: copyParams(currentParams)}
}

// UseRouteData returns loader-provided route data for the current matched route.
func UseRouteData() Attrs {
	subscribeRouteLocation()
	return copyAttrs(currentRouteData)
}

// UseOutlet returns the child route element for the current layout route, if one exists.
// It follows the Use* hook-accessor naming used by the rest of this package.
func UseOutlet() *Element {
	return currentRouteOutlet
}

// GetOutlet returns the child route element for the current layout route, if one exists.
//
// Deprecated: use UseOutlet, which follows the package's Use* accessor convention.
func GetOutlet() *Element {
	deprecation.Warn("router.GetOutlet", "router.UseOutlet")
	return UseOutlet()
}

// GetRoute returns the component for the current route as an Element.
func GetRoute() *Element {
	return GetRouter().Current()
}

// GetRouter returns the global router instance.
func GetRouter() *Router {
	return globalRouter
}

// RegisterElementRoute renders a route directly to a DOM element and sets up hash listening.
func RegisterElementRoute(parsePath string, parseElemRef js.Value) {
	Navigate(parsePath)
	globalRouter.MountElement(parseElemRef)
}

var globalRouter = NewHashRouter()

// ensureInitialized is an internal router helper.
func ensureInitialized() {
	if routerRuntimeInitialized {
		return
	}

	runtime.InitGlobalRuntime(runtime.Config{
		DOMAdapter:   jsdom.NewWASMDOMAdapter(),
		EventAdapter: jsdom.NewWASMEventAdapter(),
		Scheduler:    jsdom.NewWASMScheduler(),
		BrowserState: jsdom.NewWASMBrowserState(),
	})
	routerRuntimeInitialized = true
}

// Handler lifetimes are owned by the router that attached them
// (teardownHistoryListener / teardownHashListener), not by a package-wide
// beforeunload batch. The batch that used to live here only released at page
// teardown, which is not a lifetime at all for a router replaced mid-session:
// every superseded hash router leaked its listener, and the listener kept the
// dead router and its route table reachable.

// makeRouteFactory is an internal router helper.
func makeRouteFactory(parseComponent interface{}) routeFactory {
	if parseComponent == nil {
		panic(runtime.ActionableFrameworkPanic(runtime.ActionablePanicOptions{
			Source:  "router",
			Subject: "router.Register",
			Message: "route component cannot be nil",
			Path:    "router.Register",
		}))
	}

	if parseElement, parseOk := parseComponent.(*Element); parseOk {
		return func(_ Attrs) *Element {
			return parseElement
		}
	}

	parseValue := reflect.ValueOf(parseComponent)
	if !parseValue.IsValid() || parseValue.Kind() != reflect.Func {
		panic(runtime.ActionableFrameworkPanic(runtime.ActionablePanicOptions{
			Source:  "router",
			Subject: "router.Register",
			Message: "unsupported route component type",
			Path:    "router.Register",
		}))
	}

	parseTyp := parseValue.Type()
	if parseTyp.NumOut() != 1 {
		panic(runtime.ActionableFrameworkPanic(runtime.ActionablePanicOptions{
			Source:  "router",
			Subject: "router.Register",
			Message: "route component must return exactly one element",
			Path:    "router.Register",
		}))
	}

	return func(parseAttrs Attrs) *Element {
		parseArgs := []reflect.Value{}
		if parseTyp.NumIn() == 1 {
			parseArg := reflect.Zero(parseTyp.In(0))
			if parseAttrs != nil {
				parseProvided := reflect.ValueOf(parseAttrs)
				switch {
				case parseProvided.IsValid() && parseProvided.Type() == parseTyp.In(0):
					parseArg = parseProvided
				case parseProvided.IsValid() && parseProvided.Type().AssignableTo(parseTyp.In(0)):
					parseArg = parseProvided
				case parseProvided.IsValid() && parseProvided.Type().ConvertibleTo(parseTyp.In(0)):
					parseArg = parseProvided.Convert(parseTyp.In(0))
				}
			}
			parseArgs = append(parseArgs, parseArg)
		}

		parseResults := parseValue.Call(parseArgs)
		if len(parseResults) == 0 || !parseResults[0].IsValid() || parseResults[0].IsNil() {
			return nil
		}

		parseElement2, _ := parseResults[0].Interface().(*Element)
		return parseElement2
	}
}

// getCurrentQueryValues is an internal router helper.
func getCurrentQueryValues() url.Values {
	parseLoc := getLocationValue()
	if !parseLoc.Truthy() {
		return url.Values{}
	}

	parseRaw := strings.TrimPrefix(parseLoc.Get("search").String(), "?")
	if parseRaw == "" {
		parseHash := strings.TrimPrefix(parseLoc.Get("hash").String(), "#")
		if parseIdx := strings.Index(parseHash, "?"); parseIdx >= 0 && parseIdx+1 < len(parseHash) {
			parseRaw = parseHash[parseIdx+1:]
		}
	}

	if parseRaw == "" {
		return url.Values{}
	}

	// url.ParseQuery returns partial results plus an error — keep the valid params
	// instead of discarding them all when one param is malformed.
	parseValues, _ := url.ParseQuery(parseRaw)
	return parseValues
}

// buildPathWithQuery is an internal router helper.
func buildPathWithQuery(parsePath string, parseValues url.Values) string {
	parseNormalized := normalizePath(parsePath)
	parseEncoded := copyQueryValues(parseValues).Encode()
	if parseEncoded == "" {
		return parseNormalized
	}
	return parseNormalized + "?" + parseEncoded
}

// getLocationValue is an internal router helper.
func getLocationValue() js.Value {
	parseWindow := js.Global().Get("window")
	if parseWindow.Truthy() {
		parseLoc := parseWindow.Get("location")
		if parseLoc.Truthy() {
			return parseLoc
		}
	}
	return js.Global().Get("location")
}

// getHistoryValue is an internal router helper.
func getHistoryValue() js.Value {
	parseWindow := js.Global().Get("window")
	if parseWindow.Truthy() {
		parseHistory := parseWindow.Get("history")
		if parseHistory.Truthy() {
			return parseHistory
		}
	}
	return js.Global().Get("history")
}

// renderResolvedRouteStack is an internal router helper.
