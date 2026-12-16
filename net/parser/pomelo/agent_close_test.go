package pomelo

import (
	"io"
	"net"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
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
