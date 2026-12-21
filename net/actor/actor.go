package cherryActor

import (
	"strings"
	"sync/atomic"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cutils "github.com/cherry-game/cherry/extend/utils"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	"go.uber.org/zap/zapcore"
)

/**
- Each Actor runs independently in a goroutine; all logic is serialized.
- Actor receives three message types: Local, Remote, and Event.
	- Each type has its own queue consumed in FIFO order.
	- Local: messages from game clients.
	- Remote: messages between Actors.
	- Event: pub/sub event messages.
- An Actor can create child Actors; child messages are routed by the parent.
- An Actor can create multiple timers for scheduled tasks.
- Cross-node Actor communication via cluster and discovery components.
*/

var (
	InitState   State = 0
	WorkerState State = 1
	FreeState   State = 2
	StopState   State = 3
)

type (
	State int32

	Actor struct {
		system     *System               // actor system
		path       *cfacade.ActorPath    // actor path
		state      atomic.Int32          // actor state (State)
		close      chan struct{}         // close flag
		handler    cfacade.IActorHandler // actor handler
		localMail  *localMailBox         // local message mailbox
		remoteMail *remoteMailBox        // remote message mailbox
		event      *actorEvent           // event handle
		timer      *actorTimer           // timer handle
		child      *actorChild           // child actor
		lastAt     atomic.Int64          // last process time (ms), read by other actors
	}
)

func (p *Actor) run() {
	defer p.onStop()

	p.onInit()
	if p.State() != WorkerState {
		return
	}

	// The message loop starts only after OnInit returns, so messages queued
	// while the Actor is still InitState never reach a handler early.
	for {
		if p.loop() {
			break
		}
	}
}

func (p *Actor) loop() bool {
	if p.State() == StopState {
		if p.localMail.Count() < 1 &&
			p.remoteMail.Count() < 1 &&
			p.event.Count() < 1 {
			return true
		}
	}

	select {
	case <-p.localMail.C:
		{
			p.processLocal()
		}
	case <-p.remoteMail.C:
		{
			p.processRemote()
		}
	case <-p.event.C:
		{
			p.processEvent()
		}
	case <-p.timer.C:
		{
			p.processTimer()
		}
	case <-p.close:
		{
			p.setState(StopState)
		}
	}

	return false
}

// processLocal pops and processes one message from the local mailbox.
//
// The message is a plain heap object managed by the GC. Forwarding to a child
// posts the same pointer; the message lives until no actor references it.
func (p *Actor) processLocal() {
	m := p.localMail.Pop()
	if m == nil {
		return
	}
	p.lastAt.Store(time.Now().UnixMilli())

	// The handler owns these two flags:
	//   invoke - handle the message on this Actor now
	//   next   - let the framework continue default routing afterwards
	// A handler may handle (invoke) and still forward (next), or consume it
	// entirely by returning next=false.
	next, invoke := p.handler.OnLocalReceived(m)
	if invoke {
		p.localMail.invoke(m)
	}

	// next=false: the handler already consumed or routed the message, stop here.
	if !next {
		return
	}

	// Default routing based on the target path:
	//   child target + we are the child  -> this Actor is the final target
	//   child target + we are the parent -> forward to (or create) the child
	//   non-child target                 -> this Actor is the target
	if m.TargetPath().IsChild() {
		if p.path.IsChild() {
			p.localMail.invoke(m)
		} else {
			if childActor, foundChild := p.findChildActor(m); foundChild {
				childActor.PostLocal(m)
			} else {
				clog.Warnf("Child actor not found. target=%s", m.Target)
			}
		}
	} else {
		p.localMail.invoke(m)
	}
}

