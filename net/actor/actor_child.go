package cherryActor

import (
	"strings"
	"sync"

	cherryCode "github.com/cherry-game/cherry/code"
	cerror "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
)

type actorChild struct {
	thisActor   *Actor
	childActors *sync.Map // key:childActorID, value:*actor
}

func newChild(thisActor *Actor) actorChild {
	return actorChild{
		thisActor:   thisActor,
		childActors: &sync.Map{},
	}
}

func (p *actorChild) onStop() {
	p.childActors.Range(func(key, value any) bool {
		if childActor, ok := value.(*Actor); ok {
			childActor.Exit()
		}
		return true
	})

	p.thisActor = nil
}

func (p *actorChild) Create(childID string, handler cfacade.IActorHandler) (cfacade.IActor, error) {
	if p.thisActor.path.IsChild() {
		return nil, cerror.ActorForbiddenCreateChild
	}

	if strings.TrimSpace(childID) == "" {
		return nil, cerror.ActorIDIsNil
	}

	if thisActor, ok := p.Get(childID); ok {
		return thisActor, nil
	}

	childActor, err := newActor(p.thisActor.ActorID(), childID, handler, p.thisActor.system)
	if err != nil {
		return nil, err
	}

	p.childActors.Store(childID, childActor)
	go childActor.run()

	return childActor, nil
}

func (p *actorChild) Get(childID string) (cfacade.IActor, bool) {
	return p.GetActor(childID)
}

func (p *actorChild) GetActor(childID string) (*Actor, bool) {
	if actorValue, ok := p.childActors.Load(childID); ok {
		actor, found := actorValue.(*Actor)
		return actor, found
	}

	return nil, false
}

// Remove removes and stops the child Actor with the given childID.
// Removal is instance-safe: if a new child with the same childID was created
// concurrently, only the matched instance is removed.
func (p *actorChild) Remove(childID string) {
	childActor, found := p.GetActor(childID)
	if !found || childActor == nil {
		return
	}

	p.remove(childID, childActor)
	childActor.Exit()
}

// remove removes the exact child instance from the map without touching
// another actor that may have been created later with the same childID.
func (p *actorChild) remove(childID string, actor *Actor) {
	p.childActors.CompareAndDelete(childID, actor)
}

func (p *actorChild) Each(fn func(cfacade.IActor)) {
	p.childActors.Range(func(key, value any) bool {
		if actor, found := value.(*Actor); found {
			fn(actor)
		}
		return true
	})
}

func (p *actorChild) Call(childID, funcName string, args any) {
	if childActor, found := p.Get(childID); found {
		path := cfacade.NewChildPath("", p.thisActor.ActorID(), childID)
		childActor.Call(path, funcName, args)
	}
}

func (p *actorChild) CallWait(childID, funcName string, arg, reply any) int32 {
	if childActor, found := p.Get(childID); found {
		path := cfacade.NewChildPath("", p.thisActor.ActorID(), childID)
		return childActor.CallWait(path, funcName, arg, reply)
	}

	return cherryCode.ActorNotFound
}
