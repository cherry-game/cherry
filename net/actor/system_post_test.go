package cherryActor

import (
	"sync"
	"testing"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
	cserializer "github.com/cherry-game/cherry/net/serializer"
)

func newPostTestSystem(t *testing.T) *System {
	t.Helper()

	s := NewSystem()
	s.Start(&callWaitTestApp{})

	return s
}

func TestPostLocalUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.missing"
	m.FuncName = "ping"

	if code := s.PostLocal(m); code != ccode.ActorNotFound {
		t.Fatalf("PostLocal code = %d, want %d", code, ccode.ActorNotFound)
	}
}

func TestPostRemoteUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.missing"
	m.FuncName = "ping"

	if code := s.PostRemote(m); code != ccode.ActorNotFound {
		t.Fatalf("PostRemote code = %d, want %d", code, ccode.ActorNotFound)
	}
}

// initPostTestHandler blocks in OnInit so the Actor stays in InitState until
// the test releases it, then registers local/remote handlers.
type initPostTestHandler struct {
	Base
	started     chan struct{}
	release     chan struct{}
	gotLocal    chan struct{}
	gotRemote   chan struct{}
	gotCall     chan struct{}
	gotCallWait chan struct{}
}

func (*initPostTestHandler) AliasID() string { return "init_post_test" }

func (p *initPostTestHandler) OnInit() {
	close(p.started)
	<-p.release

	p.Local().Register("local_ping", p.localPing)
	p.Remote().Register("remote_ping", p.remotePing)
	p.Remote().Register("call_ping", p.callPing)
	p.Remote().Register("callwait_ping", p.callWaitPing)
}

func (p *initPostTestHandler) localPing(_ *cproto.Session, _ *string) { close(p.gotLocal) }
func (p *initPostTestHandler) remotePing()                            { close(p.gotRemote) }
func (p *initPostTestHandler) callPing()                              { close(p.gotCall) }
func (p *initPostTestHandler) callWaitPing() int32 {
	close(p.gotCallWait)
	return ccode.OK
}

func newInitPostTestHandler() *initPostTestHandler {
	return &initPostTestHandler{
		started:     make(chan struct{}),
		release:     make(chan struct{}),
		gotLocal:    make(chan struct{}),
		gotRemote:   make(chan struct{}),
		gotCall:     make(chan struct{}),
		gotCallWait: make(chan struct{}),
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A message posted to an Actor still in InitState must be accepted and queued,
// then handled after OnInit returns.
func TestPostToInitStateActorQueuedAndProcessed(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{serializer: cserializer.NewJSON()})

	handler := newInitPostTestHandler()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(handler.release) }) }
	defer func() {
		release()
		s.Stop()
	}()

	ia, errCode := s.CreateActor("init_post_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	<-handler.started // OnInit is blocked, so the actor is still InitState.
	if state := ia.(*Actor).State(); state != InitState {
		t.Fatalf("state = %d, want InitState", state)
	}

	localMsg := cfacade.GetMessage()
	localMsg.Source = "callwait_test.driver"
	localMsg.Target = "callwait_test.init_post_test"
	localMsg.FuncName = "local_ping"
	localMsg.Args = []byte(`""`)
	localMsg.Session = &cproto.Session{}
	if code := s.PostLocal(localMsg); ccode.IsFail(code) {
		t.Fatalf("PostLocal to an InitState actor code = %d, want OK", code)
	}

	remoteMsg := cfacade.GetMessage()
	remoteMsg.Source = "callwait_test.driver"
	remoteMsg.Target = "callwait_test.init_post_test"
	remoteMsg.FuncName = "remote_ping"
	if code := s.PostRemote(remoteMsg); ccode.IsFail(code) {
		t.Fatalf("PostRemote to an InitState actor code = %d, want OK", code)
	}

	select {
	case <-handler.gotLocal:
		t.Fatal("local message must not reach the handler before OnInit completes")
	default:
	}
	select {
	case <-handler.gotRemote:
		t.Fatal("remote message must not reach the handler before OnInit completes")
	default:
	}

	release()

	waitClosed(t, handler.gotLocal, "local handler")
	waitClosed(t, handler.gotRemote, "remote handler")
}

// System.Call and System.CallWait must reach an Actor still in InitState; the
// reply arrives once OnInit completes.
func TestCallAndCallWaitToInitStateActor(t *testing.T) {
	s := newPostTestSystem(t)

	handler := newInitPostTestHandler()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(handler.release) }) }
	defer func() {
		release()
		s.Stop()
	}()

	ia, errCode := s.CreateActor("init_call_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}
	actor := ia.(*Actor)

	<-handler.started
	if actor.State() != InitState {
		t.Fatalf("state = %d, want InitState", actor.State())
	}

	if code := s.Call("callwait_test.driver", "callwait_test.init_call_test", "call_ping", nil); code != ccode.OK {
		t.Fatalf("Call code = %d, want %d", code, ccode.OK)
	}

	resultCh := make(chan int32, 1)
	go func() {
		resultCh <- s.CallWait("callwait_test.driver", "callwait_test.init_call_test", "callwait_ping", nil, nil)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for actor.remoteMail.Count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("queued remote count = %d, want at least 2", actor.remoteMail.Count())
		}
		time.Sleep(time.Millisecond)
	}

	// CallWait must still be waiting because the message loop has not started.
	select {
	case code := <-resultCh:
		t.Fatalf("CallWait returned %d before OnInit completed", code)
	default:
	}

	release()

	waitClosed(t, handler.gotCall, "Call handler")
	waitClosed(t, handler.gotCallWait, "CallWait handler")

	select {
	case code := <-resultCh:
		if code != ccode.OK {
			t.Fatalf("CallWait code = %d, want %d", code, ccode.OK)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CallWait did not reply after OnInit completed")
	}
}

// A StopState Actor must reject messages and fail synchronous calls fast.
func TestPostToStopStateActorRejected(t *testing.T) {
	s := newPostTestSystem(t)

	handler := newInitPostTestHandler()
	defer func() {
		close(handler.release)
		s.Stop()
	}()

	ia, errCode := s.CreateActor("stop_post_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}
	actor := ia.(*Actor)

	<-handler.started
	actor.setState(StopState)

	localMsg := cfacade.GetMessage()
	localMsg.Source = "callwait_test.driver"
	localMsg.Target = "callwait_test.stop_post_test"
	localMsg.FuncName = "local_ping"
	if code := s.PostLocal(localMsg); code != ccode.ActorStopped {
		t.Fatalf("PostLocal code = %d, want %d", code, ccode.ActorStopped)
	}

	remoteMsg := cfacade.GetMessage()
	remoteMsg.Source = "callwait_test.driver"
	remoteMsg.Target = "callwait_test.stop_post_test"
	remoteMsg.FuncName = "remote_ping"
	if code := s.PostRemote(remoteMsg); code != ccode.ActorStopped {
		t.Fatalf("PostRemote code = %d, want %d", code, ccode.ActorStopped)
	}

	start := time.Now()
	if code := s.CallWait("callwait_test.driver", "callwait_test.stop_post_test", "callwait_ping", nil, nil); code != ccode.ActorStopped {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.ActorStopped)
	}
	if elapsed := time.Since(start); elapsed >= s.callTimeout {
		t.Fatalf("CallWait to a StopState actor should fail fast, took %v", elapsed)
	}
}

func TestCallWaitUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	code := s.CallWait("callwait_test.driver", "callwait_test.missing", "ping", nil, nil)
	if code != ccode.ActorNotFound {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.ActorNotFound)
	}
}
