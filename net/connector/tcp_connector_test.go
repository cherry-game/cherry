package cherryConnector

import (
	"net"
	"testing"
	"time"
)

func TestTCPConnectorAccept(t *testing.T) {
	tcp := NewTCP("127.0.0.1:0")
	accepted := make(chan net.Conn, 1)
	tcp.OnConnect(func(conn net.Conn) {
		accepted <- conn
	})

	tcp.Start()
	defer tcp.Stop()

	addr := tcp.listener.Addr().String()
	client, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	defer client.Close()

	select {
	case server := <-accepted:
		_ = server.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("OnConnect was not invoked")
	}
}
