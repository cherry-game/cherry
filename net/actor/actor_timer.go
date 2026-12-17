package cherryActor

import (
	"time"

	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
	clog "github.com/cherry-game/cherry/logger"
)

type (
	timerInvoke struct {
		fn   func()
		once bool
	}

	actorTimer struct {
		queue                                 // queue
		thisActor      *Actor                 // this actor
		timerInvokeMap map[uint64]timerInvoke // key:timerID, value:business callback with its one-shot flag.
	}
)

func newTimer(thisActor *Actor) actorTimer {
	return actorTimer{
		queue:          newQueue(),
		thisActor:      thisActor,
		timerInvokeMap: make(map[uint64]timerInvoke),
	}
}

func (p *actorTimer) onStop() {
	p.RemoveAll()
	p.thisActor = nil
}

func (p *actorTimer) Push(data uint64) {
	p.queue.Push(data)
}

func (p *actorTimer) Pop() uint64 {
	v := p.queue.Pop()
	if v == nil {
		return 0
	}

	timerID, ok := v.(uint64)
	if !ok {
		clog.Warnf("Convert to Timer ID fail. v = %+v", v)
		return 0
	}

	return timerID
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

	// Assign the handle before starting: the timer wheel may invoke the
	// callback on its driver goroutine as soon as Start submits it, and the
	// callback reads timer.
	var timer *ctimeWheel.Timer
	timer = p.thisActor.system.timeWheel.NewScheduleTimer(s, func() {
		p.Push(timer.ID())
	})
	timer.Start()

	if !timer.Scheduled() {
		clog.Warnf("Build schedule fail. ITimerSchedule = %+v, fn = %+v", s, fn)
		return nil
	}

	// Scheduled timers re-schedule themselves, so they are always recurring.
	p.addTimerInvoke(timer.ID(), fn, false)

	return timer
}

func (p *actorTimer) Remove(id uint64) {
	if _, found := p.timerInvokeMap[id]; found {
		p.thisActor.system.timeWheel.RemoveTimer(id)
		delete(p.timerInvokeMap, id)
	}
}

func (p *actorTimer) RemoveAll() {
	for id := range p.timerInvokeMap {
		p.thisActor.system.timeWheel.RemoveTimer(id)
		delete(p.timerInvokeMap, id)
	}
}

// newTimerHandle validates the parameters and builds a timer handle bound to
// the actor without starting it: the wheel callback only pushes the timer id
// into the actor queue, and the business callback is registered for the actor
// goroutine to invoke. Add/AddOnce call Start on it; New/NewOnce return it
// unstarted.
func (p *actorTimer) newTimerHandle(delay time.Duration, fn func(), once bool) ITimerHandle {
	if delay < ctimeWheel.DefaultTick || fn == nil {
		clog.Warnf("Parameter error. delay = %+v", delay)
		return nil
	}

	var t ITimerHandle
	t = p.thisActor.system.timeWheel.NewTimer(delay, func() {
		p.Push(t.ID())
	}, once)

	p.addTimerInvoke(t.ID(), fn, once)

	return t
}

func (p *actorTimer) addTimerInvoke(timerID uint64, fn func(), once bool) {
	p.timerInvokeMap[timerID] = timerInvoke{fn: fn, once: once}
}

// invoke runs the business callback registered for timerID. A one-shot entry
// is deleted before the callback runs so a panic cannot leave it behind;
// ITimerHandle.Stop only stops the wheel timer and does not touch this map.
func (p *actorTimer) invoke(timerID uint64) {
	entry, found := p.timerInvokeMap[timerID]
	if !found {
		return
	}

	if entry.once {
		delete(p.timerInvokeMap, timerID)
	}

	defer func() {
		if rev := recover(); rev != nil {
			clog.Errorf("Timer invoke panic. [path = %s, timerID = %d, panic = %v]",
				p.thisActor.Path(),
				timerID,
				rev,
			)
		}
	}()

	entry.fn()
}
