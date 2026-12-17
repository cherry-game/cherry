package pomelo

import (
	"testing"

	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
)

func newTestPacket(t *testing.T, typ ppacket.Type, data []byte) *ppacket.Packet {
	t.Helper()

	raw, err := ppacket.Encode(typ, data, 0)
	if err != nil {
		t.Fatalf("encode packet failed: %v", err)
	}

	packets, err := ppacket.Decode(raw, ppacket.DefaultMaxPacketSize)
	if err != nil {
		t.Fatalf("decode packet failed: %v", err)
	}
	if len(packets) != 1 {
		t.Fatalf("decode packet count = %d, want 1", len(packets))
	}
	return packets[0]
}

func TestProcessPacketRecoversHandlerPanic(t *testing.T) {
	agent := newCloseTestAgent("packet-panic")
	agent.cmd.SetOnPacket(ppacket.Data, func(a *Agent, p *ppacket.Packet) {
		panic("handler panic")
	})

	pkg := newTestPacket(t, ppacket.Data, []byte("boom"))
	agent.processPacket(pkg) // must not propagate the panic

	if !agent.IsClosed() {
		t.Fatal("agent should be closed after handler panic")
	}

	// Close must remain idempotent after the recover path.
	agent.Close()
}

func TestProcessPacketNormalPath(t *testing.T) {
	agent := newCloseTestAgent("packet-normal")
	called := false
	agent.cmd.SetOnPacket(ppacket.Heartbeat, func(a *Agent, p *ppacket.Packet) {
		called = true
	})

	pkg := newTestPacket(t, ppacket.Heartbeat, nil)
	agent.processPacket(pkg)

	if !called {
		t.Fatal("packet handler was not called")
	}
	if agent.IsClosed() {
		t.Fatal("agent should remain open on normal path")
	}
}
