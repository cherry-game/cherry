package cherryActor

import (
	"errors"
	ccode "github.com/cherry-game/cherry/code"
	cerror "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
	"testing"
	"time"
)

func TestInvokePanicErrorKind(t *testing.T) {
	err := cerror.NewActorInvokePanicError("boom")

	var panicErr *cerror.ActorInvokePanicError
	if !errors.As(err, &panicErr) {
		t.Fatalf("errors.As(*ActorInvokePanicError) = false, err = %v", err)
	}

	if panicErr.Value != "boom" {
		t.Fatalf("panic value = %v, want boom", panicErr.Value)
	}
}

func TestInvokeFuncNotFoundErrorKind(t *testing.T) {
	err := cerror.ActorInvokeFuncNotFound

	if !errors.Is(err, cerror.ActorInvokeFuncNotFound) {
		t.Fatalf("errors.Is(ActorInvokeFuncNotFound) = false, err = %v", err)
	}
}

func TestInvokeEncodeArgsErrorKind(t *testing.T) {
	cause := errors.New("decode failed")
	err := cerror.NewActorInvokeEncodeArgsError("doSomething", cause)

	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(cause) = false, err = %v", err)
	}

	var encodeErr *cerror.ActorInvokeEncodeArgsError
	if !errors.As(err, &encodeErr) {
		t.Fatalf("errors.As(*ActorInvokeEncodeArgsError) = false, err = %v", err)
	}

	if encodeErr.FuncName != "doSomething" || encodeErr.Err != cause {
		t.Fatalf("encode err = %+v", encodeErr)
	}
}

func TestInvokeAppNilErrorKind(t *testing.T) {
	err := cerror.NewActorInvokeAppNilError("actor-1", "fn")

	var appErr *cerror.ActorInvokeAppNilError
	if !errors.As(err, &appErr) {
		t.Fatalf("errors.As(*ActorInvokeAppNilError) = false, err = %v", err)
	}
	if appErr.ActorID != "actor-1" || appErr.FuncName != "fn" {
		t.Fatalf("unexpected error fields: %+v", appErr)
	}
}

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
