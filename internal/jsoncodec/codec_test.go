package jsoncodec

import (
	"strings"
	"testing"
)

func TestMarshalInlineScriptEscapesDangerousSequences(t *testing.T) {
	out, err := MarshalInlineScript(map[string]string{
		"html": "</script><tag>&\u2028\u2029",
		"a":    "1",
	}, true)
	if err != nil {
		t.Fatalf("MarshalInlineScript() error = %v", err)
	}
	got := string(out)
	if strings.Contains(got, "</script>") || strings.Contains(got, "\u2028") || strings.Contains(got, "\u2029") {
		t.Fatalf("unsafe inline script output: %q", got)
	}
}

func TestUnmarshalSingleStreamModes(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	var p payload
	empty, err := UnmarshalSingleStream(strings.NewReader("   \n\t "), &p, true)
	if err != nil || !empty {
		t.Fatalf("empty input: empty=%v err=%v", empty, err)
	}
	empty, err = UnmarshalSingleStream(strings.NewReader(`{"name":"ada"}`), &p, true)
	if err != nil || empty || p.Name != "ada" {
		t.Fatalf("valid input: empty=%v err=%v p=%+v", empty, err, p)
	}
	if _, err := UnmarshalSingleStream(strings.NewReader(`{"name":"ada","extra":1}`), &p, true); err == nil {
		t.Fatal("expected unknown member rejection")
	}
	if _, err := UnmarshalSingleStream(strings.NewReader(`{"name":"ada"}{"name":"grace"}`), &p, true); err == nil {
		t.Fatal("expected trailing JSON rejection")
	}
}
