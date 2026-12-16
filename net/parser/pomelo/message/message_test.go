package pomeloMessage

import (
	"testing"
)

func TestResponseMessageEncode1(t *testing.T) {
	m := &Message{
		Type:            Response,
		ID:              0,
		Route:           "",
		Data:            []byte(`hello world`),
		routeCompressed: false,
		Error:           true,
	}
	encode, err := Encode(m, nil)
	t.Log(encode, err)

	decode, err := Decode(encode, nil)
	t.Log(decode, err)
}
