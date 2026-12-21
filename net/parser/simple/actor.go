package simple

import (
	"encoding/binary"
	"net"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cactor "github.com/cherry-game/cherry/net/actor"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nuid"
	"go.uber.org/zap/zapcore"
)

type (
	Actor struct {
		cactor.Base
		app            cfacade.IApplication
		agentActorID   string
		connectors     []cfacade.IConnector
		onNewAgentFunc OnNewAgentFunc
		codec          *Codec
	}

	OnNewAgentFunc func(newAgent *Agent)
)

// NewActor creates a new simple parser Actor bound to the given application.
func NewActor(app cfacade.IApplication, agentActorID string) *Actor {
	if app == nil {
		panic("App is nil.")
	}
	if agentActorID == "" {
		panic("agentActorID is empty.")
	}

	parser := &Actor{
		app:          app,
		agentActorID: agentActorID,
		connectors:   make([]cfacade.IConnector, 0),
		codec:        NewCodec(),
	}

	return parser
}

// OnInit is called before the Actor starts.
func (p *Actor) OnInit() {
	p.Remote().Register(ResponseFuncName, p.response)
}

// Load prepares the parser: creates the agent actor and binds the OnConnect
// callback of every registered connector. Listening starts later from each
// connector component's OnRunning hook.
func (p *Actor) Load() {
	if len(p.connectors) < 1 {
		panic("Connectors is nil. Please call the AddConnector(...) method add IConnector.")
	}

	// Create agent actor
	if _, errCode := p.app.ActorSystem().CreateActor(p.agentActorID, p); ccode.IsFail(errCode) {
		clog.Panicf("Create agent actor fail. errCode = %d", errCode)
	}

	for _, connector := range p.connectors {
		connector.OnConnect(p.defaultOnConnectFunc)
	}
}

// AddConnector registers a connector whose listening starts on OnRunning.
func (p *Actor) AddConnector(connector cfacade.IConnector) {
	p.connectors = append(p.connectors, connector)
}

// Connectors returns the list of registered connectors.
func (p *Actor) Connectors() []cfacade.IConnector {
	return p.connectors
}

// AddNodeRoute maps a mid (message id) to a NodeRoute for routing incoming messages.
func (p *Actor) AddNodeRoute(mid uint32, nodeRoute *NodeRoute) {
	p.codec.AddNodeRoute(mid, nodeRoute)
}

// defaultOnConnectFunc creates a child agent actor from the agent actor when a
// new connection is accepted.
func (p *Actor) defaultOnConnectFunc(conn net.Conn) {
	agent := newAgent(p.App(), p.codec, conn, nuid.Next(), p.Path().String())

	if p.onNewAgentFunc != nil {
		p.onNewAgentFunc(agent)
	}

	BindSID(agent)
	agent.Run()
}

// SetOnNewAgent sets the callback that is invoked when a new agent connection is established.
func (p *Actor) SetOnNewAgent(fn OnNewAgentFunc) {
	p.onNewAgentFunc = fn
}

// SetHeartbeatTime sets the heartbeat interval for agent connections.
// Values less than 1 second are ignored.
func (p *Actor) SetHeartbeatTime(t time.Duration) {
	p.codec.SetHeartbeatTime(t)
}

// SetWriteBacklog sets the size of the write and pending channel buffers.
// Values less than or equal to 0 are ignored.
func (p *Actor) SetWriteBacklog(backlog int) {
	p.codec.SetWriteBacklog(backlog)
}

// SetMaxDataLength sets the maximum allowed data payload size in bytes.
// A zero size is ignored.
func (p *Actor) SetMaxDataLength(size uint32) {
	p.codec.SetMaxDataLength(size)
}

// SetEndian sets the byte order used for encoding/decoding message headers.
func (p *Actor) SetEndian(e binary.ByteOrder) {
	p.codec.SetEndian(e)
}

// SetOnDataRoute sets the callback that handles routing of incoming data messages.
func (p *Actor) SetOnDataRoute(fn DataRouteFunc) {
	p.codec.SetOnDataRoute(fn)
}

func (p *Actor) response(rsp *cproto.PomeloResponse) {
	agent, found := GetAgentWithSID(rsp.Sid)
	if !found {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Debugf("Not found agent. [rsp = %+v]", rsp)
		}
		return
	}

	agent.Response(rsp.Mid, rsp.Data)
}
