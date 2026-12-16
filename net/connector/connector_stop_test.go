package cherryConnector

import (
	"net"
	"testing"
)

// Start must return without blocking and Stop must be idempotent.
func TestConnectorStartStop(t *testing.T) {
	for i := 0; i < 20; i++ {
		tcp := NewTCP("127.0.0.1:0")
		tcp.OnConnect(func(conn net.Conn) {
			_ = conn.Close()
		})

		tcp.Start()
		tcp.Stop()
		tcp.Stop()
	}
}

func TestConnectorStartAfterStop(t *testing.T) {
	tcp := NewTCP("127.0.0.1:0")
	tcp.OnConnect(func(conn net.Conn) {
		_ = conn.Close()
	})

	tcp.Stop()
	tcp.Start()
}

func TestConnectorStopIsTerminal(t *testing.T) {
	ws := NewWS("127.0.0.1:0")
	ws.OnConnect(func(conn net.Conn) {
		_ = conn.Close()
	})

	ws.Start()
	ws.Stop()
	ws.Start() // must be a no-op after Stop

	ws.Setup(1) // must be ignored after Stop
	if ws.Running() {
		t.Fatal("connector must stay stopped after Setup/Start")
	}
}
