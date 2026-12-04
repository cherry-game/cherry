package cherryActor

import (
	cerror "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
)

type (
	actorEvent struct {
		queue                             // queue
		thisActor *Actor                  // this actor
		funcMap   map[string][]IEventFunc // register event func list
	}
)

func newEvent(thisActor *Actor) actorEvent {
	return actorEvent{
		queue:     newQueue(),
		thisActor: thisActor,
		funcMap:   make(map[string][]IEventFunc), // make(map[string]*eventFuncList)
	}
}

// Register subscribes fn to an event.
// name     event name
// fn       event handler
// uniqueID matches IEventData.UniqueID()
func (p *actorEvent) Register(name string, fn IEventFunc, uniqueID ...int64) {
	// add event to system actor
	p.thisActor.system.addActorEvent(p.thisActor.PathString(), name, uniqueID...)

	// name bind func
	p.funcMap[name] = append(p.funcMap[name], fn)
}

func (p *actorEvent) Registers(names []string, fn IEventFunc, uniqueID ...int64) {
	for _, name := range names {
		p.Register(name, fn, uniqueID...)
	}
}

// Unregister removes the subscription for an event.
// name event name
func (p *actorEvent) Unregister(name string) {
	p.thisActor.system.removeActorEvent(p.thisActor.PathString(), name)
	delete(p.funcMap, name)
}

func (p *actorEvent) Push(data cfacade.IEventData) {
	p.queue.Push(data)
}

func (p *actorEvent) Pop() cfacade.IEventData {
	v := p.queue.Pop()
	if v == nil {
		return nil
	}

	eventData, ok := v.(cfacade.IEventData)
	if !ok {
		clog.Warnf("Convert to IEventData fail. v = %+v", v)
		return nil
	}

	return eventData
}

func (p *actorEvent) invoke(data cfacade.IEventData) {
	funcList, found := p.funcMap[data.Name()]
	if !found {
		p.thisActor.handler.OnEventInvokeError(data, &cerror.ActorInvokeFuncNotFoundError{FuncName: data.Name()})
		return
	}

	for _, eventFunc := range funcList {
		p.invokeEventFunc(eventFunc, data)
	}
}

// invokeEventFunc isolates a single event handler so a panic in one handler does not
// prevent the remaining handlers of the same event from running.
func (p *actorEvent) invokeEventFunc(eventFunc IEventFunc, data cfacade.IEventData) {
	defer func() {
		if rev := recover(); rev != nil {
			p.thisActor.handler.OnEventInvokeError(data, invokePanicError(rev))
		}
	}()

	eventFunc(data)
}

func (p *actorEvent) onStop() {
	// remove event names
	p.thisActor.system.removeActorEvent(p.thisActor.PathString(), p.EventNames()...)

	p.funcMap = nil
	p.thisActor = nil
}

func (p *actorEvent) EventNames() []string {
	var names []string
	for eventName := range p.funcMap {
		names = append(names, eventName)
	}
	return names
}
