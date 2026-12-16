package cherryActor

import (
	"testing"
	"time"

	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
)

type scheduleTestHandler struct {
	Base
	fired     chan struct{}
	nilHandle chan struct{}
}

func (*scheduleTestHandler) AliasID() string { return "schedule_test" }

func (p *scheduleTestHandler) OnInit() {
	h := p.Timer().AddSchedule(&ctimeWheel.EverySchedule{Interval: 10 * time.Millisecond}, func() {
		select {
		case p.fired <- struct{}{}:
		default:
		}
	})
	if h == nil {
		close(p.nilHandle)
	}
}

// AddSchedule must assign the handle before the wheel driver can invoke the
// callback, and the scheduled timer must fire through the actor queue.
func TestAddScheduleFires(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &scheduleTestHandler{
		fired:     make(chan struct{}, 1),
		nilHandle: make(chan struct{}),
	}

	if _, err := s.CreateActor("schedule_test", h); err != nil {
		t.Fatalf("create actor: %v", err)
	}

	select {
	case <-h.fired:
	case <-h.nilHandle:
		t.Fatal("AddSchedule returned nil")
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled timer did not fire")
	}
}
