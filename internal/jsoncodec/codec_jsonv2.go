//go:build goexperiment.jsonv2

package jsoncodec

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"sync"
)

var (
	inlineV1CompatOptions = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv2.Deterministic(false),
		jsontext.EscapeForHTML(true),
		jsontext.EscapeForJS(true),
	)
	inlineV1CompatEncoderPool = sync.Pool{
		New: func() any {
			return jsontext.NewEncoder(io.Discard, inlineV1CompatOptions)
		},
	}
)

// MarshalInlineScriptV1Compat encodes v as inline-<script>-safe JSON bytes with
// Go encoding/json v1 formatting semantics using a pooled jsontext.Encoder.
func MarshalInlineScriptV1Compat(v any) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(256)
	enc := inlineV1CompatEncoderPool.Get().(*jsontext.Encoder)
	enc.Reset(&buf, inlineV1CompatOptions)
	err := jsonv2.MarshalEncode(enc, v)
	enc.Reset(io.Discard)
	inlineV1CompatEncoderPool.Put(enc)
	if err != nil {
		return nil, err
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

// Marshal encodes v using Go 1.27 encoding/json/v2.
func Marshal(v any) ([]byte, error) {
	return jsonv2.Marshal(v)
}

// MarshalDeterministic encodes v with deterministic map key ordering.
func MarshalDeterministic(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonv2.Deterministic(true))
}

// MarshalInlineScript encodes v as compact JSON safe for direct embedding inside
// an HTML <script> element using jsontext's single-pass HTML and JS escaping.
func MarshalInlineScript(v any, deterministic bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := jsontext.NewEncoder(&buf, jsontext.EscapeForHTML(true), jsontext.EscapeForJS(true))
	var err error
	if deterministic {
		err = jsonv2.MarshalEncode(enc, v, jsonv2.Deterministic(true))
	} else {
		err = jsonv2.MarshalEncode(enc, v)
	}
	if err != nil {
		return nil, err
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

// MarshalWrite streams v as JSON directly into w.
func MarshalWrite(w io.Writer, v any) error {
	return jsonv2.MarshalWrite(w, v)
}

// Unmarshal decodes JSON bytes into out.
func Unmarshal(data []byte, out any) error {
	return jsonv2.Unmarshal(data, out)
}

// UnmarshalCompat decodes JSON bytes into out using case-insensitive field name
// matching for backwards compatibility with v1 payloads.
func UnmarshalCompat(data []byte, out any) error {
	return jsonv2.Unmarshal(data, out, jsonv2.MatchCaseInsensitiveNames(true))
}

// UnmarshalStrict decodes JSON bytes into out, rejecting unknown object members.
func UnmarshalStrict(data []byte, out any) error {
	return jsonv2.Unmarshal(data, out, jsonv2.RejectUnknownMembers(true))
}

// UnmarshalRead streams a single JSON value from r into out.
func UnmarshalRead(r io.Reader, out any, rejectUnknown bool) error {
	return jsonv2.UnmarshalRead(r, out, jsonv2.RejectUnknownMembers(rejectUnknown))
}

// UnmarshalSingleStream decodes at most one JSON value from r into out. It
// returns (true, nil) when r contains only whitespace/EOF, rejects trailing
// JSON tokens after the first value, and optionally rejects unknown members.
func UnmarshalSingleStream(r io.Reader, out any, rejectUnknown bool) (bool, error) {
	dec := jsontext.NewDecoder(r)
	if dec.PeekKind() == 0 {
		if _, err := dec.ReadToken(); errors.Is(err, io.EOF) {
			return true, nil
		} else if err != nil {
			return false, err
		}
	}
	if err := jsonv2.UnmarshalDecode(dec, out, jsonv2.RejectUnknownMembers(rejectUnknown)); err != nil {
		return false, err
	}
	if _, err := dec.ReadToken(); err == nil {
		return false, errors.New("unexpected trailing JSON data")
	} else if !errors.Is(err, io.EOF) {
		return false, err
	}
	return false, nil
}
