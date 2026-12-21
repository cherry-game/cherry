package pomeloMessage

import (
	"bytes"
	"errors"
	"testing"

	cerr "github.com/cherry-game/cherry/error"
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

func TestDecodeInvalidInputsReturnError(t *testing.T) {
	codec := &Codec{}

	tests := []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{
			name:    "short header",
			data:    []byte{byte(Request) << 1},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "invalid message type",
			data:    []byte{0x08, 0x00},
			wantErr: cerr.MessageWrongType,
		},
		{
			name:    "compressed route truncated uint16 on request",
			data:    []byte{byte(Request)<<1 | RouteCompressMask, 0x00, 0x01},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "compressed route truncated uint16 on notify",
			data:    []byte{byte(Notify)<<1 | RouteCompressMask, 0x00},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "uncompressed route offset at end while reading length byte",
			data:    []byte{byte(Request) << 1, 0x00},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "uncompressed route length exceeds remaining data",
			data:    []byte{byte(Notify) << 1, 0x05, 'a', 'b'},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "request varint without terminator",
			data:    []byte{byte(Request) << 1, 0x80, 0x80},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "response varint without terminator",
			data:    []byte{byte(Response) << 1, 0x80},
			wantErr: cerr.MessageInvalid,
		},
		{
			name:    "compressed route not found in dictionary",
			data:    []byte{byte(Notify)<<1 | RouteCompressMask, 0x00, 0x01},
			wantErr: cerr.MessageRouteNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Decode(tt.data, codec)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Decode() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeRouteBoundaries(t *testing.T) {
	// Uncompressed route whose length exactly consumes the remaining bytes.
	msg, err := Decode([]byte{byte(Notify) << 1, 0x03, 'a', 'b', 'c'}, &Codec{})
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if msg.Route != "abc" || msg.routeCompressed {
		t.Fatalf("Decode() route = %q, compressed = %v, want \"abc\", false", msg.Route, msg.routeCompressed)
	}
	if len(msg.Data) != 0 {
		t.Fatalf("Decode() data length = %d, want 0", len(msg.Data))
	}

	// One trailing payload byte leaves it as m.Data.
	msg, err = Decode([]byte{byte(Notify) << 1, 0x03, 'a', 'b', 'c', 'd'}, &Codec{})
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if msg.Route != "abc" || !bytes.Equal(msg.Data, []byte("d")) {
		t.Fatalf("Decode() route = %q, data = %q, want \"abc\", \"d\"", msg.Route, msg.Data)
	}

	// Empty uncompressed route.
	msg, err = Decode([]byte{byte(Notify) << 1, 0x00}, &Codec{})
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if msg.Route != "" || len(msg.Data) != 0 {
		t.Fatalf("Decode() route = %q, data = %q, want empty", msg.Route, msg.Data)
	}

	// Compressed route using exactly the two remaining bytes after the flag.
	codec := &Codec{}
	codec.SetDictionary(map[string]uint16{"game.user.login": 0x0102})
	msg, err = Decode([]byte{byte(Notify)<<1 | RouteCompressMask, 0x01, 0x02}, codec)
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if msg.Route != "game.user.login" || !msg.routeCompressed {
		t.Fatalf("Decode() route = %q, compressed = %v, want \"game.user.login\", true", msg.Route, msg.routeCompressed)
	}
}

func TestDecodeLegalCompressedRouteRoundTrip(t *testing.T) {
	codec := &Codec{}
	codec.SetDictionary(map[string]uint16{"game.user.login": 0x0102})

	m := &Message{
		Type:  Request,
		ID:    12345,
		Route: "game.user.login",
		Data:  []byte("payload"),
	}

	buf, err := Encode(m, codec)
	if err != nil {
		t.Fatalf("Encode() unexpected error: %v", err)
	}

	decoded, err := Decode(buf, codec)
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if decoded.Type != Request || decoded.ID != 12345 {
		t.Fatalf("Decode() type = %d, id = %d, want %d, 12345", decoded.Type, decoded.ID, Request)
	}
	if decoded.Route != "game.user.login" || !decoded.routeCompressed {
		t.Fatalf("Decode() route = %q, compressed = %v, want \"game.user.login\", true", decoded.Route, decoded.routeCompressed)
	}
	if !bytes.Equal(decoded.Data, []byte("payload")) {
		t.Fatalf("Decode() data = %q, want \"payload\"", decoded.Data)
	}
}

func TestDecodeLegalUncompressedRouteRoundTrip(t *testing.T) {
	codec := &Codec{}

	m := &Message{
		Type:  Push,
		Route: "game.push.message",
		Data:  []byte("hello"),
	}

	buf, err := Encode(m, codec)
	if err != nil {
		t.Fatalf("Encode() unexpected error: %v", err)
	}

	decoded, err := Decode(buf, codec)
	if err != nil {
		t.Fatalf("Decode() unexpected error: %v", err)
	}
	if decoded.Type != Push {
		t.Fatalf("Decode() type = %d, want %d", decoded.Type, Push)
	}
	if decoded.Route != "game.push.message" || decoded.routeCompressed {
		t.Fatalf("Decode() route = %q, compressed = %v, want \"game.push.message\", false", decoded.Route, decoded.routeCompressed)
	}
	if !bytes.Equal(decoded.Data, []byte("hello")) {
		t.Fatalf("Decode() data = %q, want \"hello\"", decoded.Data)
	}
}

// TestDecodeShortInputsNeverPanic exhausts every input shorter than the
// minimum routable header and verifies Decode always returns cleanly.
func TestDecodeShortInputsNeverPanic(t *testing.T) {
	codec := &Codec{}
	codec.SetDictionary(map[string]uint16{"a": 1})

	check := func(data []byte) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Decode(%v) panicked: %v", data, r)
			}
		}()
		_, _ = Decode(data, codec)
	}

	check(nil)
	for i := 0; i < 256; i++ {
		check([]byte{byte(i)})
		for j := 0; j < 256; j++ {
			check([]byte{byte(i), byte(j)})
		}
	}
}
