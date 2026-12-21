package pomelo

import (
	"net"

	ccode "github.com/cherry-game/cherry/code"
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

	return &Gate{
		app: app,
		cmd: NewCommand(),
		newAgentFunc: func(agent *Agent) cfacade.IActorHandler {
			return NewAgentActor(agent)
		},
		connectors: make([]cfacade.IConnector, 0),
	}
}

// Load initializes the command layer and binds the OnConnect callback of every
// registered connector. Listening starts later, when each connector component's
// OnRunning hook runs. The command is initialized here so the handshake packet
// and default packet handlers reflect the final configuration set before Load.
func (p *Gate) Load() {
	if p.app != nil && p.app.Running() {
		clog.Warnf("Gate is already running.")
		return
	}

	if p.app == nil {
		panic("App is nil. Please call SetApp or use NewGate.")
	}

	// Defensive guard for a Gate constructed directly instead of via NewGate.
	if p.newAgentFunc == nil {
		panic("New agent function is nil. Please call the SetNewAgentFunc(...) method add IActorHandler.")
	}

	if len(p.connectors) < 1 {
		panic("Connectors is nil. Please call the AddConnector(...) method add IConnector.")
	}

	if p.cmd == nil {
		p.cmd = NewCommand()
	}
	p.cmd.Init(p.app)

	for _, connector := range p.connectors {
		connector.OnConnect(p.onConnect)
	}
}

func (p *Gate) App() cfacade.IApplication {
	return p.app
}

// SetApp injects the Application when composing Gate instead of using NewGate.
// Call it before Gate.Load(); a nil app is ignored, and changes after the
// application is running are ignored.
func (p *Gate) SetApp(app cfacade.IApplication) {
	if app == nil {
		return
	}
	if p.app != nil && p.app.Running() {
		clog.Errorf("Gate is already running; configuration change ignored.")
		return
	}

	p.app = app
}

// AddConnector registers a connector that will be started when the parser loads.
func (p *Gate) AddConnector(connector cfacade.IConnector) {
	if p.app != nil && p.app.Running() {
		clog.Errorf("Gate is already running; configuration change ignored.")
		return
	}

	p.connectors = append(p.connectors, connector)
}

// Connectors returns the list of registered connectors.
func (p *Gate) Connectors() []cfacade.IConnector {
	return p.connectors
}

// Command returns the protocol config, for building custom Agents.
// It is initialized by Gate.Load(); configure it before Load via SetCommand or
// Command().Set*, and treat it as immutable once Load starts.
func (p *Gate) Command() *Command {
	return p.cmd
}

// SetCommand replaces the default Command with a pre-configured instance.
// cmd must be created with NewCommand() and configured before passing it in;
// a zero-value &Command{} is invalid and will panic during Init because its
// maps are nil. Configure it before Gate.Load(); the command is immutable once
// Load starts. A nil command is ignored, and changes after the application is
// running are ignored.
func (p *Gate) SetCommand(cmd *Command) {
	if cmd == nil {
		return
	}
	if p.app != nil && p.app.Running() {
		clog.Errorf("Gate is already running; configuration change ignored.")
		return
	}

	p.cmd = cmd
}

// SetNewAgentFunc overrides the per-connection agent actor factory.
// The default is NewAgentActor; business can return its own subclass of AgentActor.
// Call it before Gate.Load() to replace the default.
func (p *Gate) SetNewAgentFunc(fn func(agent *Agent) cfacade.IActorHandler) {
	if p.app != nil && p.app.Running() {
		clog.Errorf("Gate is already running; configuration change ignored.")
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

	if _, errCode := p.app.ActorSystem().CreateActor(sid, newAgentHandler); ccode.IsFail(errCode) {
		clog.Warnf("Create agent actor fail. errCode = %d", errCode)
		if closeErr := conn.Close(); closeErr != nil {
			clog.Warnf("Close agent conn fail. sid = %s, err = %v", sid, closeErr)
		}
		return
	}

	BindSID(agent)
	agent.Run()
}
