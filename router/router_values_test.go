package router

import (
	"maps"
	"net/url"
	"reflect"
	"testing"
)

type routerValuesQuery struct {
	Page int      `query:"page" validate:"gte=1"`
	Sort string   `query:"sort" validate:"omitempty,oneof=asc desc"`
	Tags []string `query:"tag"`
}

func TestQueryAndSearchParamsAsAndDecode(t *testing.T) {
	q := Query{values: url.Values{
		"page":  {"3"},
		"live":  {"true"},
		"ratio": {"2.5"},
		"name":  {"ada"},
		"bad":   {"notanint"},
		"empty": {},
	}}

	if got, err := q.As[int]("page"); err != nil || got != 3 {
		t.Fatalf("Query.As[int](page) = (%d, %v), want (3, nil)", got, err)
	}
	if got, err := q.As[bool]("live"); err != nil || !got {
		t.Fatalf("Query.As[bool](live) = (%v, %v), want (true, nil)", got, err)
	}
	if got, err := q.As[float64]("ratio"); err != nil || got != 2.5 {
		t.Fatalf("Query.As[float64](ratio) = (%v, %v), want (2.5, nil)", got, err)
	}
	if got, err := q.As[string]("name"); err != nil || got != "ada" {
		t.Fatalf("Query.As[string](name) = (%q, %v), want (ada, nil)", got, err)
	}
	if _, err := q.As[int]("missing"); err == nil {
		t.Fatal("Query.As on missing key should error")
	}
	if _, err := q.As[int]("bad"); err == nil {
		t.Fatal("Query.As on invalid int should error")
	}
	if _, err := (Query{}).As[int]("page"); err == nil {
		t.Fatal("zero Query.As should error")
	}

	sp := SearchParams{values: url.Values{
		"page": {"2"},
		"sort": {"desc"},
		"tag":  {"go", "wasm"},
	}}
	if got, err := sp.As[int]("page"); err != nil || got != 2 {
		t.Fatalf("SearchParams.As[int](page) = (%d, %v), want (2, nil)", got, err)
	}
	if _, err := sp.As[int]("missing"); err == nil {
		t.Fatal("SearchParams.As on missing key should error")
	}
	decoded, err := sp.Decode[routerValuesQuery]()
	if err != nil {
		t.Fatalf("SearchParams.Decode error: %v", err)
	}
	if decoded.Page != 2 || decoded.Sort != "desc" || !reflect.DeepEqual(decoded.Tags, []string{"go", "wasm"}) {
		t.Fatalf("SearchParams.Decode = %+v", decoded)
	}

	badSP := SearchParams{values: url.Values{"page": {"0"}}}
	if _, err := badSP.Decode[routerValuesQuery](); err == nil {
		t.Fatal("SearchParams.Decode should fail validation when page=0")
	}
}

func TestLocationParamAsAndDecodeQuery(t *testing.T) {
	loc := Location{
		Path:   "/items/42",
		Query:  "page=4&sort=asc&tag=ui&tag=state",
		Params: map[string]string{"id": "42", "slug": "widgets", "bad": "xyz"},
	}

	if id, err := loc.ParamAs[int]("id"); err != nil || id != 42 {
		t.Fatalf("Location.ParamAs[int](id) = (%d, %v), want (42, nil)", id, err)
	}
	if slug, err := loc.ParamAs[string]("slug"); err != nil || slug != "widgets" {
		t.Fatalf("Location.ParamAs[string](slug) = (%q, %v), want (widgets, nil)", slug, err)
	}
	if _, err := loc.ParamAs[int]("missing"); err == nil {
		t.Fatal("Location.ParamAs on missing key should error")
	}
	if _, err := loc.ParamAs[int]("bad"); err == nil {
		t.Fatal("Location.ParamAs on invalid int should error")
	}
	if _, err := (Location{}).ParamAs[string]("id"); err == nil {
		t.Fatal("Location{}.ParamAs should error")
	}

	decoded, err := loc.DecodeQuery[routerValuesQuery]()
	if err != nil {
		t.Fatalf("Location.DecodeQuery error: %v", err)
	}
	if decoded.Page != 4 || decoded.Sort != "asc" || !reflect.DeepEqual(decoded.Tags, []string{"ui", "state"}) {
		t.Fatalf("Location.DecodeQuery = %+v", decoded)
	}

	withQuestion := Location{Query: "?page=5"}
	if got, err := withQuestion.DecodeQuery[routerValuesQuery](); err != nil || got.Page != 5 {
		t.Fatalf("Location.DecodeQuery with leading ? = (%+v, %v)", got, err)
	}

	invalidEscape := Location{Query: "page=%ZZ"}
	if _, err := invalidEscape.DecodeQuery[routerValuesQuery](); err == nil {
		t.Fatal("Location.DecodeQuery should reject invalid percent encoding")
	}
}

