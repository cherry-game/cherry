package pomeloMessage

import (
	"encoding/binary"
	"fmt"

	cerr "github.com/cherry-game/cherry/error"
	ccompress "github.com/cherry-game/cherry/extend/compress"
)

var (
	nilMessage = Message{}
)

// Message represents an unmarshaled message (or one to be marshaled).
// The message protocol wraps the message header, including route and message type.
// Different message types have different headers: a header may carry a message id
// (requestID) and/or route information. Because routes may be compressed, push
// messages have an empty message id, and responses to client requests have an
// empty route.
// The message header has three parts: flag, message id and route:
//
//	flag(1byte) + message id(0~5byte) + route(0~256bytes)
//
// The flag byte is mandatory and determines the message type and content format;
// message id and route are optional. The message id uses varint encoding (0~5
// bytes). The route is a length-prefixed string (0~255 bytes).
//
// flag layout:
//
//	preserved(4bits) + message type(3 bits) + route(1bit)
//
// message type is in the range 0~7:
//
// request  ----000-  <message id> <route>
// notify   ----001-  <route>
// response ----010-  <message id>
// push     ----011-  <route>
//
// The last bit indicates whether the route is compressed. When it is 1, the route
// field is looked up through the dictionary. When it is 0, the route is encoded
// as a uInt8 length followed by the UTF-8 route string (maximum 256 bytes).
type Message struct {
	Type            Type   // message type (request/notify/response/push)
	ID              uint   // unique id, zero in notify mode
	Route           string // route for locating service
	Data            []byte // raw payload
	routeCompressed bool   // whether the route is compressed
	Error           bool   // response error
}

func New() Message {
	return Message{}
}

func (t *Message) String() string {
	return fmt.Sprintf("Type: %s, ID: %d, Route: %s, RouteCompressed: %t, Data: %v, BodyLength: %d, Error:%v",
		t.Type.String(),
		t.ID,
		t.Route,
		t.routeCompressed,
		t.Data,
		len(t.Data),
		t.Error,
	)
}

// Encode marshals message to binary format. Different message types is corresponding to
// different message header, message types is identified by 2-4 bit of flag field. The
// relationship between message types and message header is presented as follows:
// ------------------------------------------
// |   type   |  flag  |       other        |
// |----------|--------|--------------------|
// | request  |----000-|<message id>|<route>|
// | notify   |----001-|<route>             |
// | response |----010-|<message id>        |
// | push     |----011-|<route>             |
// ------------------------------------------
// The figure above indicates that the bit does not affect the type of message.
// See ref: https://github.com/lonnng/nano/blob/master/docs/communication_protocol.md
// See ref: https://github.com/NetEase/pomelo/wiki/%E5%8D%8F%E8%AE%AE%E6%A0%BC%E5%BC%8F
func Encode(m *Message, codec *Codec) ([]byte, error) {
	if InvalidType(m.Type) {
		return nil, cerr.MessageWrongType
	}

	buf := make([]byte, 0)
	flag := byte(m.Type) << 1

	code, compressed := codec.GetCode(m.Route)

	if compressed {
		flag |= RouteCompressMask
	}

	if m.Error {
		flag |= ErrorMask
	}

	buf = append(buf, flag)

	if m.Type == Request || m.Type == Response {
		n := m.ID
		// variant length encode
		for {
			b := byte(n % 128)
			n >>= 7
			if n != 0 {
				buf = append(buf, b+128)
			} else {
				buf = append(buf, b)
				break
			}
		}
	}

	if Routable(m.Type) {
		if compressed {
			buf = append(buf, byte((code>>8)&0xFF))
			buf = append(buf, byte(code&0xFF))
		} else {
			buf = append(buf, byte(len(m.Route)))
			buf = append(buf, []byte(m.Route)...)
		}
	}

	if codec.DataCompression() {
		d, err := ccompress.DeflateData(m.Data)
		if err != nil {
			return nil, err
		}

		if len(d) < len(m.Data) {
			m.Data = d
			buf[0] |= GZIPMask
		}
	}

	buf = append(buf, m.Data...)
	return buf, nil
}

// Decode unmarshal the bytes slice to a message
// See ref: https://github.com/lonnng/nano/blob/master/docs/communication_protocol.md
func Decode(data []byte, codec *Codec) (Message, error) {
	if len(data) < MsgHeadLength {
		return nilMessage, cerr.MessageInvalid
	}

	m := New()
	flag := data[0]
	offset := 1
	m.Type = Type((flag >> 1) & TypeMask)

	if InvalidType(m.Type) {
		return nilMessage, cerr.MessageWrongType
	}

	if m.Type == Request || m.Type == Response {
		id := uint(0)
		terminated := false
		// little end byte order
		// WARNING: must can be stored in 64 bits integer
		// variant length encode
		for i := offset; i < len(data); i++ {
			b := data[i]
			id += uint(b&0x7F) << uint(7*(i-offset))
			if b < 128 {
				offset = i + 1
				terminated = true
				break
			}
		}
		// truncated varint without a terminating byte
		if !terminated {
			return nilMessage, cerr.MessageInvalid
		}
		m.ID = id
	}

	m.Error = flag&ErrorMask == ErrorMask

	if Routable(m.Type) {
		if flag&RouteCompressMask == 1 {
			// compressed route: two-byte dictionary code
			if offset+2 > len(data) {
				return nilMessage, cerr.MessageInvalid
			}
			m.routeCompressed = true
			code := binary.BigEndian.Uint16(data[offset : offset+2])
			route, found := codec.GetRoute(code)
			if !found {
				return nilMessage, cerr.MessageRouteNotFound
			}
			m.Route = route
			offset += 2
		} else {
			// uncompressed route: one-byte length followed by route bytes
			if offset >= len(data) {
				return nilMessage, cerr.MessageInvalid
			}
			rl := data[offset]
			offset++
			if offset+int(rl) > len(data) {
				return nilMessage, cerr.MessageInvalid
			}
			m.Route = string(data[offset:(offset + int(rl))])
			offset += int(rl)
		}
	}

	m.Data = data[offset:]

	var err error
	if flag&GZIPMask == GZIPMask {
		m.Data, err = ccompress.InflateData(m.Data)
		if err != nil {
			return nilMessage, err
		}
	}

	return m, nil
}
