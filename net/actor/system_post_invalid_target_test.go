package cherryActor

import (
	"testing"

	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
	cserializer "github.com/cherry-game/cherry/net/serializer"
)

var invalidTargetPaths = []string{"", "invalid", "a.b.c.d"}

// System.PostLocal/PostRemote must reject messages with an invalid TargetPath
// before resolving the Actor, returning false without panicking.
func TestPostInvalidTargetRejected(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	for _, target := range invalidTargetPaths {
		localMsg := cfacade.GetMessage()
		localMsg.Source = "callwait_test.driver"
		localMsg.Target = target
		localMsg.FuncName = "ping"
		if s.PostLocal(localMsg) {
			t.Fatalf("PostLocal with invalid target %q should return false", target)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "ping"
		if s.PostRemote(remoteMsg) {
			t.Fatalf("PostRemote with invalid target %q should return false", target)
		}
	}
}

type invalidTargetTestHandler struct {
	Base
	ready     chan struct{}
	gotLocal  chan struct{}
	gotRemote chan struct{}
}

func (*invalidTargetTestHandler) AliasID() string { return "invalid_target_test" }

func (p *invalidTargetTestHandler) OnInit() {
	p.Local().Register("local_ping", p.localPing)
	p.Remote().Register("remote_ping", p.remotePing)
	close(p.ready)
}

func (p *invalidTargetTestHandler) localPing(_ *cproto.Session, _ *string) {
	close(p.gotLocal)
}

func (p *invalidTargetTestHandler) remotePing() {
	close(p.gotRemote)
}

// Actor.PostLocal/PostRemote must reject invalid TargetPath messages before
// pushing them into a mailbox, so the Actor loop never panics on a nil
// TargetPath and keeps processing valid messages afterwards.
func TestActorPostInvalidTargetRejectedLoopSurvives(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{serializer: cserializer.NewJSON()})
	defer s.Stop()

	handler := &invalidTargetTestHandler{
		ready:     make(chan struct{}),
		gotLocal:  make(chan struct{}),
		gotRemote: make(chan struct{}),
	}

	ia, err := s.CreateActor("invalid_target_test", handler)
	if err != nil {
		t.Fatalf("create actor: %v", err)
	}
	actor := ia.(*Actor)

	waitClosed(t, handler.ready, "actor OnInit")

	for _, target := range invalidTargetPaths {
		localMsg := cfacade.GetMessage()
		localMsg.Source = "callwait_test.driver"
		localMsg.Target = target
		localMsg.FuncName = "local_ping"
		localMsg.Args = []byte(`""`)
		localMsg.Session = &cproto.Session{}
		if actor.PostLocal(localMsg) {
			t.Fatalf("Actor.PostLocal with invalid target %q should return false", target)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "remote_ping"
		if actor.PostRemote(remoteMsg) {
			t.Fatalf("Actor.PostRemote with invalid target %q should return false", target)
		}
	}

	// The Actor loop must still be alive and process valid messages.
	validLocal := cfacade.GetMessage()
	validLocal.Source = "callwait_test.driver"
	validLocal.Target = "callwait_test.invalid_target_test"
	validLocal.FuncName = "local_ping"
	validLocal.Args = []byte(`""`)
	validLocal.Session = &cproto.Session{}
	if !actor.PostLocal(validLocal) {
		t.Fatal("Actor.PostLocal with valid target should return true")
	}

	validRemote := cfacade.GetMessage()
	validRemote.Source = "callwait_test.driver"
	validRemote.Target = "callwait_test.invalid_target_test"
	validRemote.FuncName = "remote_ping"
	if !actor.PostRemote(validRemote) {
		t.Fatal("Actor.PostRemote with valid target should return true")
	}

	waitClosed(t, handler.gotLocal, "local handler")
	waitClosed(t, handler.gotRemote, "remote handler")
}
