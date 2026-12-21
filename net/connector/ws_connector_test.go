package cherryConnector

import (
	"net"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWSConnectorAccept(t *testing.T) {
	ws := NewWS("127.0.0.1:0")
	accepted := make(chan net.Conn, 1)
	ws.OnConnect(func(conn net.Conn) {
		accepted <- conn
	})

	ws.Start()
	defer ws.Stop()

	addr := ws.listener.Addr().String()
	client, _, err := websocket.DefaultDialer.Dial("ws://"+addr, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer client.Close()

	select {
	case server := <-accepted:
		_ = server.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("OnConnect was not invoked")
	}
}
