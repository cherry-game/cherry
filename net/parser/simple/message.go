package simple

// Package-level message constants.
const (
	headLength        = 8    // header size: MID uint32(4 bytes) + DataLen uint32(4 bytes)
	dataLength uint32 = 4096 // default maximum allowed data payload size
)

var (
	NoneMessage = Message{} // zero-value sentinel
)

// Message represents a decoded simple-protocol message.
// The wire format is: MID(4 bytes) + DataLen(4 bytes) + Data(DataLen bytes).
type Message struct {
	MID  uint32 // message id for request/response matching
	Len  uint32 // length of the data payload
	Data []byte // payload bytes
}
