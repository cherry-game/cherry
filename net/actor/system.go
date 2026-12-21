package cherryActor

import (
	"errors"
	"strings"
	"sync"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cerror "github.com/cherry-game/cherry/error"
	ctimeWheel "github.com/cherry-game/cherry/extend/time_wheel"
	cutils "github.com/cherry-game/cherry/extend/utils"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
)

type (
	// System is the Actor system. It also implements cfacade.IComponentHandler so
	// the Application can register and drive it like any other component.
	System struct {
		cfacade.ComponentBase                         // component base: SetApp/App/OnBeforeStop
		actorHandlers         []cfacade.IActorHandler // handlers registered before startup
		actorMap              *sync.Map               // key:actorID, value:*actor
		actorEventMap         *sync.Map               // map[string]map[string]int64 => key:eventName, value:map[actorPath]uniqueID
		wg                    *sync.WaitGroup         // wait group
		lifecycleMu           sync.Mutex              // serializes CreateActor with Stop and guards stopped
		stopped               bool                    // set by Stop under lifecycleMu; rejects CreateActor afterwards
		callTimeout           time.Duration           // call timeout
		arrivalTimeOut        int64                   // message arrival timeout (ms)
		executionTimeout      int64                   // message execution timeout (ms)
		timeWheel             *ctimeWheel.TimeWheel   // global timer for all actors
		timerTick             time.Duration           // time wheel tick, configured before Start
		timerHint             int                     // time wheel nodeMap pre-alloc hint
	}
)

func NewSystem(opts ...Option) *System {
	system := &System{
		actorMap:         &sync.Map{},
		actorEventMap:    &sync.Map{},
		wg:               &sync.WaitGroup{},
		timerTick:        ctimeWheel.DefaultTick,
		timerHint:        1024,
		callTimeout:      3 * time.Second,
		arrivalTimeOut:   100,
		executionTimeout: 100,
	}

	for _, opt := range opts {
		opt(system)
	}

	return system
}

// Start attaches the Application and starts the system. Kept for standalone
// use and tests; the Application drives it through SetApp + Init instead.
func (p *System) Start(app cfacade.IApplication) {
	if p.App() != nil {
		return
	}

	p.SetApp(app)
	p.start()
}

// SetApp implements cfacade.IComponentHandler. It starts the time wheel as soon
// as the Application is attached so components initialized before actor_component
// (e.g. in their Init) can already create Actors.
func (p *System) SetApp(app cfacade.IApplication) {
	p.ComponentBase.SetApp(app)
	p.start()
}

// Init implements cfacade.IComponentHandler. The framework calls SetApp(app)
// before Init.
func (p *System) Init() {
	p.start()
}

func (p *System) start() {
	if p.timeWheel != nil {
		return
	}

	p.timeWheel = ctimeWheel.NewTimeWheelWithHint(p.timerTick, p.timerHint)
	p.timeWheel.Start()
}

// Name implements cfacade.IComponentHandler.
func (p *System) Name() string {
	return Name
}

// OnAfterInit implements cfacade.IComponentHandler: create the actors added before startup.
func (p *System) OnAfterInit() {
	for _, actor := range p.actorHandlers {
		if _, errCode := p.CreateActor(actor.AliasID(), actor); ccode.IsFail(errCode) {
			clog.Errorf("Create actor fail. actorID = %s, errCode = %d", actor.AliasID(), errCode)
		}
	}
}

// OnStop implements cfacade.IComponentHandler.
func (p *System) OnStop() {
	p.Stop()
}

// Add registers actor handlers to be created during startup.
func (p *System) Add(actors ...cfacade.IActorHandler) {
	p.actorHandlers = append(p.actorHandlers, actors...)
}

func (p *System) NodeID() string {
	if p.App() == nil {
		return ""
	}

	return p.App().NodeID()
}

func (p *System) Stop() {
	// Reject new root actors, then wait for any creation already in progress
	// before taking the actor snapshot, so actorMap.Range below sees every
	// registered actor.
	p.lifecycleMu.Lock()
	p.stopped = true
	p.lifecycleMu.Unlock()

	if p.timeWheel != nil {
		p.timeWheel.Stop()
	}

	p.actorMap.Range(func(key, value any) bool {
		actor, ok := value.(*Actor)
		if ok {
			cutils.Try(func() {
				actor.Exit()
			}, func(err string) {
				clog.Warnf("Actor System Stop warn.[actorID = %s, err = %s]", actor.path, err)
			})
		}
		return true
	})

	clog.Info("Actor system stopping!")
	p.wg.Wait()
	clog.Info("Actor system stopped!")
}

