package cherryActor

import (
	"sync"
	"testing"

	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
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

	if s.PostLocal(m) {
		t.Fatal("PostLocal to a missing actor should return false")
	}
}

func TestPostRemoteUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.missing"
	m.FuncName = "ping"

	if s.PostRemote(m) {
		t.Fatal("PostRemote to a missing actor should return false")
	}
}

func TestPostToNonWorkerActor(t *testing.T) {
	s := newPostTestSystem(t)

	handler := &gateTestHandler{
		started: make(chan struct{}),
		release: make(chan struct{}),
		got:     make(chan struct{}),
	}

	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(handler.release) }) }
	defer func() {
		release()
		s.Stop()
	}()

	if _, err := s.CreateActor("gate_test", handler); err != nil {
		t.Fatalf("create actor: %v", err)
	}

	<-handler.started // OnInit is blocked, so the actor is still InitState.

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.gate_test"
	m.FuncName = "ping"

	if s.PostLocal(m) {
		t.Fatal("PostLocal to a non-worker actor should return false")
	}

	select {
	case <-handler.got:
		t.Fatal("message must not reach a non-worker actor")
	default:
	}

	release()
}

func TestCallWaitUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	code := s.CallWait("callwait_test.driver", "callwait_test.missing", "ping", nil, nil)
	if code != ccode.ActorInvokeRemoteError {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.ActorInvokeRemoteError)
	}
}
