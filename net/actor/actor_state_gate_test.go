package cherryActor

import (
	ccode "github.com/cherry-game/cherry/code"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
)

type gateTestHandler struct {
	Base
	started chan struct{}
	release chan struct{}
	got     chan struct{}
}

func (p *gateTestHandler) AliasID() string { return "gate_test" }

func (p *gateTestHandler) OnInit() {
	close(p.started)
	<-p.release
	p.Remote().Register("ping", p.ping)
}

func (p *gateTestHandler) ping() {
	close(p.got)
}

// A message posted right after Create() must be queued immediately (no blocking)
// and must not reach a handler before OnInit completes.
func TestPostBeforeInitIsQueued(t *testing.T) {
	system := NewSystem()
	system.Start(&callWaitTestApp{})
	defer system.Stop()

	handler := &gateTestHandler{
		started: make(chan struct{}),
		release: make(chan struct{}),
		got:     make(chan struct{}),
	}

	ia, errCode := system.CreateActor("gate_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	<-handler.started

	actor := ia.(*Actor)
	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.gate_test"
	m.FuncName = "ping"

	posted := make(chan struct{})
	go func() {
		actor.PostRemote(m)
		close(posted)
	}()

	select {
	case <-posted:
	case <-time.After(time.Second):
		t.Fatal("PostRemote blocked while the Actor was initializing")
	}

	select {
	case <-handler.got:
		t.Fatal("handler ran before OnInit completed")
	default:
	}

	close(handler.release)

	select {
	case <-handler.got:
	case <-time.After(time.Second):
		t.Fatal("queued message was not processed after OnInit completed")
	}
}