// processRemote pops and processes one message from the remote mailbox.
//
// Message lifecycle: same as processLocal (see above).
func (p *Actor) processRemote() {
	m := p.remoteMail.Pop()
	if m == nil {
		return
	}
	p.lastAt.Store(time.Now().UnixMilli())

	// Same flags as processLocal:
	//   invoke - handle the message on this Actor now
	//   next   - continue default routing afterwards
	next, invoke := p.handler.OnRemoteReceived(m)
	if invoke {
		p.remoteMail.invoke(m)
	}

	// next=false: the handler already consumed or routed the message, stop here.
	if !next {
		return
	}

	// Default routing based on the target path:
	//   child target + we are the child  -> this Actor is the final target
	//   child target + we are the parent -> forward to (or create) the child
	//   non-child target                 -> this Actor is the target
	if m.TargetPath().IsChild() {
		if p.path.IsChild() {
			p.remoteMail.invoke(m)
		} else {
			if childActor, foundChild := p.findChildActor(m); foundChild {
				childActor.PostRemote(m)
			} else {
				clog.Warnf("Child actor not found. target=%s", m.Target)
			}
		}
	} else {
		p.remoteMail.invoke(m)
	}
}

func (p *Actor) processEvent() {
	eventData := p.event.Pop()
	if eventData == nil {
		return
	}

	p.lastAt.Store(time.Now().UnixMilli())
	p.event.invoke(eventData)
}

func (p *Actor) processTimer() {
	timerID := p.timer.Pop()
	if timerID < 1 {
		return
	}

	p.timer.invoke(timerID)
}

func (p *Actor) findChildActor(m *cfacade.Message) (*Actor, bool) {
	// If current actor is already a child, stop message processing.
	if p.path.IsChild() {
		clog.Warnf("Cannot create child from child. target=%s func=%s",
			m.Target,
			m.FuncName,
		)
		return nil, false
	}

	// Look up child actor.
	childActor, found := p.child.Get(m.TargetPath().ChildID)
	if !found {
		childActor, found = p.handler.OnFindChild(m)
	}

	if found {
		if cActor, ok := childActor.(*Actor); ok {
			return cActor, true
		}
	}

	return nil, false
}

// onInit runs the handler's OnInit. A panic is recovered and marks the Actor as
// stopped, so run skips the message loop but onStop still releases the wait group.
func (p *Actor) onInit() {
	defer func() {
		if rev := recover(); rev != nil {
			clog.Errorf("OnInit panic. path = %s, err=%v", p.path, rev)
			p.setState(StopState)
		}
	}()

	p.handler.OnInit()
	p.setState(WorkerState)
}

func (p *Actor) onStop() {
	cutils.Try(func() {
		// Do not close p.close: external goroutines call Exit() with a send on
		// it, and closing it under them would panic. The Actor is already
		// stopping, so the buffered signal channel can simply be collected.
		if p.path.IsParent() {
			p.system.removeActor(p.ActorID())
			p.child.onStop()
		} else {
			if parent, found := p.system.GetActor(p.path.ActorID); found {
				parent.child.remove(p.path.ChildID, p)
			}
		}

		p.handler.OnStop()
		p.timer.onStop()
		p.event.onStop()
		p.localMail.onStop()
		p.remoteMail.onStop()
	}, func(errString string) {
		clog.Error(errString)
	})

	p.system.wg.Done()
}

func (p *Actor) State() State {
	return State(p.state.Load())
}

func (p *Actor) setState(state State) {
	p.state.Store(int32(state))
}

func (p *Actor) App() cfacade.IApplication {
	return p.system.App()
}

func (p *Actor) ActorID() string {
	if p.path.IsChild() {
		return p.path.ChildID
	}

	return p.path.ActorID
}

func (p *Actor) Path() *cfacade.ActorPath {
	return p.path
}

func (p *Actor) PathString() string {
	return p.path.String()
}

func (p *Actor) Call(targetPath, funcName string, arg any) int32 {
	return p.system.Call(p.path.String(), targetPath, funcName, arg)
}

func (p *Actor) CallWait(targetPath, funcName string, arg, reply any) int32 {
	return p.system.CallWait(p.path.String(), targetPath, funcName, arg, reply)
}

func (p *Actor) CallType(nodeType, actorID, funcName string, arg any) int32 {
	return p.system.CallType(nodeType, actorID, funcName, arg)
}

// LastAt returns the last processed message time in milliseconds.
func (p *Actor) LastAt() int64 {
	return p.lastAt.Load()
}

