package simple

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"time"

	cerr "github.com/cherry-game/cherry/error"
)

// Remote function name constants.
const (
	ResponseFuncName = "response"
)

// Codec holds the simple parser configuration: heartbeat timing, buffer sizes,
// maximum data length, byte order, routing table, and the data-route callback.
// A Codec must be created with NewCodec(); the zero value is not usable because
// parseHeader and packing rely on fields such as maxDataLength and endian being
// initialized by the constructor, with no zero-value fallback. Configure it
// through Actor methods before Load starts the parser.
type Codec struct {
	heartbeatTime   time.Duration         // agent heartbeat interval
	writeBacklog    int                   // write/pending channel buffer size
	maxDataLength   uint32                // maximum accepted data payload size in bytes
	endian          binary.ByteOrder      // byte order for message headers
	nodeRouteMap    map[uint32]*NodeRoute // message id → node route
	onDataRouteFunc DataRouteFunc         // data message routing callback
}

// NewCodec creates a Codec with default simple-protocol settings. This is the
// only valid way to construct a Codec; a zero-value Codec is not usable.
func NewCodec() *Codec {
	return &Codec{
		heartbeatTime:   60 * time.Second,
		writeBacklog:    64,
		maxDataLength:   dataLength,
		endian:          binary.BigEndian,
		nodeRouteMap:    make(map[uint32]*NodeRoute),
		onDataRouteFunc: DefaultDataRoute,
	}
}

// SetHeartbeatTime sets the heartbeat interval for agent connections.
// Values less than 1 second are ignored.
func (c *Codec) SetHeartbeatTime(t time.Duration) {
	if t.Seconds() > 1 {
		c.heartbeatTime = t
	}
}

// SetWriteBacklog sets the size of the write and pending channel buffers.
// Values less than or equal to 0 are ignored.
func (c *Codec) SetWriteBacklog(backlog int) {
	if backlog > 0 {
		c.writeBacklog = backlog
	}
}

// SetMaxDataLength sets the maximum allowed data payload size in bytes.
// A zero size is ignored.
func (c *Codec) SetMaxDataLength(size uint32) {
	if size > 0 {
		c.maxDataLength = size
	}
}

// SetEndian sets the byte order used for encoding/decoding message headers.
func (c *Codec) SetEndian(e binary.ByteOrder) {
	if e != nil {
		c.endian = e
	}
}

// AddNodeRoute maps a mid (message id) to a NodeRoute for routing incoming messages.
func (c *Codec) AddNodeRoute(mid uint32, nodeRoute *NodeRoute) {
	if nodeRoute == nil {
		return
	}
	c.nodeRouteMap[mid] = nodeRoute
}

// GetNodeRoute returns the NodeRoute for the given message id.
func (c *Codec) GetNodeRoute(mid uint32) (*NodeRoute, bool) {
	nodeRoute, found := c.nodeRouteMap[mid]
	return nodeRoute, found
}

// SetOnDataRoute sets the callback that handles routing of incoming data messages.
func (c *Codec) SetOnDataRoute(fn DataRouteFunc) {
	if fn != nil {
		c.onDataRouteFunc = fn
	}
}

func (c *Codec) route(agent *Agent, msg *Message, nodeRoute *NodeRoute) {
	c.onDataRouteFunc(agent, msg, nodeRoute)
}

// ReadMessage reads and parses a single message from the connection.
// It returns the message, a break flag (true if the connection should be
// considered closed), and any error encountered.
func (c *Codec) ReadMessage(conn net.Conn) (Message, bool, error) {
	header, err := io.ReadAll(io.LimitReader(conn, int64(headLength)))
	if err != nil {
		return NoneMessage, true, err
	}

	// if the header has no data, we can consider it as a closed connection
	if len(header) == 0 {
		return NoneMessage, true, cerr.PacketConnectClosed
	}

	msg, err := c.parseHeader(header)
	if err != nil {
		return NoneMessage, true, err
	}

	msgData, err := io.ReadAll(io.LimitReader(conn, int64(msg.Len)))
	if err != nil {
		return NoneMessage, true, err
	}

	// A peer closing early can make io.ReadAll return truncated data with a nil
	// error, so a short payload must be rejected explicitly.
	if len(msgData) < int(msg.Len) {
		return NoneMessage, true, cerr.PacketMsgSmallerThanExpected
	}

	msg.Data = msgData

	return msg, false, nil
}

func (c *Codec) parseHeader(header []byte) (Message, error) {
	msg := Message{}

	if len(header) != headLength {
		return msg, cerr.PacketInvalidHeader
	}

	bytesReader := bytes.NewReader(header)
	err := binary.Read(bytesReader, c.endian, &msg.MID)
	if err != nil {
		return msg, err
	}

	err = binary.Read(bytesReader, c.endian, &msg.Len)
	if err != nil {
		return msg, err
	}

	if msg.Len > c.maxDataLength {
		return msg, cerr.PacketSizeExceed
	}

	return msg, nil
}

func (c *Codec) pack(mid uint32, data []byte) ([]byte, error) {
	pkg := bytes.NewBuffer([]byte{})
	binary.Write(pkg, c.endian, mid)
	binary.Write(pkg, c.endian, uint32(len(data)))
	binary.Write(pkg, c.endian, data)
	return pkg.Bytes(), nil
}
