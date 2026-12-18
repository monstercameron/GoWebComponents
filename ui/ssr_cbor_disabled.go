//go:build gwc_nocbor

package ui

import "github.com/monstercameron/GoWebComponents/v8/internal/errcode"

func marshalSSRCBOR(_ any) ([]byte, error) {
	return nil, errcode.New(errcode.UISSRPayloadInvalid, "ui: CBOR bootstrap codec disabled by -tags gwc_nocbor; rebuild without gwc_nocbor to enable CBOR payloads")
}

func unmarshalSSRCBOR(_ []byte, _ any) error {
	return errcode.New(errcode.UISSRPayloadInvalid, "ui: CBOR bootstrap codec disabled by -tags gwc_nocbor; rebuild without gwc_nocbor to enable CBOR payloads")
}
