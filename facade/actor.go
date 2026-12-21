// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file defines the Actor model abstractions:
//   - IActorSystem: Actor runtime — create, dispatch, call Actors
//   - IActor: single Actor instance — send messages, query state
//   - IActorHandler: Actor lifecycle and message routing callbacks
//   - IActorChild: parent Actor's child management
//   - IEventData: typed event payload
package cherryFacade

type (
	// IActorSystem is the Actor runtime used by application-level code.
	// It provides Actor creation, fire-and-forget message posting
	// (local/remote/event), and RPC-style Call/CallWait/CallType invocations.
	//
	// The framework registers a single IActorSystem implementation automatically
	// via the actor_component. Business code accesses it through IApplication.ActorSystem().
	IActorSystem interface {
		GetIActor(id string) (IActor, bool)                             // lookup an Actor by ID; nil, false if not found
		CreateActor(id string, handler IActorHandler) (IActor, int32)   // create and start a new Actor; returns cherryCode status code
		PostRemote(m *Message) int32                                    // fire-and-forget to a remote Actor; returns cherryCode status code
		PostLocal(m *Message) int32                                     // fire-and-forget to a local Actor; returns cherryCode status code
		PostEvent(data IEventData)                                      // broadcast an event to all subscribers matching data.Name()
		Call(source, target, funcName string, arg any) int32            // async RPC to target actor, returns cherryCode status code
		CallWait(source, target, funcName string, arg, reply any) int32 // sync RPC to target actor with reply, returns cherryCode status code
		CallType(nodeType, actorID, funcName string, arg any) int32     // call a random Actor of the given node type, returns cherryCode status code
	}

	// IActor is a single Actor instance running on its own goroutine.
	// All handlers registered in OnInit are invoked serially on that goroutine —
	// no locks are needed for Actor-local state.
	//
	// Actors are created via IActorSystem.CreateActor and live until Exit()
	// is called or the Application shuts down.
	IActor interface {
		App() IApplication                                          // the owning Application
		ActorID() string                                            // unique ID within the node
		Path() *ActorPath                                           // parsed "nodeID.actorID" path
		Call(targetPath, funcName string, arg any) int32            // async RPC to another Actor, returns cherryCode status code
		CallWait(targetPath, funcName string, arg, reply any) int32 // sync RPC with reply, returns cherryCode status code
		CallType(nodeType, actorID, funcName string, arg any) int32 // call a random Actor of the given node type, returns cherryCode status code
		PostRemote(m *Message) int32                                // fire-and-forget to a remote Actor; returns cherryCode status code
		PostLocal(m *Message) int32                                 // fire-and-forget to a local Actor; returns cherryCode status code
		LastAt() int64                                              // last activity timestamp in ms, updated on each message
		Exit()                                                      // stop this Actor; cannot be restarted
	}

	// IActorInvokeError groups the invoke error callbacks. The framework
	// reports local/remote/event invoke failures here. Base supplies default
	// implementations that only log; business Actors override any of them to
	// customize handling.
	//
	// Failures are cherryError typed values or constant errors:
	//   ActorInvokeFuncNotFound      — no handler/event registered (use errors.Is)
	//   *ActorInvokePanicError       — the handler panicked (Value)
	//   *ActorInvokeEncodeArgsError  — message args could not be decoded (FuncName, Err) or invalid (Index/Length, Source/Target/ArgsType)
	//   *ActorInvokeAppNilError      — the owning Application is nil (ActorID, FuncName)
	// Use errors.As for typed errors and errors.Is for constant errors.
	//
	//   if errors.Is(err, cherryError.ActorInvokeFuncNotFound) { ... }
	//   var encodeErr *cherryError.ActorInvokeEncodeArgsError
	//   if errors.As(err, &encodeErr) { use encodeErr.FuncName }
	IActorInvokeError interface {
		OnLocalInvokeError(m *Message, err error)      // called when a local handler is missing or panics
		OnRemoteInvokeError(m *Message, err error)     // called when a remote handler is missing or panics
		OnEventInvokeError(data IEventData, err error) // called when an event handler is missing or panics
	}

	// IActorHandler defines the lifecycle and message routing callbacks that
	// every Actor must implement. Pass an IActorHandler to
	// IActorSystem.CreateActor to register a new Actor type.
	//
	// Lifecycle order:
	//   AliasID() → OnInit() → [message loop] → OnStop()
	IActorHandler interface {
		IActorInvokeError                                // invoke error callbacks
		AliasID() string                                 // the ID string this Actor is registered under
		OnInit()                                         // called once before the message loop starts; register handlers here
		OnStop()                                         // called once before the goroutine exits; release resources here
		OnLocalReceived(m *Message) (next, invoke bool)  // next=true continues default routing afterwards; invoke=true handles the message on this Actor now
		OnRemoteReceived(m *Message) (next, invoke bool) // next=true continues default routing afterwards; invoke=true handles the message on this Actor now
		OnFindChild(m *Message) (IActor, bool)           // resolve a child Actor from the message's Target path; returns the child and true if found
	}

	// IActorChild is implemented by parent Actors that can spawn and manage
	// children. Each child is an Actor with its own goroutine (see
	// actorChild.Create), so child handlers run concurrently with the parent
	// and with sibling children. State shared between a parent and its
	// children, or between siblings, needs explicit synchronization or must
	// be passed by message instead of by pointer. Only the parent may create
	// its children; a child may not create children of its own.
	IActorChild interface {
		Create(id string, handler IActorHandler) (IActor, int32) // create a child Actor (runs on its own goroutine); returns cherryCode status code
		Get(id string) (IActor, bool)                            // get a child by ID; nil, false if not found
		Remove(id string)                                        // remove and stop a child Actor
		Each(fn func(i IActor))                                  // iterate all children (the callback must not mutate the child set)
		Call(childID, funcName string, arg any) int32            // call a handler on a child Actor, returns cherryCode status code
		CallWait(childID, funcName string, arg, reply any) int32 // call a handler on a child and wait for reply, returns cherryCode status code
	}
)

type (
	// IEventData is a typed event payload posted via IActorSystem.PostEvent.
	// Actors subscribe by event Name in OnInit via EventRegister.
	//
	// Multiple PostEvent calls for the same event may arrive at a subscriber;
	// UniqueID allows the subscriber to detect and skip duplicates.
	IEventData interface {
		Name() string    // event name used for subscription matching
		UniqueID() int64 // unique ID for deduplication — two events with the same ID are the same occurrence
	}
)
