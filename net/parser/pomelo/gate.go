package pomelo

import (
	"net"

	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	"github.com/nats-io/nuid"
)

// Gate assembles the pomelo frontend: it owns the protocol config and connectors,
// and creates an independent agent actor (AgentActor by default) per connection.
// It is not an actor itself, so downlink messages reach the agent actor directly.
type (
	Gate struct {
		app          cfacade.IApplication
		cmd          *Command
		connectors   []cfacade.IConnector
		newAgentFunc func(agent *Agent) cfacade.IActorHandler
	}
)

// NewGate creates a pomelo frontend bound to the given application.
func NewGate(app cfacade.IApplication) *Gate {
	if app == nil {
		panic("app is nil.")
	}

	return &Gate{
		app:        app,
		cmd:        NewCommand(),
		connectors: make([]cfacade.IConnector, 0),
	}
}

// Load initializes the command layer and starts all registered connectors.
func (p *Gate) Load(app cfacade.IApplication) {
	if len(p.connectors) < 1 {
		panic("connectors is nil. Please call the AddConnector(...) method add IConnector.")
	}

	p.app = app
	p.cmd.Init(app)

	for _, connector := range p.connectors {
		connector.OnConnect(p.onConnect)
		go connector.Start()
	}
}

func (p *Gate) App() cfacade.IApplication {
	return p.app
}

// AddConnector registers a connector that will be started when the parser loads.
func (p *Gate) AddConnector(connector cfacade.IConnector) {
	p.connectors = append(p.connectors, connector)
}

// Connectors returns the list of registered connectors.
func (p *Gate) Connectors() []cfacade.IConnector {
	return p.connectors
}

// Command returns the protocol config, for building custom Agents.
func (p *Gate) Command() *Command {
	return p.cmd
}

// SetNewAgentFunc sets the per-connection agent actor factory (AgentActor by default).
// Business can return its own subclass of AgentActor.
func (p *Gate) SetNewAgentFunc(fn func(agent *Agent) cfacade.IActorHandler) {
	p.newAgentFunc = fn
}

// onConnect creates the Agent, registers its independent actor, binds the sid and starts io.
func (p *Gate) onConnect(conn net.Conn) {
	sid := nuid.Next()
	agentPath := cfacade.NewPath(p.app.NodeID(), sid) // agentPath = {nodeid}.{sid}
	agent := NewAgent(p.app, conn, sid, agentPath, p.cmd)

	var handler cfacade.IActorHandler
	if p.newAgentFunc != nil {
		handler = p.newAgentFunc(agent)
	} else {
		handler = NewAgentActor(agent)
	}

	if _, err := p.app.ActorSystem().CreateActor(string(sid), handler); err != nil {
		clog.Warnf("Create agent actor fail. err = %v", err)
	}

	BindSID(agent)
	agent.Run()
}
