package cherryActor

import (
	"sync/atomic"
	"time"

	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
	cutils "github.com/cherry-game/cherry/extend/utils"
	clog "github.com/cherry-game/cherry/logger"
)

type (
	// timerEntry is owned by the owning Actor goroutine. The only field it
	// shares with the time wheel is the captured seq value in the wheel
	// callback closure; the closure never reads timerEntry state.
	timerEntry struct {
		id       uint64
		fn       func()
		once     bool
		interval time.Duration
		schedule ITimerSchedule

		nextFn    func() time.Duration
		firstNext time.Time // precomputed first expiry from AddSchedule, consumed by handleStart
		seq       uint64    // scheduling generation, fencing stale wheel events
		running   bool
		removed   bool
		periodic  bool   // current wheel timer is periodic (auto-rescheduled by wheel)
		wheelID   uint64 // current wheel timer id (0 when none)
	}

	timerEvent struct {
		entry *timerEntry
		seq   uint64
	}

	timerCommand struct {
		timerEvent
	}

	actorTimer struct {
		queue
		thisActor      *Actor
		wheel          *ctimeWheel.TimeWheel
		timerInvokeMap map[uint64]*timerEntry // active timers: id -> entry
		invokingOnce   *timerEntry            // one-shot entry whose callback is running (already detached)
		stopped        bool
	}

	actorTimerHandle struct {
		owner *actorTimer
		entry *timerEntry
	}
)

var actorTimerIDGen atomic.Uint64

func nextActorTimerID() uint64 {
	return actorTimerIDGen.Add(1)
}

func newTimer(thisActor *Actor) actorTimer {
	var wheel *ctimeWheel.TimeWheel
	if thisActor != nil && thisActor.system != nil {
		wheel = thisActor.system.timeWheel
	}

	return actorTimer{
		queue:          newQueue(),
		thisActor:      thisActor,
		wheel:          wheel,
		timerInvokeMap: make(map[uint64]*timerEntry),
	}
}

func (p *actorTimer) onStop() {
	p.stopped = true
	for id, e := range p.timerInvokeMap {
		delete(p.timerInvokeMap, id)
		p.invalidate(e)
	}
	p.thisActor = nil
}

func (p *actorTimer) New(delay time.Duration, fn func()) ITimerHandle {
	return p.newTimerHandle(delay, fn, false)
}

func (p *actorTimer) NewOnce(delay time.Duration, fn func()) ITimerHandle {
	return p.newTimerHandle(delay, fn, true)
}

func (p *actorTimer) Add(delay time.Duration, fn func()) ITimerHandle {
	t := p.newTimerHandle(delay, fn, false)
	if t == nil {
		return nil
	}
	t.Start()
	return t
}

func (p *actorTimer) AddOnce(delay time.Duration, fn func()) ITimerHandle {
	t := p.newTimerHandle(delay, fn, true)
	if t == nil {
		return nil
	}
	t.Start()
	return t
}

func (p *actorTimer) AddFixedHour(hour, minute, second int, fn func()) ITimerHandle {
	schedule := &ctimeWheel.FixedDateSchedule{
		Hour:   hour,
		Minute: minute,
		Second: second,
	}

	return p.AddSchedule(schedule, fn)
}

func (p *actorTimer) AddFixedMinute(minute, second int, fn func()) ITimerHandle {
	return p.AddFixedHour(-1, minute, second, fn)
}

func (p *actorTimer) AddSchedule(s ITimerSchedule, fn func()) ITimerHandle {
	if s == nil || fn == nil {
		return nil
	}

	e := &timerEntry{
		id:       nextActorTimerID(),
		fn:       fn,
		schedule: s,
	}

	// Compute the first expiry synchronously (on the owning Actor goroutine) so
	// a schedule with no next time fails with a nil handle as before, and so the
	// initial Next call is not repeated by handleStart.
	next, ok := p.scheduleNext(e, time.Now())
	if !ok || next.IsZero() {
		clog.Warnf("Add schedule fail. ITimerSchedule = %+v, timerID = %d", s, e.id)
		return nil
	}
	e.firstNext = next

	h := &actorTimerHandle{owner: p, entry: e}
	p.startEntry(e)
	return h
}

func (p *actorTimer) Remove(id uint64) {
	e, found := p.timerInvokeMap[id]
	if !found {
		// A one-shot entry is detached before its callback runs; allow the
		// callback to Remove its own handle and keep it permanently invalid.
		if p.invokingOnce == nil || p.invokingOnce.id != id {
			return
		}
		e = p.invokingOnce
	}
	p.detach(e)
	p.invalidate(e)
}

func (p *actorTimer) RemoveAll() {
	for id, e := range p.timerInvokeMap {
		delete(p.timerInvokeMap, id)
		p.invalidate(e)
	}
	if p.invokingOnce != nil {
		p.invalidate(p.invokingOnce)
	}
}