// GetIActor returns IActor by actor ID
func (p *System) GetIActor(id string) (cfacade.IActor, bool) {
	return p.GetActor(id)
}

// GetActor returns *Actor by actor ID
func (p *System) GetActor(id string) (*Actor, bool) {
	actorValue, found := p.actorMap.Load(id)
	if !found {
		return nil, false
	}

	actor, found := actorValue.(*Actor)
	return actor, found
}

func (p *System) GetChildActor(actorID, childID string) (*Actor, bool) {
	parentActor, found := p.GetActor(actorID)
	if !found {
		return nil, found
	}

	return parentActor.child.GetActor(childID)
}

func (p *System) GetActorWithPath(path string) (*Actor, bool) {
	actorPath, err := cfacade.ToActorPath(path)
	if err != nil {
		clog.Warnf("Actor path is error. path = %s, err = %v", path, err)
		return nil, false
	}

	if actorPath.IsChild() {
		return p.GetChildActor(actorPath.ActorID, actorPath.ChildID)
	}

	return p.GetActor(actorPath.ActorID)
}

func (p *System) removeActor(actorID string) {
	p.actorMap.Delete(actorID)
}

// CreateActor creates a new Actor
func (p *System) CreateActor(id string, handler cfacade.IActorHandler) (cfacade.IActor, int32) {
	if strings.TrimSpace(id) == "" {
		return nil, ccode.ActorIDIsNil
	}

	thisActor, created, errCode := p.reserveActor(id, handler)
	if ccode.IsFail(errCode) {
		return nil, errCode
	}

	if created {
		go thisActor.run() // new actor is running!
	}

	return thisActor, ccode.OK
}

// reserveActor serializes CreateActor with Stop. Holding lifecycleMu while
// checking stopped and calling newActor (which performs wg.Add) guarantees
// that Stop cannot start wg.Wait until this actor is accounted for, and that
// no actor is registered once stopped is set.
func (p *System) reserveActor(id string, handler cfacade.IActorHandler) (*Actor, bool, int32) {
	p.lifecycleMu.Lock()
	defer p.lifecycleMu.Unlock()

	if p.stopped {
		return nil, false, ccode.ActorSystemStopped
	}

	if actor, found := p.GetActor(id); found {
		return actor, false, ccode.OK
	}

	thisActor, errCode := newActor(id, "", handler, p)
	if ccode.IsFail(errCode) {
		return nil, false, errCode
	}

	p.actorMap.Store(id, thisActor) // add to map
	return thisActor, true, ccode.OK
}

// resolveCallTarget validates the common call arguments and resolves the
// target path. Callers log the returned error with their own context.
func (p *System) resolveCallTarget(source, target, funcName string) (*cfacade.ActorPath, error) {
	if target == "" {
		return nil, cerror.NewActorCallTargetIsNilError(source, target)
	}

	if len(funcName) < 1 {
		return nil, cerror.NewActorCallFuncNameEmptyError(source, target, funcName)
	}

	return cfacade.ToActorPath(target)
}

// Call sends a remote message (no reply)
func (p *System) Call(source, target, funcName string, arg any) int32 {
	targetPath, err := p.resolveCallTarget(source, target, funcName)
	if err != nil {
		clog.Warnf("Invalid arguments. [source = %s, target = %s, funcName = %s, err = %v]",
			source,
			target,
			funcName,
			err,
		)
		return ccode.ActorConvertPathError
	}

	if targetPath.NodeID != "" && targetPath.NodeID != p.NodeID() {
		cluster := p.App().Cluster()
		if cluster == nil {
			clog.Warnf("Cluster is not available. [source = %s, target = %s, funcName = %s]",
				source,
				target,
				funcName,
			)
			return ccode.ActorPublishRemoteError
		}

		remoteMsg, errCode := p.buildClusterMessage(source, target, funcName, arg)
		if ccode.IsFail(errCode) {
			clog.Warnf("Marshal arg error. [targetPath = %s, error = %d]", target, errCode)
			return errCode
		}

		// PublishRemote serializes and publishes remoteMsg.
		err = cluster.PublishRemote(targetPath.NodeID, remoteMsg)
		if err != nil {
			clog.Warnf("Publish remote fail. [source = %s, target = %s, funcName = %s, err = %v]",
				source,
				target,
				funcName,
				err,
			)
			return ccode.ActorPublishRemoteError
		}
	} else {
		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = source
		remoteMsg.Target = target
		remoteMsg.FuncName = funcName
		remoteMsg.Args = arg

		if errCode := p.PostRemote(remoteMsg); ccode.IsFail(errCode) {
			clog.Warnf("Post remote fail. [source = %s, target = %s, funcName = %s, errCode = %d]", source, target, funcName, errCode)
			return errCode
		}
	}

	return ccode.OK
}

