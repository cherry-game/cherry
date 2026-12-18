package cherryActor

import (
	"testing"

	ccode "github.com/cherry-game/cherry/code"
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
		if code := s.PostLocal(localMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("PostLocal with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "ping"
		if code := s.PostRemote(remoteMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("PostRemote with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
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

	ia, errCode := s.CreateActor("invalid_target_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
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
		if code := actor.PostLocal(localMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("Actor.PostLocal with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "remote_ping"
		if code := actor.PostRemote(remoteMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("Actor.PostRemote with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}
	}

	// The Actor loop must still be alive and process valid messages.
	validLocal := cfacade.GetMessage()
	validLocal.Source = "callwait_test.driver"
	validLocal.Target = "callwait_test.invalid_target_test"
	validLocal.FuncName = "local_ping"
	validLocal.Args = []byte(`""`)
	validLocal.Session = &cproto.Session{}
	if code := actor.PostLocal(validLocal); ccode.IsFail(code) {
		t.Fatalf("Actor.PostLocal with valid target code = %d, want OK", code)
	}

	validRemote := cfacade.GetMessage()
	validRemote.Source = "callwait_test.driver"
	validRemote.Target = "callwait_test.invalid_target_test"
	validRemote.FuncName = "remote_ping"
	if code := actor.PostRemote(validRemote); ccode.IsFail(code) {
		t.Fatalf("Actor.PostRemote with valid target code = %d, want OK", code)
	}

	waitClosed(t, handler.gotLocal, "local handler")
	waitClosed(t, handler.gotRemote, "remote handler")
}