func TestAttrsAs(t *testing.T) {
	var nilAttrs Attrs
	if _, ok := nilAttrs.As[string]("key"); ok {
		t.Fatal("nil Attrs.As should return false")
	}

	attrs := Attrs{
		"count": 7,
		"title": "Dashboard",
	}
	if got, ok := attrs.As[int]("count"); !ok || got != 7 {
		t.Fatalf("Attrs.As[int] = (%d, %v), want (7, true)", got, ok)
	}
	if got, ok := attrs.As[string]("title"); !ok || got != "Dashboard" {
		t.Fatalf("Attrs.As[string] = (%q, %v), want (Dashboard, true)", got, ok)
	}
	if _, ok := attrs.As[string]("count"); ok {
		t.Fatal("Attrs.As with mismatched type should return false")
	}
	if _, ok := attrs.As[string]("missing"); ok {
		t.Fatal("Attrs.As on missing key should return false")
	}
}

func TestAllIteratorsAndMapNavigation(t *testing.T) {
	params := Params{values: map[string]string{"z": "last", "a": "first"}}
	collected := maps.Collect(params.All())
	if !reflect.DeepEqual(collected, map[string]string{"a": "first", "z": "last"}) {
		t.Fatalf("Params.All = %v", collected)
	}
	var order []string
	for k := range params.All() {
		order = append(order, k)
		break
	}
	if !reflect.DeepEqual(order, []string{"a"}) {
		t.Fatalf("Params.All early break order = %v, want [a]", order)
	}
	if len(maps.Collect((Params{}).All())) != 0 {
		t.Fatal("empty Params.All should yield nothing")
	}

	q := Query{values: url.Values{
		"b":     {"1", "2"},
		"a":     {"zero"},
		"empty": {},
	}}
	type pair struct{ k, v string }
	var pairs []pair
	for k, v := range q.All() {
		pairs = append(pairs, pair{k, v})
	}
	wantPairs := []pair{{"a", "zero"}, {"b", "1"}, {"b", "2"}, {"empty", ""}}
	if !reflect.DeepEqual(pairs, wantPairs) {
		t.Fatalf("Query.All = %+v, want %+v", pairs, wantPairs)
	}

	var spPairs []pair
	sp := SearchParams{values: q.values}
	for k, v := range sp.All() {
		spPairs = append(spPairs, pair{k, v})
	}
	if !reflect.DeepEqual(spPairs, wantPairs) {
		t.Fatalf("SearchParams.All = %+v, want %+v", spPairs, wantPairs)
	}

	var navValues, repValues url.Values
	navSP := SearchParams{
		navigate: func(v url.Values) { navValues = v },
		replace:  func(v url.Values) { repValues = v },
	}
	navSP.NavigateMap(map[string]string{"q": "go", "page": "2"})
	if navValues.Get("q") != "go" || navValues.Get("page") != "2" {
		t.Fatalf("NavigateMap passed %v", navValues)
	}
	navSP.ReplaceMap(map[string]string{"tab": "overview"})
	if repValues.Get("tab") != "overview" || len(repValues) != 1 {
		t.Fatalf("ReplaceMap passed %v", repValues)
	}
	navSP.NavigateMap(nil)
	if len(navValues) != 0 {
		t.Fatalf("NavigateMap(nil) passed %v, want empty", navValues)
	}
	(SearchParams{}).NavigateMap(map[string]string{"a": "1"})
	(SearchParams{}).ReplaceMap(map[string]string{"a": "1"})
}
