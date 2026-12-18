package fetch

import (
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestResultJSONAndQuerySelect(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
		Age  int    `json:"age"`
	}

	res := Result{Data: `  {"name":"Ada","age":36}  `}
	got, err := res.JSON[payload]()
	if err != nil {
		t.Fatalf("Result.JSON error: %v", err)
	}
	if got.Name != "Ada" || got.Age != 36 {
		t.Fatalf("Result.JSON = %+v, want Ada/36", got)
	}

	if _, err := (Result{}).JSON[payload](); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("Result{}.JSON expected empty-body error, got %v", err)
	}
	if _, err := (Result{Data: "{"}).JSON[payload](); err == nil || !strings.Contains(err.Error(), "decode response json") {
		t.Fatalf("Result.JSON invalid JSON error = %v", err)
	}

	// Query.Select when not ready or nil fn
	var zeroQuery Query[payload]
	if _, ok := zeroQuery.Select(func(p payload) string { return p.Name }); ok {
		t.Fatal("zero Query.Select should return false")
	}

	readyQuery := Query[payload]{
		resource: CachedResource[payload]{
			get: func() CachedResourceState[payload] {
				return CachedResourceState[payload]{
					Value: payload{Name: "Grace", Age: 40},
					Ready: true,
				}
			},
		},
	}
	if name, ok := readyQuery.Select(func(p payload) string { return p.Name }); !ok || name != "Grace" {
		t.Fatalf("ready Query.Select = (%q, %v), want (Grace, true)", name, ok)
	}
	if _, ok := readyQuery.Select[string](nil); ok {
		t.Fatal("Query.Select(nil) should return false")
	}
}

func TestNormalizeMutationIDUsesUUIDv7(t *testing.T) {
	now := time.Now()
	if got := normalizeMutationID(" custom-id ", now, 1); got != "custom-id" {
		t.Fatalf("explicit id = %q, want custom-id", got)
	}

	seen := make(map[string]struct{}, 32)
	for i := range 32 {
		id := normalizeMutationID("", now, i)
		if !strings.HasPrefix(id, "mutation-") {
			t.Fatalf("generated id %q missing mutation- prefix", id)
		}
		raw := strings.TrimPrefix(id, "mutation-")
		parsed, err := uuid.Parse(raw)
		if err != nil {
			t.Fatalf("uuid.Parse(%q) failed: %v", raw, err)
		}
		// UUIDv7 version nibble is 7 (high nibble of byte 6).
		if parsed[6]>>4 != 7 {
			t.Fatalf("expected UUIDv7 (version 7), got version %d for %q", parsed[6]>>4, raw)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate generated mutation id %q", id)
		}
		seen[id] = struct{}{}
	}
}
