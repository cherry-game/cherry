package pomelo

import "testing"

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