// CallWait sends a remote message and waits for reply
func (p *System) CallWait(source, target, funcName string, arg, reply any) int32 {
	sourcePath, err := cfacade.ToActorPath(source)
	if err != nil {
		clog.Warnf("Source path error. [source = %s, target = %s, funcName = %s, err = %v]",
			source,
			target,
			funcName,
			err,
		)
		return ccode.ActorConvertPathError
	}

	targetPath, err := p.resolveCallTarget(source, target, funcName)
	if err != nil {
		clog.Warnf("Invalid arguments. [source = %s, target = %s, funcName = %s, err = %v]",
			source,
			target,
			funcName,
			err,
		)
		return ccode.ActorConvertPathError
	}

	if source == target {
		clog.Warnf("Source path is equal target. [source = %s, target = %s, funcName = %s]",
			source,
			target,
			funcName,
		)
		return ccode.ActorSourceEqualTarget
	}

	if targetPath.NodeID != "" && targetPath.NodeID != sourcePath.NodeID {
		return p.callWaitCrossNode(targetPath.NodeID, source, target, funcName, arg, reply)
	}

	return p.callWaitSameNode(sourcePath, targetPath, source, target, funcName, arg, reply)
}

// callWaitCrossNode forwards a request to another node and unmarshals the reply.
func (p *System) callWaitCrossNode(nodeID, source, target, funcName string, arg, reply any) int32 {
	cluster := p.App().Cluster()
	if cluster == nil {
		clog.Warnf("Cluster is not available. [nodeID = %s, source = %s, target = %s, funcName = %s]",
			nodeID,
			source,
			target,
			funcName,
		)
		return ccode.RPCRemoteExecuteError
	}

	remoteMsg, errCode := p.buildClusterMessage(source, target, funcName, arg)
	if ccode.IsFail(errCode) {
		clog.Warnf("Marshal arg error. [targetPath = %s, error = %d]", target, errCode)
		return errCode
	}

	// RequestRemote serializes remoteMsg and waits for the reply.
	rspData, err := cluster.RequestRemote(nodeID, remoteMsg, p.callTimeout)
	if err != nil {
		clog.Warnf("Request remote fail. [nodeID = %s, source = %s, target = %s, funcName = %s, err = %v]",
			nodeID,
			source,
			target,
			funcName,
			err,
		)
		var codeErr *cerror.CodeError
		if errors.As(err, &codeErr) {
			return codeErr.Code
		}
		return ccode.RPCRemoteExecuteError
	}

	// Empty data is valid: the handler may return only a status code. Skipping
	// the unmarshal also keeps protobuf and JSON serializers consistent (JSON
	// rejects empty input, protobuf treats it as an empty message).
	if reply != nil && len(rspData) > 0 {
		if err := p.App().Serializer().Unmarshal(rspData, reply); err != nil {
			clog.Warnf("Unmarshal reply error. [targetPath = %s, error = %s]", target, err)
			return ccode.ActorUnmarshalError
		}
	}

	return ccode.OK
}

