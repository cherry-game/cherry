package cherryActor

import (
	cfacade "github.com/cherry-game/cherry/facade"
)

type Base struct {
	*Actor
}

// load binds the running Actor instance to Base.
// It panics if a is nil; newActor always passes a non-nil Actor.
func (p *Base) load(a *Actor) {
	if a == nil {
		panic("cherry actor: Base.load requires a non-nil Actor")
	}

	p.Actor = a
}

// AliasID returns the Actor ID this handler is registered under.
// Business Actors must override it; the base implementation panics on purpose.
func (*Base) AliasID() string {
	panic("cherry actor: AliasID is not implemented")
}

// OnInit is called once before the Actor starts processing messages.
func (*Base) OnInit() {
}

// OnStop is called once before the Actor's goroutine exits.
func (*Base) OnStop() {
}

// OnLocalReceived is called when a local message reaches the Actor.
func (*Base) OnLocalReceived(_ *cfacade.Message) (next bool, invoke bool) {
	next = true
	invoke = false
	return
}

// OnRemoteReceived is called when a remote message reaches the Actor.
func (*Base) OnRemoteReceived(_ *cfacade.Message) (next bool, invoke bool) {
	next = true
	invoke = false
	return
}

// OnFindChild resolves a child Actor for a message; handlers may create it on demand.
func (*Base) OnFindChild(_ *cfacade.Message) (cfacade.IActor, bool) {
	return nil, false
}

func (p *Base) NewPath(nodeID, actorID interface{}) string {
	return cfacade.NewPath(nodeID, actorID)
}

func (p *Base) NewNodePath(actorID interface{}) string {
	return cfacade.NewPath(p.path.NodeID, actorID)
}

func (p *Base) NewChildPath(actorID, childID interface{}) string {
	return cfacade.NewChildPath(p.path.NodeID, actorID, childID)
}

func (p *Base) NewMyChildPath(childID interface{}) string {
	return cfacade.NewChildPath(p.path.NodeID, p.path.ActorID, childID)
}
