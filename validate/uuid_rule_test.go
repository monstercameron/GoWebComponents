package validate

import (
	"testing"
	"uuid"
)

func TestUUIDRuleUsesStdlibUUID(t *testing.T) {
	type payload struct {
		ID string `json:"id" validate:"required,uuid"`
	}

	valid := payload{ID: uuid.NewV7().String()}
	if res := Struct(valid); !res.Valid() {
		t.Fatalf("expected valid UUIDv7 to pass, got %v", res.Errors)
	}

	invalid := payload{ID: "not-a-uuid"}
	res := Struct(invalid)
	if res.Valid() {
		t.Fatal("expected invalid UUID to fail")
	}
	if res.Fields()["id"] != "must be a valid UUID" {
		t.Fatalf("unexpected field error: %+v", res.Fields())
	}
}