// invalidate stops e and makes its handle permanently unusable.
func (p *actorTimer) invalidate(e *timerEntry) {
	e.removed = true
	e.running = false
	e.seq++
	p.cancelWheel(e)
}

// newTimerHandle validates the parameters and builds a timer handle bound to
// the actor without starting it: the business callback is owned by the actor
// goroutine, while the time wheel only delivers expiry events.
func (p *actorTimer) newTimerHandle(delay time.Duration, fn func(), once bool) ITimerHandle {
	if delay < ctimeWheel.DefaultTick || fn == nil {
		clog.Warnf("Parameter error. delay = %+v", delay)
		return nil
	}

	e := &timerEntry{
		id:       nextActorTimerID(),
		fn:       fn,
		once:     once,
		interval: delay,
	}
	return &actorTimerHandle{owner: p, entry: e}
}

func (p *actorTimer) stale(e *timerEntry, seq uint64) bool {
	return e.removed || !e.running || p.stopped || e.seq != seq
}

// timeWheel resolves the wheel lazily so a timer created before the System
// started its wheel can still be scheduled once the wheel exists.
func (p *actorTimer) timeWheel() *ctimeWheel.TimeWheel {
	if p.wheel == nil && p.thisActor != nil && p.thisActor.system != nil {
		p.wheel = p.thisActor.system.timeWheel
	}
	return p.wheel
}

func (p *actorTimer) cancelWheel(e *timerEntry) {
	if e.wheelID == 0 {
		return
	}
	if tw := p.timeWheel(); tw != nil {
		tw.RemoveTimer(e.wheelID)
	}
	e.wheelID = 0
}

func (p *actorTimer) scheduleWheel(e *timerEntry, delay time.Duration, once bool, seq uint64) bool {
	if p.stale(e, seq) {
		return false
	}

	tw := p.timeWheel()
	if tw == nil {
		clog.Warnf("Time wheel is nil. [path = %s, timerID = %d]", p.actorPath(), e.id)
		p.finishEntry(e, seq)
		return false
	}

	wh := tw.NewTimer(delay, func() {
		p.queue.Push(timerEvent{entry: e, seq: seq})
	}, once)
	wh.Start()
	e.wheelID = wh.ID()

	if p.stale(e, seq) {
		tw.RemoveTimer(wh.ID())
		e.wheelID = 0
		return false
	}
	return true
}

func (p *actorTimer) detach(e *timerEntry) {
	if p.timerInvokeMap[e.id] == e {
		delete(p.timerInvokeMap, e.id)
	}
}

func (p *actorTimer) isActive(e *timerEntry) bool {
	return p.timerInvokeMap[e.id] == e
}

// finishEntry stops e, removes it from the active map and invalidates its
// current scheduling seq. It only succeeds if e is still at expectedSeq.
func (p *actorTimer) finishEntry(e *timerEntry, expectedSeq uint64) bool {
	if p.stale(e, expectedSeq) {
		return false
	}
	e.seq++
	e.running = false
	p.detach(e)
	p.cancelWheel(e)
	return true
}

// reserveNextSeq advances the scheduling seq if e is still at expectedSeq.
func (p *actorTimer) reserveNextSeq(e *timerEntry, expectedSeq uint64) (uint64, bool) {
	if p.stale(e, expectedSeq) {
		return 0, false
	}
	e.seq = expectedSeq + 1
	return e.seq, true
}

func (p *actorTimer) startEntry(e *timerEntry) {
	if p.stopped || e.removed {
		return
	}
	e.seq++
	e.running = true
	p.timerInvokeMap[e.id] = e
	p.queue.Push(timerCommand{timerEvent{entry: e, seq: e.seq}})
}

func (p *actorTimer) stopEntry(e *timerEntry) {
	if p.stopped {
		return
	}
	e.firstNext = time.Time{} // a later Start recomputes the schedule
	e.seq++
	e.running = false
	p.detach(e)
	p.cancelWheel(e)
}

func (p *actorTimer) setNext(e *timerEntry, fn func() time.Duration) {
	if e.schedule != nil {
		clog.Warnf("SetNext ignored: schedule-driven timer. [path = %s, timerID = %d]",
			p.actorPath(),
			e.id,
		)
		return
	}
	e.nextFn = fn
}

// processMessage handles one queued timer event or timer command. It runs on
// the owning Actor goroutine.
func (p *actorTimer) processMessage() {
	v := p.queue.Pop()
	if v == nil {
		return
	}

	switch msg := v.(type) {
	case timerEvent:
		p.invoke(msg)
	case timerCommand:
		p.handleStart(msg.timerEvent)
	default:
		clog.Warnf("Convert to Timer message fail. v = %+v", v)
	}
}

