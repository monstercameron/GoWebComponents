//go:build !gwc_nocbor

package ui

import "github.com/fxamacker/cbor/v2"

func marshalSSRCBOR(v any) ([]byte, error) {
	return cbor.Marshal(v)
}

func unmarshalSSRCBOR(data []byte, out any) error {
	return cbor.Unmarshal(data, out)
}
