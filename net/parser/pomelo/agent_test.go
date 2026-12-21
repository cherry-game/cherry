package pomelo

import (
	cfacade "github.com/cherry-game/cherry/facade"
	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type closeTestConn struct{}

func (closeTestConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (closeTestConn) Write(b []byte) (int, error)      { return len(b), nil }
func (closeTestConn) Close() error                     { return nil }
func (closeTestConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (closeTestConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (closeTestConn) SetDeadline(time.Time) error      { return nil }
func (closeTestConn) SetReadDeadline(time.Time) error  { return nil }
func (closeTestConn) SetWriteDeadline(time.Time) error { return nil }

func newCloseTestAgent(sid string) *Agent {
	return NewAgent(nil, NewCommand(), closeTestConn{}, cfacade.SID(sid), "node."+sid)
}

func TestAddOnCloseBeforeAndAfterClose(t *testing.T) {
	agent := newCloseTestAgent("close-order")

	called := 0
	agent.AddOnClose(func(*Agent) { called++ })

	agent.Close()
	agent.closeClean()

	if called != 1 {
		t.Fatalf("registered callback called %d times, want 1", called)
	}

	agent.AddOnClose(func(*Agent) { called++ })
	if len(agent.onCloseFunc) != 0 {
		t.Fatalf("AddOnClose appended after closeClean: len=%d", len(agent.onCloseFunc))
	}
}

func TestAddOnCloseAfterRunRejected(t *testing.T) {
	agent := newCloseTestAgent("close-started")
	agent.state.Store(AgentStarted) // simulate Run having started

	agent.AddOnClose(func(*Agent) {})
	if len(agent.onCloseFunc) != 0 {
		t.Fatalf("AddOnClose appended after Run: len=%d", len(agent.onCloseFunc))
	}
}

// blockingCloseConn blocks Read and Write until Close is called, mimicking a
// stalled connection so tests can verify that Agent.Close unblocks both sides.
type blockingCloseConn struct {
	readEntered  chan struct{}
	writeEntered chan struct{}
	closed       chan struct{}
	closeOnce    sync.Once
	closeCalls   atomic.Int32
}

func newBlockingCloseConn() *blockingCloseConn {
	return &blockingCloseConn{
		readEntered:  make(chan struct{}, 1),
		writeEntered: make(chan struct{}, 1),
		closed:       make(chan struct{}),
	}
}

func (c *blockingCloseConn) Read([]byte) (int, error) {
	select {
	case c.readEntered <- struct{}{}:
	default:
	}
	<-c.closed
	return 0, io.ErrClosedPipe
}

func (c *blockingCloseConn) Write(b []byte) (int, error) {
	select {
	case c.writeEntered <- struct{}{}:
	default:
	}
	<-c.closed
	return 0, io.ErrClosedPipe
}

func (c *blockingCloseConn) Close() error {
	c.closeCalls.Add(1)
	c.closeOnce.Do(func() {
		close(c.closed)
	})
	return nil
}

func (c *blockingCloseConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *blockingCloseConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *blockingCloseConn) SetDeadline(time.Time) error      { return nil }
func (c *blockingCloseConn) SetReadDeadline(time.Time) error  { return nil }
func (c *blockingCloseConn) SetWriteDeadline(time.Time) error { return nil }

// TestCloseUnblocksBlockedWriteAndRunsTeardown verifies that Close closes the
// connection to wake a writeChan stuck in conn.Write, allowing writeChan to
// finish teardown and run onClose callbacks.
func TestCloseUnblocksBlockedWriteAndRunsTeardown(t *testing.T) {
	conn := newBlockingCloseConn()
	agent := NewAgent(nil, NewCommand(), conn, cfacade.SID("close-blocked"), "node.close-blocked")

	teardown := make(chan struct{}, 1)
	agent.AddOnClose(func(*Agent) {
		teardown <- struct{}{}
	})

	agent.Run()

	// Queue a raw write and wait until writeChan is blocked in conn.Write.
	agent.SendRaw([]byte("blocked-write"))
	select {
	case <-conn.writeEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("writeChan did not enter conn.Write")
	}

	// readChan should also be blocked in conn.Read.
	select {
	case <-conn.readEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("readChan did not enter conn.Read")
	}

	closeDone := make(chan struct{})
	go func() {
		agent.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked")
	}

	select {
	case <-teardown:
	case <-time.After(5 * time.Second):
		t.Fatal("onClose callback did not run after Close")
	}

	// closeClean performs a final conn.Close after callbacks; observing the
	// second call confirms teardown reached the end.
	deadline := time.Now().Add(5 * time.Second)
	for conn.closeCalls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := conn.closeCalls.Load(); got < 2 {
		t.Fatalf("conn.Close called %d times, want at least 2 (Close + closeClean)", got)
	}
	if !agent.IsClosed() {
		t.Fatal("agent state is not AgentClosed")
	}
}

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