func (p *actorTimer) handleStart(ev timerEvent) {
	e := ev.entry
	if e == nil || p.stale(e, ev.seq) || !p.isActive(e) {
		return
	}

	p.cancelWheel(e)

	switch {
	case e.once:
		delay := e.interval
		if e.nextFn != nil {
			delay = p.callNextFn(e, e.nextFn)
			if delay <= 0 {
				p.finishEntry(e, ev.seq)
				return
			}
		}
		e.periodic = false
		p.scheduleWheel(e, delay, true, ev.seq)

	case e.schedule != nil:
		next := e.firstNext
		e.firstNext = time.Time{}
		if next.IsZero() {
			var ok bool
			next, ok = p.scheduleNext(e, time.Now())
			if !ok || next.IsZero() {
				clog.Warnf("Add schedule fail. ITimerSchedule = %+v, timerID = %d", e.schedule, e.id)
				p.finishEntry(e, ev.seq)
				return
			}
		}
		e.periodic = false
		p.scheduleWheel(e, time.Until(next), true, ev.seq)

	case e.nextFn != nil:
		// First fire keeps the original interval; nextFn applies afterwards.
		e.periodic = false
		p.scheduleWheel(e, e.interval, true, ev.seq)

	default:
		e.periodic = true
		p.scheduleWheel(e, e.interval, false, ev.seq)
	}
}

// invoke runs the business callback registered for the timer on the actor
// goroutine, then computes/reschedules the next fire on the same goroutine.
func (p *actorTimer) invoke(ev timerEvent) {
	e := ev.entry
	if e == nil || p.stale(e, ev.seq) || !p.isActive(e) {
		return
	}

	if !e.periodic {
		// The one-shot wheel timer that delivered this event has completed, so
		// its id must not be cancelled again on finish/reschedule.
		e.wheelID = 0
	}

	if e.once {
		// Remove the one-shot entry before calling fn so a panic cannot leave
		// it behind in the active map.
		p.detach(e)
		p.invokingOnce = e
		p.safeCall(e)
		p.invokingOnce = nil
		// A callback may call Start/Stop/Remove; finishEntry only succeeds
		// when no control operation changed the scheduling seq.
		p.finishEntry(e, ev.seq)
		return
	}

	p.safeCall(e)

	if p.stale(e, ev.seq) {
		return
	}

	var (
		delay    time.Duration
		once     bool
		periodic bool
	)

	switch {
	case e.schedule != nil:
		next, ok := p.scheduleNext(e, time.Now())
		if !ok || next.IsZero() {
			p.finishEntry(e, ev.seq)
			return
		}
		delay = time.Until(next)
		once = true

	case e.nextFn != nil:
		delay = p.callNextFn(e, e.nextFn)
		if delay <= 0 {
			p.finishEntry(e, ev.seq)
			return
		}
		once = true

	case !e.periodic:
		// Dynamic mode was cleared with SetNext(nil): revert to the fixed
		// interval by resubmitting a periodic wheel timer.
		delay = e.interval
		periodic = true

	default:
		// Fixed mode: the wheel already rescheduled the next periodic fire.
		return
	}

	nextSeq, ok := p.reserveNextSeq(e, ev.seq)
	if !ok {
		return
	}
	if e.periodic {
		// Switching away from a wheel-periodic timer requires cancelling the
		// already rescheduled periodic node.
		p.cancelWheel(e)
	}
	e.periodic = periodic
	p.scheduleWheel(e, delay, once, nextSeq)
}

func (p *actorTimer) callNextFn(e *timerEntry, fn func() time.Duration) (delay time.Duration) {
	cutils.Try(func() {
		delay = fn()
	}, func(errString string) {
		clog.Errorf("Timer nextFunc panic. [path = %s, timerID = %d, panic = %s]",
			p.actorPath(),
			e.id,
			errString,
		)
		delay = 0
	})
	return
}

func (p *actorTimer) scheduleNext(e *timerEntry, now time.Time) (next time.Time, ok bool) {
	ok = true
	cutils.Try(func() {
		next = e.schedule.Next(now)
	}, func(errString string) {
		clog.Errorf("Timer schedule panic. [path = %s, timerID = %d, panic = %s]",
			p.actorPath(),
			e.id,
			errString,
		)
		next = time.Time{}
		ok = false
	})
	return
}

func (p *actorTimer) safeCall(e *timerEntry) {
	cutils.Try(e.fn, func(errString string) {
		clog.Errorf("Timer invoke panic. [path = %s, timerID = %d, panic = %s]",
			p.actorPath(),
			e.id,
			errString,
		)
	})
}

func (p *actorTimer) actorPath() string {
	if p.thisActor == nil {
		return ""
	}
	return p.thisActor.PathString()
}

func (p *actorTimerHandle) ID() uint64 {
	return p.entry.id
}

func (p *actorTimerHandle) Start() {
	p.owner.startEntry(p.entry)
}

func (p *actorTimerHandle) Stop() {
	p.owner.stopEntry(p.entry)
}

func (p *actorTimerHandle) IsOnce() bool {
	return p.entry.once
}

func (p *actorTimerHandle) IsRunning() bool {
	return p.entry.running
}

func (p *actorTimerHandle) SetNext(fn func() time.Duration) {
	p.owner.setNext(p.entry, fn)
}
