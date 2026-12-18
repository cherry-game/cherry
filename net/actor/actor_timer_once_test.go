package cherryActor

import (
	ccode "github.com/cherry-game/cherry/code"
	"testing"
	"time"
)

type onceCleanupHandler struct {
	Base
	id     uint64
	result chan bool
}

func (*onceCleanupHandler) AliasID() string { return "once_cleanup" }

func (p *onceCleanupHandler) OnInit() {
	var id uint64
	h := p.Timer().AddOnce(20*time.Millisecond, func() {
		_, found := p.Actor.timer.timerInvokeMap[id]
		p.result <- !found && len(p.Actor.timer.timerInvokeMap) == 0
	})
	id = h.ID()
	p.id = id
}

// A one-shot timer entry must be removed from timerInvokeMap after it fires.
func TestTimerOneShotAutoCleanup(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &onceCleanupHandler{result: make(chan bool, 1)}
	if _, errCode := s.CreateActor("once_cleanup", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case cleaned := <-h.result:
		if !cleaned {
			t.Fatal("one-shot timer entry remained in timerInvokeMap after firing")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("one-shot timer did not fire")
	}

	actor, found := s.GetActor("once_cleanup")
	if !found {
		t.Fatal("actor not found")
	}
	if _, found := actor.timer.timerInvokeMap[h.id]; found {
		t.Fatal("one-shot timer entry remained in timerInvokeMap")
	}
}

type oncePanicHandler struct {
	Base
	id    uint64
	fired chan struct{}
}

func (*oncePanicHandler) AliasID() string { return "once_panic" }

func (p *oncePanicHandler) OnInit() {
	var id uint64
	h := p.Timer().AddOnce(20*time.Millisecond, func() {
		p.id = id
		close(p.fired)
		panic("one-shot timer panic")
	})
	id = h.ID()
}

// A panicking one-shot callback must still have its entry removed by invoke.
func TestTimerOneShotPanicAutoCleanup(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &oncePanicHandler{fired: make(chan struct{})}
	if _, errCode := s.CreateActor("once_panic", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case <-h.fired:
	case <-time.After(5 * time.Second):
		t.Fatal("panicking one-shot timer did not fire")
	}

	actor, found := s.GetActor("once_panic")
	if !found {
		t.Fatal("actor not found")
	}
	if _, found := actor.timer.timerInvokeMap[h.id]; found {
		t.Fatal("one-shot timer entry remained in timerInvokeMap after panic")
	}
}

type recurringResult struct {
	retained bool
	removed  bool
}

type recurringRetainHandler struct {
	Base
	id     uint64
	fires  int
	result chan recurringResult
}

func (*recurringRetainHandler) AliasID() string { return "recurring_retain" }

func (p *recurringRetainHandler) OnInit() {
	var id uint64
	h := p.Timer().Add(20*time.Millisecond, func() {
		p.fires++
		if p.fires < 2 {
			return
		}

		_, retained := p.Actor.timer.timerInvokeMap[id]
		p.Timer().Remove(id)
		_, stillExists := p.Actor.timer.timerInvokeMap[id]
		p.result <- recurringResult{retained: retained, removed: !stillExists}
	})
	id = h.ID()
	p.id = id
}

// A recurring timer entry must stay in timerInvokeMap after firing and be
// removed only by Remove.
func TestTimerRecurringRetainedUntilRemove(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &recurringRetainHandler{result: make(chan recurringResult, 1)}
	if _, errCode := s.CreateActor("recurring_retain", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case res := <-h.result:
		if !res.retained {
			t.Fatal("recurring timer entry missing from timerInvokeMap before Remove")
		}
		if !res.removed {
			t.Fatal("recurring timer entry remained in timerInvokeMap after Remove")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recurring timer did not fire twice")
	}

	actor, found := s.GetActor("recurring_retain")
	if !found {
		t.Fatal("actor not found")
	}
	if _, found := actor.timer.timerInvokeMap[h.id]; found {
		t.Fatal("recurring timer entry remained in timerInvokeMap")
	}
}