// callWaitSameNode posts the request inside this node and waits on the reply channel.
// A child Actor may call its siblings (direct child post) but not its parent: the
// parent may be blocked waiting on this very child, which would stall both sides
// until the call timeout. Such calls are rejected with ActorChildCallParent.
func (p *System) callWaitSameNode(sourcePath, targetPath *cfacade.ActorPath, source, target, funcName string, arg, reply any) int32 {
	message := cfacade.GetMessage()
	message.Source = source
	message.Target = target
	message.FuncName = funcName
	message.Args = arg

	chanResult := make(chan any, 1) // Buffered (1)
	message.ChanResult = chanResult // Keep the reply channel in a local variable.

	if sourcePath.ActorID == targetPath.ActorID {
		// Forbid child -> parent synchronous calls: if the parent is currently
		// blocked in CallWait on this child, the request would sit in the
		// parent's mailbox until the call timeout. Use Call or restructure the
		// call flow instead.
		if sourcePath.IsChild() && !targetPath.IsChild() {
			clog.Warnf("Child Actor cannot synchronously call its parent. [source = %s, target = %s, funcName = %s]",
				source,
				target,
				funcName,
			)
			return ccode.ActorChildCallParent
		}

		childActor, found := p.GetChildActor(targetPath.ActorID, targetPath.ChildID)
		if !found {
			return ccode.ActorChildIDNotFound
		}

		if errCode := childActor.PostRemote(message); ccode.IsFail(errCode) {
			clog.Warnf("Post remote fail. [source = %s, target = %s, funcName = %s, errCode = %d]", source, target, funcName, errCode)
			return errCode
		}
	} else if errCode := p.PostRemote(message); ccode.IsFail(errCode) {
		clog.Warnf("Post remote fail. [source = %s, target = %s, funcName = %s, errCode = %d]", source, target, funcName, errCode)
		return errCode
	}

	timer := time.NewTimer(p.callTimeout)
	defer timer.Stop()

	select {
	case result := <-chanResult:
		return p.handleCallWaitSameNodeResult(result, source, target, funcName, reply)
	case <-timer.C:
		return ccode.ActorCallTimeout
	}
}

// handleCallWaitSameNodeResult decodes a reply delivered through the local ChanResult.
// Cross-node replies are decoded directly in callWaitCrossNode.
func (p *System) handleCallWaitSameNodeResult(result any, source, target, funcName string, reply any) int32 {
	if result == nil {
		clog.Warnf("Reply result is nil. [source = %s, target = %s, funcName = %s]",
			source,
			target,
			funcName,
		)
		return ccode.ActorInvokeResultIsNil
	}

	rsp, ok := result.(*cproto.Response)
	if !ok || rsp == nil {
		clog.Warnf("Response is nil. [source = %s, target = %s, funcName = %s]",
			source,
			target,
			funcName,
		)
		return ccode.ActorResponseIsError
	}

	if ccode.IsFail(rsp.Code) {
		return rsp.Code
	}

	// Empty data is valid: the handler may return only a status code. Skipping
	// the unmarshal also keeps protobuf and JSON serializers consistent (JSON
	// rejects empty input, protobuf treats it as an empty message).
	if reply != nil && len(rsp.Data) > 0 {
		if err := p.App().Serializer().Unmarshal(rsp.Data, reply); err != nil {
			clog.Warnf("Unmarshal reply error.[source = %s, target = %s, funcName = %s, error = %s]",
				source,
				target,
				funcName,
				err,
			)
			return ccode.ActorUnmarshalError
		}
	}

	return ccode.OK
}

// CallType publishes message by node type
func (p *System) CallType(nodeType, actorID, funcName string, arg any) int32 {
	if actorID == "" {
		return ccode.ActorIDIsNil
	}

	if len(funcName) < 1 {
		clog.Warnf("FuncName error. [nodeType = %s, actorID = %s, funcName = %s]",
			nodeType,
			actorID,
			funcName,
		)
		return ccode.ActorFuncNameError
	}

	cluster := p.App().Cluster()
	if cluster == nil {
		clog.Warnf("Cluster is not available. [nodeType = %s, actorID = %s, funcName = %s]",
			nodeType,
			actorID,
			funcName,
		)
		return ccode.ActorPublishRemoteError
	}

	argsBytes, errCode := p.marshalArg(arg)
	if ccode.IsFail(errCode) {
		clog.Warnf("Marshal arg error. [nodeType = %s, actorID = %s, funcName = %s, error = %d]",
			nodeType,
			actorID,
			funcName,
			errCode,
		)
		return errCode
	}

	remoteMsg := cfacade.GetMessage()
	remoteMsg.Target = cfacade.NewPath("", actorID)
	remoteMsg.FuncName = funcName
	remoteMsg.Args = argsBytes

	// PublishRemoteType serializes and publishes remoteMsg.
	err := cluster.PublishRemoteType(nodeType, remoteMsg)
	if err != nil {
		clog.Warnf("PublishRemoteType call fail. [nodeType = %s, actorID = %s, funcName = %s, error = %v]",
			nodeType,
			actorID,
			funcName,
			err,
		)
		return ccode.ActorPublishRemoteError
	}

	return ccode.OK
}

