package pomelo

import (
	"testing"

	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
)

func TestCommandPacketSizeLimits(t *testing.T) {
	cmd := NewCommand()
	cmd.SetReadMaxPacketSize(128)
	cmd.SetWriteMaxPacketSize(4)

	if cmd.readMaxPacketSize != 128 {
		t.Fatalf("readMaxPacketSize = %d, want 128", cmd.readMaxPacketSize)
	}
	if _, err := cmd.EncodePacket(ppacket.Data, []byte("12345")); err == nil {
		t.Fatal("expected PacketSizeExceed")
	}
	if _, err := cmd.EncodePacket(ppacket.Data, []byte("1234")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cmd.SetReadMaxPacketSize(0)
	cmd.SetWriteMaxPacketSize(0)
	if cmd.readMaxPacketSize != ppacket.DefaultMaxPacketSize {
		t.Fatalf("readMaxPacketSize = %d, want default", cmd.readMaxPacketSize)
	}
	if cmd.writeMaxPacketSize != ppacket.DefaultMaxPacketSize {
		t.Fatalf("writeMaxPacketSize = %d, want default", cmd.writeMaxPacketSize)
	}
}
