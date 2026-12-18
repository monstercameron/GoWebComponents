//go:build !goexperiment.jsonv2

package jsoncodec

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

var inlineScriptReplacer = strings.NewReplacer(
	"<", `\u003c`,
	">", `\u003e`,
	"&", `\u0026`,
	"\u2028", `\u2028`,
	"\u2029", `\u2029`,
)

// Marshal encodes v using encoding/json when GOEXPERIMENT=nojsonv2 is active.
func Marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

// MarshalDeterministic encodes v with deterministic map key ordering.
func MarshalDeterministic(v any) ([]byte, error) {
	return json.Marshal(v)
}

// MarshalInlineScript encodes v as compact JSON safe for direct embedding inside
// an HTML <script> element.
func MarshalInlineScript(v any, _ bool) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if !bytes.ContainsAny(raw, "<>&") && !bytes.Contains(raw, []byte("\u2028")) && !bytes.Contains(raw, []byte("\u2029")) {
		return raw, nil
	}
	return []byte(inlineScriptReplacer.Replace(string(raw))), nil
}

// MarshalInlineScriptV1Compat encodes v as inline-<script>-safe JSON bytes.
func MarshalInlineScriptV1Compat(v any) ([]byte, error) {
	return MarshalInlineScript(v, false)
}

// MarshalWrite streams v as JSON directly into w.
func MarshalWrite(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// Unmarshal decodes JSON bytes into out.
func Unmarshal(data []byte, out any) error {
	return json.Unmarshal(data, out)
}

// UnmarshalCompat decodes JSON bytes into out using v1 case-insensitive matching.
func UnmarshalCompat(data []byte, out any) error {
	return json.Unmarshal(data, out)
}

// UnmarshalStrict decodes JSON bytes into out, rejecting unknown object members.
func UnmarshalStrict(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return err
	}
	return nil
}

// UnmarshalRead streams a single JSON value from r into out.
func UnmarshalRead(r io.Reader, out any, rejectUnknown bool) error {
	dec := json.NewDecoder(r)
	if rejectUnknown {
		dec.DisallowUnknownFields()
	}
	return dec.Decode(out)
}

// UnmarshalSingleStream decodes at most one JSON value from r into out.
func UnmarshalSingleStream(r io.Reader, out any, rejectUnknown bool) (bool, error) {
	dec := json.NewDecoder(r)
	if rejectUnknown {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		return false, err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return false, errors.New("unexpected trailing JSON data")
		}
		return false, err
	}
	return false, nil
}
