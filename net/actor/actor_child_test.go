package cherryActor

import (
	ccode "github.com/cherry-game/cherry/code"
	"sync"
	"testing"
	"time"
)

type childParentTestHandler struct {
	Base
}

func (*childParentTestHandler) AliasID() string { return "child_parent_test" }

type childRemoveTestHandler struct {
	Base
	started chan struct{}
	stopped chan struct{}
	once    sync.Once
}

func (*childRemoveTestHandler) AliasID() string { return "child_remove_test" }

func newChildRemoveTestHandler() *childRemoveTestHandler {
	return &childRemoveTestHandler{
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}
}

func (p *childRemoveTestHandler) OnInit() {
	close(p.started)
}

func (p *childRemoveTestHandler) OnStop() {
	p.once.Do(func() { close(p.stopped) })
}

func waitActorWorkerState(t *testing.T, actor *Actor) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for actor.State() != WorkerState {
		if time.Now().After(deadline) {
			t.Fatalf("actor %s state = %d, want WorkerState", actor.PathString(), actor.State())
		}
		time.Sleep(time.Millisecond)
	}
}

// Remove must stop the child Actor and unblock System.Stop, which otherwise
// waits forever on the orphan child's wait group.
func TestRemoveStopsChildAndSystemStopReturns(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})

	stopSystem := func() {
		done := make(chan struct{})
		go func() {
			s.Stop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("System.Stop did not return")
		}
	}
	defer stopSystem()

	parentIA, errCode := s.CreateActor("parent_remove", &childParentTestHandler{})
	if ccode.IsFail(errCode) {
		t.Fatalf("create parent: errCode = %d", errCode)
	}
	parent := parentIA.(*Actor)

	childHandler := newChildRemoveTestHandler()
	childIA, errCode := parent.Child().Create("child", childHandler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create child: errCode = %d", errCode)
	}
	child := childIA.(*Actor)

	<-childHandler.started
	waitActorWorkerState(t, child)
	if _, ok := parent.Child().Get("child"); !ok {
		t.Fatal("child should exist before Remove")
	}

	parent.Child().Remove("child")

	waitClosed(t, childHandler.stopped, "child OnStop after Remove")
	if child.State() != StopState {
		t.Fatalf("child state = %d, want StopState", child.State())
	}
	if _, ok := parent.Child().Get("child"); ok {
		t.Fatal("child should be removed from parent map after Remove")
	}

	parent.Exit()
	stopSystem()
}

// Evicting a stale child instance must not delete a newer child that was
// created later with the same childID.
func TestRemoveIsInstanceSafe(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer func() {
		done := make(chan struct{})
		go func() {
			s.Stop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("System.Stop did not return")
		}
	}()

	parentIA, errCode := s.CreateActor("parent_instance", &childParentTestHandler{})
	if ccode.IsFail(errCode) {
		t.Fatalf("create parent: errCode = %d", errCode)
	}
	parent := parentIA.(*Actor)

	oldHandler := newChildRemoveTestHandler()
	oldIA, errCode := parent.Child().Create("child", oldHandler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create old child: errCode = %d", errCode)
	}
	oldActor := oldIA.(*Actor)

	<-oldHandler.started
	waitActorWorkerState(t, oldActor)

	// Detach the old mapping without stopping it, then create a new child
	// under the same childID.
	parent.child.remove("child", oldActor)
	if _, ok := parent.Child().Get("child"); ok {
		t.Fatal("old child should be detached after remove")
	}

	newHandler := newChildRemoveTestHandler()
	newIA, errCode := parent.Child().Create("child", newHandler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create new child: errCode = %d", errCode)
	}
	newActor := newIA.(*Actor)
	if newActor == oldActor {
		t.Fatal("recreated child must be a new actor instance")
	}

	<-newHandler.started
	waitActorWorkerState(t, newActor)

	// Removing the stale instance must not touch the new mapping.
	parent.child.remove("child", oldActor)
	if got, ok := parent.child.GetActor("child"); !ok || got != newActor {
		t.Fatalf("child mapping was clobbered by stale remove: ok=%v got=%v", ok, got)
	}

	// When the old actor stops on its own, its onStop must not remove the
	// new mapping either.
	oldActor.Exit()
	waitClosed(t, oldHandler.stopped, "old child OnStop")
	if got, ok := parent.child.GetActor("child"); !ok || got != newActor {
		t.Fatalf("child mapping was clobbered by old child onStop: ok=%v got=%v", ok, got)
	}

	select {
	case <-newHandler.stopped:
		t.Fatal("new child must still be running")
	default:
	}
	if newActor.State() != WorkerState {
		t.Fatalf("new child state = %d, want WorkerState", newActor.State())
	}
}