// PostRemote delivers message to the remote mailbox.
func (p *System) PostRemote(m *cfacade.Message) int32 {
	return p.post(m, true)
}

// PostLocal delivers message to the local mailbox.
func (p *System) PostLocal(m *cfacade.Message) int32 {
	return p.post(m, false)
}

// post delivers m to a target Actor's mailbox using the same gate as
// Actor.PostLocal/PostRemote: InitState and WorkerState are accepted (messages
// wait until OnInit returns), StopState is rejected. remote selects the remote
// mailbox instead of the local one. A rejected message is dropped and left to
// the GC. Returns a cherryCode status code.
func (p *System) post(m *cfacade.Message, isRemote bool) int32 {
	if m == nil {
		clog.Error("Message is nil.")
		return ccode.ActorMessageIsNil
	}

	targetPath := m.TargetPath()
	if targetPath == nil {
		clog.Warnf("[%s] invalid target path. [source = %s, target = %s -> %s]", GetMailboxName(isRemote), m.Source, m.Target, m.FuncName)
		return ccode.ActorPathIsNil
	}

	targetActor, found := p.GetActor(targetPath.ActorID)
	if !found {
		clog.Warnf("[%s] actor not found. [source = %s, target = %s -> %s]", GetMailboxName(isRemote), m.Source, m.Target, m.FuncName)
		return ccode.ActorNotFound
	}

	if !targetActor.canReceive() {
		return ccode.ActorStopped
	}

	if isRemote {
		return targetActor.PostRemote(m)
	}

	return targetActor.PostLocal(m)
}

// PostEvent delivers an event to subscribed actors
func (p *System) PostEvent(data cfacade.IEventData) {
	if data == nil {
		clog.Error("Event is nil.")
		return
	}

	if len(data.Name()) < 1 {
		clog.Warnf("Event name is empty. value = %v", data)
		return
	}

	valueMap, found := p.actorEventMap.Load(data.Name())
	if !found {
		return
	}

	// map[string]int64
	actorIDSMap, ok := valueMap.(*sync.Map)
	if !ok {
		return
	}

	actorIDSMap.Range(func(key, value any) bool {
		path, ok := key.(string)
		if !ok {
			return true
		}

		targetActor, found := p.GetActorWithPath(path)
		if !found {
			return true
		}

		// no set unique
		if value == nil {
			targetActor.receiveEvent(data)
			return true
		}

		uniqueID, ok := value.(int64)
		if !ok {
			clog.Warnf("UniqueID set error in actorEventMap. value = %v", value)
			return true
		}

		if uniqueID == data.UniqueID() {
			targetActor.receiveEvent(data)
		}

		return true
	})
}

func (p *System) addActorEvent(actorPath string, eventName string, uniqueID ...int64) {
	// map[string]map[string]int64 => key:eventName, value:map[actorPath]uniqueID
	value, _ := p.actorEventMap.LoadOrStore(eventName, &sync.Map{})
	eventMap := value.(*sync.Map)

	if len(uniqueID) > 0 {
		eventMap.Store(actorPath, uniqueID[0])
	} else {
		eventMap.Store(actorPath, nil) // no set unique
	}
}

func (p *System) removeActorEvent(actorPath string, eventNames ...string) {
	for _, eventName := range eventNames {
		value, found := p.actorEventMap.Load(eventName)
		if !found {
			continue
		}

		if actorIDMap, found := value.(*sync.Map); found {
			actorIDMap.Delete(actorPath)
		}
	}
}

// marshalArg serializes the argument for cross-node transfer.
func (p *System) marshalArg(arg any) ([]byte, int32) {
	if arg == nil {
		return nil, ccode.OK
	}
	bytes, err := p.App().Serializer().Marshal(arg)
	if err != nil {
		return nil, ccode.ActorMarshalError
	}
	return bytes, ccode.OK
}

// buildClusterMessage creates a Message for cross-node transfer.
// Args are serialized to []byte. The caller passes the message to the cluster
// publish/request helpers, which only read it.
func (p *System) buildClusterMessage(source, target, funcName string, arg any) (*cfacade.Message, int32) {
	argsBytes, errCode := p.marshalArg(arg)
	if ccode.IsFail(errCode) {
		return nil, errCode
	}

	msg := cfacade.GetMessage()
	msg.Source = source
	msg.Target = target
	msg.FuncName = funcName
	msg.Args = argsBytes
	return msg, ccode.OK
}
