package cherryActor

import (
	ccode "github.com/cherry-game/cherry/code"
	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
	cfacade "github.com/cherry-game/cherry/facade"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	s := strings.TrimPrefix(string(buf[:n]), "goroutine ")
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	id, _ := strconv.ParseUint(fields[0], 10, 64)
	return id
}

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

	if _, errCode := s.CreateActor("schedule_test", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case <-h.fired:
	case <-h.nilHandle:
		t.Fatal("AddSchedule returned nil")
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled timer did not fire")
	}
}

type hideWheelTimerHandler struct {
	Base
	isWheelTimer chan bool
}

func (*hideWheelTimerHandler) AliasID() string { return "hide_wheel_timer" }

func (p *hideWheelTimerHandler) OnInit() {
	h := p.Timer().AddOnce(time.Second, func() {})
	_, isWheel := h.(*ctimeWheel.Timer)
	p.isWheelTimer <- isWheel
}

// ITimerHandle must not expose the raw *ctimeWheel.Timer implementation.
func TestTimerHandleHidesTimeWheelTimer(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &hideWheelTimerHandler{isWheelTimer: make(chan bool, 1)}
	if _, errCode := s.CreateActor("hide_wheel_timer", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case isWheel := <-h.isWheelTimer:
		if isWheel {
			t.Fatal("ITimerHandle exposes *ctimeWheel.Timer")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnInit did not finish")
	}
}

type nextFuncGoroutineHandler struct {
	Base
	actorGID uint64
	nextGID  chan uint64
}

func (*nextFuncGoroutineHandler) AliasID() string { return "next_func_goroutine" }

func (p *nextFuncGoroutineHandler) OnInit() {
	p.actorGID = currentGoroutineID()
	done := false
	var h ITimerHandle
	h = p.Timer().Add(20*time.Millisecond, func() {
		if done {
			return
		}
		done = true
		h.SetNext(func() time.Duration {
			p.nextGID <- currentGoroutineID()
			return 0
		})
	})
}

// SetNext's callback must run on the owning Actor goroutine, not on the time
// wheel driver goroutine.
func TestTimerNextFuncRunsOnActorGoroutine(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &nextFuncGoroutineHandler{nextGID: make(chan uint64, 1)}
	if _, errCode := s.CreateActor("next_func_goroutine", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case gid := <-h.nextGID:
		if gid != h.actorGID {
			t.Fatalf("nextFunc ran on goroutine %d, want actor goroutine %d", gid, h.actorGID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nextFunc did not run")
	}
}

type gidSchedule struct {
	actorGID uint64
	gids     chan uint64
	calls    atomic.Int32
}

func (p *gidSchedule) Next(prev time.Time) time.Time {
	p.gids <- currentGoroutineID()
	if p.calls.Add(1) == 1 {
		return prev.Add(20 * time.Millisecond)
	}
	return time.Time{}
}

type scheduleGoroutineHandler struct {
	Base
	actorGID   uint64
	schedule   *gidSchedule
	firstRunAt chan struct{}
}

func (*scheduleGoroutineHandler) AliasID() string { return "schedule_goroutine" }

func (p *scheduleGoroutineHandler) OnInit() {
	p.actorGID = currentGoroutineID()
	p.schedule = &gidSchedule{gids: make(chan uint64, 4)}
	p.Timer().AddSchedule(p.schedule, func() {
		close(p.firstRunAt)
	})
}

// ITimerSchedule.Next must run on the owning Actor goroutine for both the
// initial computation and every reschedule.
func TestTimerScheduleNextRunsOnActorGoroutine(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &scheduleGoroutineHandler{firstRunAt: make(chan struct{})}
	if _, errCode := s.CreateActor("schedule_goroutine", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	waitClosed(t, h.firstRunAt, "scheduled timer fire")

	// Drain initial + reschedule calls until two goroutine ids are observed.
	for i := 0; i < 2; i++ {
		select {
		case gid := <-h.schedule.gids:
			if gid != h.actorGID {
				t.Fatalf("schedule.Next call %d ran on goroutine %d, want actor goroutine %d", i, gid, h.actorGID)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("did not observe schedule.Next call %d", i)
		}
	}
}

type restartOnceHandler struct {
	Base
	fires chan struct{}
	count atomic.Int32
}

func (*restartOnceHandler) AliasID() string { return "restart_once" }

func (p *restartOnceHandler) OnInit() {
	var h ITimerHandle
	h = p.Timer().AddOnce(20*time.Millisecond, func() {
		p.fires <- struct{}{}
		if p.count.Add(1) == 1 {
			h.Start()
		}
	})
}

// A one-shot timer must be restartable after it fires; its entry must not be
// permanently lost by the automatic one-shot cleanup.
func TestTimerOneShotRestartAfterFire(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &restartOnceHandler{fires: make(chan struct{}, 2)}
	if _, errCode := s.CreateActor("restart_once", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	for i := 0; i < 2; i++ {
		waitClosed(t, h.fires, "one-shot timer fire")
	}
}

type stopDetachHandler struct {
	Base
	stopped chan bool
}

func (*stopDetachHandler) AliasID() string { return "stop_detach" }

func (p *stopDetachHandler) OnInit() {
	h := p.Timer().AddOnce(time.Second, func() {})
	id := h.ID()
	h.Stop()
	_, found := p.Actor.timer.timerInvokeMap[id]
	p.stopped <- !found && !h.IsRunning()
}

// Stop must synchronously detach the timer entry and stop reporting running.
func TestTimerStopDetachesEntry(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &stopDetachHandler{stopped: make(chan bool, 1)}
	if _, errCode := s.CreateActor("stop_detach", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case ok := <-h.stopped:
		if !ok {
			t.Fatal("Stop did not detach timer entry or IsRunning stayed true")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnInit did not finish")
	}
}

type setNextStopHandler struct {
	Base
	fires atomic.Int32
}

func (*setNextStopHandler) AliasID() string { return "set_next_stop" }

func (p *setNextStopHandler) OnInit() {
	var h ITimerHandle
	h = p.Timer().Add(15*time.Millisecond, func() {
		if p.fires.Add(1) == 1 {
			h.SetNext(func() time.Duration { return 0 })
		}
	})
}

// SetNext invoked from the callback applies immediately to the next delay
// calculation; returning 0 stops the timer without another fire.
func TestTimerSetNextStopsImmediatelyAfterCallback(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &setNextStopHandler{}
	if _, errCode := s.CreateActor("set_next_stop", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	time.Sleep(150 * time.Millisecond)
	if got := h.fires.Load(); got != 1 {
		t.Fatalf("timer fired %d times, want 1 (nextFunc returning 0 should stop)", got)
	}
}

type emptySchedule struct{}

func (*emptySchedule) Next(time.Time) time.Time { return time.Time{} }

type noNextScheduleHandler struct {
	Base
	isNil chan bool
}

func (*noNextScheduleHandler) AliasID() string { return "no_next_schedule" }

func (p *noNextScheduleHandler) OnInit() {
	h := p.Timer().AddSchedule(&emptySchedule{}, func() {})
	p.isNil <- h == nil
}

// AddSchedule must return nil when the schedule reports no next time.
func TestAddScheduleReturnsNilWhenNoNext(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &noNextScheduleHandler{isNil: make(chan bool, 1)}
	if _, errCode := s.CreateActor("no_next_schedule", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case isNil := <-h.isNil:
		if !isNil {
			t.Fatal("AddSchedule did not return nil when schedule has no next time")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnInit did not finish")
	}
}

type countingSchedule struct {
	interval time.Duration
	calls    atomic.Int32
}

func (p *countingSchedule) Next(prev time.Time) time.Time {
	if p.calls.Add(1) == 1 {
		return prev.Add(p.interval)
	}
	return time.Time{}
}

type countingScheduleHandler struct {
	Base
	schedule *countingSchedule
	seen     chan int32
}

func (*countingScheduleHandler) AliasID() string { return "counting_schedule" }

func (p *countingScheduleHandler) OnInit() {
	p.schedule = &countingSchedule{interval: 20 * time.Millisecond}
	p.Timer().AddSchedule(p.schedule, func() {
		p.seen <- p.schedule.calls.Load()
	})
}

// AddSchedule computes the first expiry once; handleStart must consume that
// precomputed value instead of calling Next a second time.
func TestScheduleInitialNextComputedOnce(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &countingScheduleHandler{seen: make(chan int32, 1)}
	if _, errCode := s.CreateActor("counting_schedule", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case calls := <-h.seen:
		if calls != 1 {
			t.Fatalf("schedule.Next called %d times before first callback, want 1", calls)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scheduled timer did not fire")
	}
}

type scheduleSetNextHandler struct {
	Base
	result chan bool
}

func (*scheduleSetNextHandler) AliasID() string { return "schedule_set_next" }

func (p *scheduleSetNextHandler) OnInit() {
	h := p.Timer().AddSchedule(&ctimeWheel.EverySchedule{Interval: time.Hour}, func() {})
	var nextCalled atomic.Int32
	h.SetNext(func() time.Duration {
		nextCalled.Add(1)
		return time.Millisecond
	})
	entry, ok := h.(*actorTimerHandle)
	p.result <- ok && entry.entry.nextFn == nil && nextCalled.Load() == 0
}

// SetNext on a schedule-driven timer must be ignored.
func TestSetNextIgnoredOnScheduleTimer(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &scheduleSetNextHandler{result: make(chan bool, 1)}
	if _, errCode := s.CreateActor("schedule_set_next", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case ignored := <-h.result:
		if !ignored {
			t.Fatal("SetNext was not ignored for schedule-driven timer")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnInit did not finish")
	}
}

type onceRemoveHandler struct {
	Base
	count  atomic.Int32
	fired  chan struct{}
	handle ITimerHandle
}

func (*onceRemoveHandler) AliasID() string { return "once_remove" }

func (p *onceRemoveHandler) OnInit() {
	var h ITimerHandle
	h = p.Timer().AddOnce(20*time.Millisecond, func() {
		p.count.Add(1)
		p.Timer().Remove(h.ID())
		h.Start()
		p.fired <- struct{}{}
	})
	p.handle = h
}

// Remove called from a one-shot callback must still invalidate its handle, so
// a subsequent Start cannot revive it.
func TestTimerOneShotRemoveInCallbackInvalidatesHandle(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &onceRemoveHandler{fired: make(chan struct{}, 2)}
	if _, errCode := s.CreateActor("once_remove", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case <-h.fired:
	case <-time.After(5 * time.Second):
		t.Fatal("one-shot timer did not fire")
	}

	time.Sleep(100 * time.Millisecond)
	if got := h.count.Load(); got != 1 {
		t.Fatalf("one-shot callback fired %d times after Remove, want 1", got)
	}
	if h.handle.IsRunning() {
		t.Fatal("handle reports running after Remove in callback")
	}
	if !h.handle.(*actorTimerHandle).entry.removed {
		t.Fatal("Remove in callback did not permanently invalidate the handle")
	}
}

type onceWheelIDHandler struct {
	Base
	wheelID chan uint64
}

func (*onceWheelIDHandler) AliasID() string { return "once_wheel_id" }

func (p *onceWheelIDHandler) OnInit() {
	var h ITimerHandle
	h = p.Timer().AddOnce(20*time.Millisecond, func() {
		p.wheelID <- h.(*actorTimerHandle).entry.wheelID
	})
}

// The completed one-shot wheel timer id must be cleared before the callback
// runs so finishEntry does not cancel an already finished wheel timer.
func TestTimerWheelIDClearedAfterOnceFire(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	defer s.Stop()

	h := &onceWheelIDHandler{wheelID: make(chan uint64, 1)}
	if _, errCode := s.CreateActor("once_wheel_id", h); ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	select {
	case id := <-h.wheelID:
		if id != 0 {
			t.Fatalf("wheelID = %d inside one-shot callback, want 0", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("one-shot timer did not fire")
	}
}

// A timer created before the System started its time wheel must resolve the
// wheel lazily once it becomes available.
func TestTimerResolvesTimeWheelLazily(t *testing.T) {
	sys := &System{}
	actor := &Actor{
		system: sys,
		path:   &cfacade.ActorPath{NodeID: "node", ActorID: "lazy_wheel"},
	}
	tim := newTimer(actor)

	fired := make(chan struct{}, 2)
	h := tim.Add(20*time.Millisecond, func() {
		fired <- struct{}{}
	})
	if h == nil {
		t.Fatal("Add returned nil")
	}

	// Without a wheel the start must fail fast instead of leaving the timer
	// active forever.
	tim.processMessage()
	if h.IsRunning() {
		t.Fatal("timer still running without a time wheel")
	}

	tw := ctimeWheel.NewTimeWheel(ctimeWheel.DefaultTick)
	tw.Start()
	defer tw.Stop()
	sys.timeWheel = tw

	h.Start()
	deadline := time.Now().Add(2 * time.Second)
	for {
		tim.processMessage()
		select {
		case <-fired:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timer did not fire after the time wheel became available")
		}
		time.Sleep(time.Millisecond)
	}
}
