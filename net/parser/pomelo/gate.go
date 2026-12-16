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
		panic("App is nil.")
	}

	gate := &Gate{
		app:        app,
		cmd:        NewCommand(),
		connectors: make([]cfacade.IConnector, 0),
	}

	// init command
	gate.cmd.Init(app)

	return gate
}

// Load initializes the command layer and starts all registered connectors.
func (p *Gate) Load() {
	if p.app != nil && p.app.Running() {
		clog.Warnf("[Load] Gate is already running.")
		return
	}

	if p.newAgentFunc == nil {
		panic("[Load] newAgentFunc is nil. Please call the SetNewAgentFunc(...) method add IActorHandler.")
	}

	if len(p.connectors) < 1 {
		panic("[Load] connectors is nil. Please call the AddConnector(...) method add IConnector.")
	}

	for _, connector := range p.connectors {
		connector.OnConnect(p.onConnect)
		connector.Start()
	}
}

func (p *Gate) App() cfacade.IApplication {
	return p.app
}

// AddConnector registers a connector that will be started when the parser loads.
func (p *Gate) AddConnector(connector cfacade.IConnector) {
	if p.app != nil && p.app.Running() {
		clog.Errorf("[AddConnector] Gate is already running; configuration change ignored.")
		return
	}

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
	if p.app != nil && p.app.Running() {
		clog.Errorf("[SetNewAgentFunc] Gate is already running; configuration change ignored.")
		return
	}

	p.newAgentFunc = fn
}

// onConnect creates the Agent, registers its independent actor, binds the sid and starts io.
func (p *Gate) onConnect(conn net.Conn) {
	var (
		sid             = nuid.Next()
		agentPath       = cfacade.NewPath(p.app.NodeID(), sid) // agentPath = {nodeid}.{sid}
		agent           = NewAgent(p.app, p.cmd, conn, sid, agentPath)
		newAgentHandler = p.newAgentFunc(agent)
	)

	if _, err := p.app.ActorSystem().CreateActor(string(sid), newAgentHandler); err != nil {
		clog.Warnf("Create agent actor fail. err = %v", err)
	}

	BindSID(agent)
	agent.Run()
}