// Exit asks the Actor to stop. It is non-blocking and idempotent: repeated
// calls after the stop signal is already queued are ignored.
func (p *Actor) Exit() {
	select {
	case p.close <- struct{}{}:
	default:
	}

	if clog.PrintLevel(zapcore.DebugLevel) {
		clog.Debugf("Exit actor. Path = %s", p.path)
	}
}

func (p *Actor) System() *System {
	return p.system
}

func (p *Actor) Local() IMailBox {
	return p.localMail
}

func (p *Actor) Remote() IMailBox {
	return p.remoteMail
}

func (p *Actor) Event() IEvent {
	return p.event
}

func (p *Actor) Child() cfacade.IActorChild {
	return p.child
}

func (p *Actor) Timer() ITimer {
	return p.timer
}

// canReceive reports whether the Actor may queue inbound messages.
// InitState is accepted on purpose: a message is only enqueued here, and the
// message loop that runs handlers starts after OnInit returns. This lets a
// parent create a child and post to it immediately without waiting or dropping.
func (p *Actor) canReceive() bool {
	return p.State() != StopState
}

// PostRemote queues m into the remote mailbox. It returns a cherryCode status
// code: ActorMessageIsNil when m is nil, ActorPathIsNil when TargetPath is
// invalid, ActorStopped when the Actor is stopping, or OK on success.
func (p *Actor) PostRemote(m *cfacade.Message) int32 {
	if m == nil {
		return ccode.ActorMessageIsNil
	}
	if m.TargetPath() == nil {
		return ccode.ActorPathIsNil
	}
	if !p.canReceive() {
		return ccode.ActorStopped
	}

	p.remoteMail.Push(m)
	return ccode.OK
}

// PostLocal queues m into the local mailbox. It returns a cherryCode status
// code with the same meanings as PostRemote.
func (p *Actor) PostLocal(m *cfacade.Message) int32 {
	if m == nil {
		return ccode.ActorMessageIsNil
	}
	if m.TargetPath() == nil {
		return ccode.ActorPathIsNil
	}
	if !p.canReceive() {
		return ccode.ActorStopped
	}

	p.localMail.Push(m)
	return ccode.OK
}

// receiveEvent queues a broadcast event delivered by the System.
func (p *Actor) receiveEvent(data cfacade.IEventData) {
	if !p.canReceive() {
		return
	}

	p.event.Push(data)
}

func (p *Actor) PostEvent(data cfacade.IEventData) {
	p.system.PostEvent(data)
}

func (*Actor) OnLocalInvokeError(m *cfacade.Message, err error) {
	clog.Warnf("Source=%s, target=%s, func=%s, err = %v",
		m.Source,
		m.Target,
		m.FuncName,
		err,
	)
}

func (*Actor) OnRemoteInvokeError(m *cfacade.Message, err error) {
	clog.Warnf("Source=%s, target=%s, func=%s, err = %v",
		m.Source,
		m.Target,
		m.FuncName,
		err,
	)
}

func (*Actor) OnEventInvokeError(data cfacade.IEventData, err error) {
	clog.Warnf("Event data=%s, err = %v",
		data.Name(),
		err,
	)
}

func newActor(actorID, childID string, handler cfacade.IActorHandler, c *System) (*Actor, int32) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ccode.ActorIDIsNil
	}

	thisActor := Actor{
		path: &cfacade.ActorPath{
			NodeID:  c.NodeID(),
			ActorID: actorID,
			ChildID: childID,
		},
		system:  c,
		close:   make(chan struct{}, 1),
		handler: handler,
	}

	// Default init state
	thisActor.setState(InitState)
	thisActor.lastAt.Store(time.Now().UnixMilli())

	thisActor.localMail = newLocalMailBox(&thisActor)
	thisActor.remoteMail = newRemoteMailBox(&thisActor)

	event := newEvent(&thisActor)
	thisActor.event = &event

	child := newChild(&thisActor)
	thisActor.child = &child

	timer := newTimer(&thisActor)
	thisActor.timer = &timer

	// spawn load!
	actorLoad, ok := handler.(IActorLoader)
	if ok {
		actorLoad.load(&thisActor)
	}

	c.wg.Add(1)

	return &thisActor, ccode.OK
}
