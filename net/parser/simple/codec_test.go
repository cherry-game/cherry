package simple

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	cerr "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
)

// testApp is a minimal IApplication stub used only to construct an Actor.
type testApp struct {
	cfacade.IApplication
}

type readerConn struct {
	r io.Reader
}

func (c *readerConn) Read(b []byte) (int, error)       { return c.r.Read(b) }
func (c *readerConn) Write(b []byte) (int, error)      { return len(b), nil }
func (c *readerConn) Close() error                     { return nil }
func (c *readerConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *readerConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *readerConn) SetDeadline(time.Time) error      { return nil }
func (c *readerConn) SetReadDeadline(time.Time) error  { return nil }
func (c *readerConn) SetWriteDeadline(time.Time) error { return nil }

func encodeSimpleHeader(mid, length uint32, order binary.ByteOrder) []byte {
	header := make([]byte, headLength)
	order.PutUint32(header[0:4], mid)
	order.PutUint32(header[4:8], length)
	return header
}

func TestReadMessageShortPayload(t *testing.T) {
	codec := NewCodec()

	header := encodeSimpleHeader(7, 10, codec.endian)
	payload := []byte{1, 2, 3, 4}
	raw := append(append([]byte{}, header...), payload...)
	conn := &readerConn{r: bytes.NewReader(raw)}

	msg, isBreak, err := codec.ReadMessage(conn)
	if !isBreak {
		t.Fatal("expected isBreak to be true on short payload")
	}
	if !errors.Is(err, cerr.PacketMsgSmallerThanExpected) {
		t.Fatalf("expected PacketMsgSmallerThanExpected, got %v", err)
	}
	if msg.MID != 0 || msg.Len != 0 || msg.Data != nil {
		t.Fatalf("expected NoneMessage, got %+v", msg)
	}

	// A complete payload still succeeds.
	full := append(append([]byte{}, header...), bytes.Repeat([]byte{9}, 10)...)
	conn = &readerConn{r: bytes.NewReader(full)}

	msg, isBreak, err = codec.ReadMessage(conn)
	if isBreak || err != nil {
		t.Fatalf("expected complete message, got isBreak=%v err=%v", isBreak, err)
	}
	if msg.MID != 7 || msg.Len != 10 || len(msg.Data) != 10 {
		t.Fatalf("unexpected message: %+v", msg)
	}
}

func TestParseHeaderDefaultMaxDataLength(t *testing.T) {
	codec := NewCodec()

	if _, err := codec.parseHeader(encodeSimpleHeader(1, 4096, codec.endian)); err != nil {
		t.Fatalf("Len=4096 should pass default limit, got %v", err)
	}
	if _, err := codec.parseHeader(encodeSimpleHeader(1, 4097, codec.endian)); !errors.Is(err, cerr.PacketSizeExceed) {
		t.Fatalf("Len=4097 should exceed default limit, got %v", err)
	}
}

func TestSetMaxDataLength(t *testing.T) {
	codec := NewCodec()
	codec.SetMaxDataLength(8192)

	if _, err := codec.parseHeader(encodeSimpleHeader(1, 4097, codec.endian)); err != nil {
		t.Fatalf("Len=4097 should pass with limit 8192, got %v", err)
	}
	if _, err := codec.parseHeader(encodeSimpleHeader(1, 8192, codec.endian)); err != nil {
		t.Fatalf("Len=8192 should pass with limit 8192, got %v", err)
	}
	if _, err := codec.parseHeader(encodeSimpleHeader(1, 8193, codec.endian)); !errors.Is(err, cerr.PacketSizeExceed) {
		t.Fatalf("Len=8193 should exceed limit 8192, got %v", err)
	}

	// Zero is ignored and keeps the current limit.
	codec.SetMaxDataLength(0)
	if codec.maxDataLength != 8192 {
		t.Fatalf("SetMaxDataLength(0) changed limit to %d", codec.maxDataLength)
	}
	if _, err := codec.parseHeader(encodeSimpleHeader(1, 8192, codec.endian)); err != nil {
		t.Fatalf("Len=8192 should still pass after ignored zero, got %v", err)
	}

	// Actor delegates to its shared codec.
	actor := NewActor(&testApp{}, "agent")
	actor.SetMaxDataLength(8192)
	if actor.codec.maxDataLength != 8192 {
		t.Fatalf("Actor.SetMaxDataLength did not update codec: got %d", actor.codec.maxDataLength)
	}
	if _, err := actor.codec.parseHeader(encodeSimpleHeader(1, 8192, actor.codec.endian)); err != nil {
		t.Fatalf("Len=8192 should pass actor limit, got %v", err)
	}
	if _, err := actor.codec.parseHeader(encodeSimpleHeader(1, 8193, actor.codec.endian)); !errors.Is(err, cerr.PacketSizeExceed) {
		t.Fatalf("Len=8193 should exceed actor limit, got %v", err)
	}
	actor.SetMaxDataLength(0)
	if actor.codec.maxDataLength != 8192 {
		t.Fatalf("Actor.SetMaxDataLength(0) changed limit to %d", actor.codec.maxDataLength)
	}
}
