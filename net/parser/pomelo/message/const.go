package pomeloMessage

// Message types
const (
	Request  Type = 0x00 // ----000-
	Notify   Type = 0x01 // ----001-
	Response Type = 0x02 // ----010-
	Push     Type = 0x03 // ----011-
)

// Type represents the type of message, which could be Request/Notify/Response/Push
type Type byte

var typeMap = map[Type]string{
	Request:  "Request",
	Notify:   "Notify",
	Response: "Response",
	Push:     "Push",
}

func (t *Type) String() string {
	return typeMap[*t]
}

func Routable(t Type) bool {
	return t == Request || t == Notify || t == Push
}

func InvalidType(t Type) bool {
	return t < Request || t > Push
}

// Masks used to operate on the flag byte.
const (
	RouteCompressMask = 0x01 // route compression enabled 00000001
	MsgHeadLength     = 0x02 // message header length 00000010
	TypeMask          = 0x07 // message type mask 00000111
	GZIPMask          = 0x10 // data compressed gzip mark
	ErrorMask         = 0x20 // response error flag 00100000
)
