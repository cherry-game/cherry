package pomelo

import (
	pmessage "github.com/cherry-game/cherry/net/parser/pomelo/message"
	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
	"reflect"
	"testing"
	"time"
)

// Init must fill only missing defaults and never overwrite settings applied before Init.
func TestCommandInitPreservesCustomSettings(t *testing.T) {
	dict := map[string]uint16{"game.login": uint16(1)}

	customRouteCalled := false
	customRouteFn := func(*Agent, *pmessage.Route, *pmessage.Message) {
		customRouteCalled = true
	}
	customPacketCalled := false
	customPacketHandler := func(*Agent, *ppacket.Packet) {
		customPacketCalled = true
	}

	cmd := NewCommand()
	cmd.SetHeartbeat(15 * time.Second)
	cmd.SetSysData("custom_key", "custom_value")
	cmd.SetData(DataSerializer, "custom-serializer")
	cmd.SetDictionary(dict)
	cmd.SetDataCompression(true)
	cmd.SetReadMaxPacketSize(1024 * 64)
	cmd.SetWriteMaxPacketSize(1024 * 32)
	cmd.SetWriteBacklog(128)
	cmd.SetOnDataRoute(customRouteFn)
	cmd.SetOnPacket(ppacket.Heartbeat, customPacketHandler)

	cmd.Init(&gateTestApp{})

	if cmd.heartbeatTime != 15*time.Second {
		t.Fatalf("heartbeatTime = %v, want 15s", cmd.heartbeatTime)
	}
	if cmd.readMaxPacketSize != 1024*64 {
		t.Fatalf("readMaxPacketSize = %d, want %d", cmd.readMaxPacketSize, 1024*64)
	}
	if cmd.writeMaxPacketSize != 1024*32 {
		t.Fatalf("writeMaxPacketSize = %d, want %d", cmd.writeMaxPacketSize, 1024*32)
	}
	if cmd.writeBacklog != 128 {
		t.Fatalf("writeBacklog = %d, want 128", cmd.writeBacklog)
	}
	if !cmd.codec.DataCompression() {
		t.Fatal("data compression should stay enabled")
	}

	if got := cmd.sysData[DataHeartbeat]; got != float64(15) {
		t.Fatalf("sysData[heartbeat] = %v, want 15", got)
	}
	if got := cmd.sysData["custom_key"]; got != "custom_value" {
		t.Fatalf("sysData[custom_key] = %v, want custom_value", got)
	}
	if got := cmd.sysData[DataSerializer]; got != "custom-serializer" {
		t.Fatalf("sysData[serializer] = %v, want custom-serializer", got)
	}
	if !reflect.DeepEqual(cmd.sysData[DataDict], dict) {
		t.Fatalf("sysData[dict] = %v, want %v", cmd.sysData[DataDict], dict)
	}

	if got := reflect.ValueOf(cmd.onDataRouteFunc).Pointer(); got != reflect.ValueOf(customRouteFn).Pointer() {
		t.Fatal("Init overwrote custom onDataRouteFunc")
	}
	if got := reflect.ValueOf(cmd.onPacketFuncMap[ppacket.Heartbeat]).Pointer(); got != reflect.ValueOf(customPacketHandler).Pointer() {
		t.Fatal("Init overwrote custom Heartbeat packet handler")
	}
	if _, found := cmd.onPacketFuncMap[ppacket.Data]; !found {
		t.Fatal("Init should still install the default Data packet handler")
	}
	if len(cmd.handshakeBytes) == 0 {
		t.Fatal("Init should encode the handshake packet")
	}

	cmd.onDataRouteFunc(nil, nil, nil)
	if !customRouteCalled {
		t.Fatal("custom route handler was not preserved")
	}
	cmd.onPacketFuncMap[ppacket.Heartbeat](nil, nil)
	if !customPacketCalled {
		t.Fatal("custom packet handler was not preserved")
	}
}

func TestHandshakeStateTransitions(t *testing.T) {
	agent := NewAgent(nil, NewCommand(), closeTestConn{}, "hs-1", "node.hs-1")

	// Handshake before Run (AgentInit) is ignored.
	HandshakeCommand(agent, nil)
	if agent.State() != AgentInit {
		t.Fatalf("state = %d, want AgentInit", agent.State())
	}

	// Run switches Init -> Started.
	if !agent.state.CompareAndSwap(AgentInit, AgentStarted) {
		t.Fatal("failed to switch state to AgentStarted")
	}

	// Ack before Handshake is rejected.
	HandshakeACKCommand(agent, nil)
	if agent.State() != AgentStarted {
		t.Fatalf("state = %d, want AgentStarted", agent.State())
	}

	// Handshake: Started -> WaitAck.
	HandshakeCommand(agent, nil)
	if agent.State() != AgentWaitAck {
		t.Fatalf("state = %d, want AgentWaitAck", agent.State())
	}

	// Ack: WaitAck -> Working.
	HandshakeACKCommand(agent, nil)
	if agent.State() != AgentWorking {
		t.Fatalf("state = %d, want AgentWorking", agent.State())
	}

	// Repeated Handshake must not rewind Working.
	HandshakeCommand(agent, nil)
	if agent.State() != AgentWorking {
		t.Fatalf("state = %d, want AgentWorking", agent.State())
	}

	// Closed is terminal: handshake handlers must not override it.
	agent.state.Store(AgentClosed)
	HandshakeCommand(agent, nil)
	HandshakeACKCommand(agent, nil)
	if agent.State() != AgentClosed {
		t.Fatalf("state = %d, want AgentClosed", agent.State())
	}
}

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
