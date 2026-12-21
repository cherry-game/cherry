package cherry

import (
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cactor "github.com/cherry-game/cherry/net/actor"
	ccluster "github.com/cherry-game/cherry/net/cluster"
	cdiscovery "github.com/cherry-game/cherry/net/discovery"
	cprofile "github.com/cherry-game/cherry/profile"
)

type AppBuilder struct {
	Application
}

func Configure(profileFilePath, nodeID string, isFrontend bool, mode NodeMode) *AppBuilder {
	node, err := cprofile.Init(profileFilePath, nodeID)
	if err != nil {
		panic(err)
	}

	return ConfigureNode(node, isFrontend, mode)
}

func ConfigureNode(node cfacade.INode, isFrontend bool, mode NodeMode) *AppBuilder {
	builder := &AppBuilder{}
	initApplication(&builder.Application, node, isFrontend, mode)
	return builder
}

func (p *AppBuilder) Startup() {
	if p.NodeMode() == Cluster {
		if p.cluster == nil {
			// Set default nats cluster
			p.cluster = ccluster.New()
		}

		// Obtain the discovery service according to the configured mode
		p.discovery = cdiscovery.New()
	}

	// Compose component order for each lifecycle stage
	p.composeComponents()

	// Load the net packet parser after components OnAfterInit.
	if p.isFrontend {
		p.OnStartup(p.loadNetParser)
	}

	// startup
	p.Application.Startup()
}

// loadNetParser loads the frontend net parser after components OnAfterInit.
func (p *AppBuilder) loadNetParser() {
	if p.netParser == nil {
		clog.Panic("net packet parser is nil.")
	}
	p.netParser.Load()
}

// composeComponents builds the ordered component lists executed by Application.
// Startup order (Set/Init/OnAfterInit/OnRunning):
// cluster -> discovery -> custom -> actorSystem -> parser connectors
// (actorSystem creates AddActors actors after custom components; its time wheel
// starts in Set, before the Init phase begins).
// Shutdown order:
// parser connectors -> actorSystem -> custom -> discovery -> cluster.
func (p *AppBuilder) composeComponents() {
	connectors := p.parserConnectors()

	// Startup: cluster -> discovery -> custom -> actorSystem -> connectors.
	p.startupComponents = nil
	p.addStartupComponents(p.cluster, p.discovery)
	p.addStartupComponents(p.customComponents...)
	p.addStartupComponents(p.actorSystem)
	p.addStartupComponents(connectors...)

	// Shutdown: connectors -> actorSystem -> custom -> discovery -> cluster.
	p.shutdownComponents = nil
	p.addShutdownComponents(connectors...)
	p.addShutdownComponents(p.actorSystem)
	p.addShutdownComponents(p.customComponents...)
	p.addShutdownComponents(p.discovery, p.cluster)
}

func (p *AppBuilder) addStartupComponents(components ...cfacade.IComponentHandler) {
	for _, c := range components {
		p.startupComponents = appendUniqueComponent(p.startupComponents, c)
	}
}

func (p *AppBuilder) addShutdownComponents(components ...cfacade.IComponentHandler) {
	for _, c := range components {
		p.shutdownComponents = appendUniqueComponent(p.shutdownComponents, c)
	}
}

// appendUniqueComponent appends c when its name is valid and unused.
func appendUniqueComponent(components []cfacade.IComponentHandler, c cfacade.IComponentHandler) []cfacade.IComponentHandler {
	if c == nil {
		return components
	}
	name := c.Name()
	if name == "" {
		clog.Errorf("[component = %T] name is nil", c)
		return components
	}
	for _, existing := range components {
		if existing != nil && existing.Name() == name {
			clog.Panicf("[component name = %s] is duplicate.", name)
		}
	}
	return append(components, c)
}

// parserConnectors returns parser connectors as components.
func (p *AppBuilder) parserConnectors() []cfacade.IComponentHandler {
	if p.netParser == nil {
		return nil
	}

	connectors := p.netParser.Connectors()
	components := make([]cfacade.IComponentHandler, len(connectors))
	for i, connector := range connectors {
		components[i] = connector
	}
	return components
}

func (p *AppBuilder) AddActors(actors ...cfacade.IActorHandler) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[AddActors] can only be called before Startup.")
		return
	}

	p.actorSystem.Add(actors...)
}

func (p *AppBuilder) SetSerializer(serializer cfacade.ISerializer) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[SetSerializer] can only be called before Startup.")
		return
	}
	if serializer == nil {
		return
	}

	p.serializer = serializer
}

func (p *AppBuilder) SetDiscovery(discovery cfacade.IDiscoveryComponent) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[SetDiscovery] can only be called before Startup.")
		return
	}
	if discovery == nil {
		return
	}

	cdiscovery.Register(discovery)
}

func (p *AppBuilder) SetCluster(cluster cfacade.IClusterComponent) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[SetCluster] can only be called before Startup.")
		return
	}
	if cluster == nil {
		return
	}

	p.cluster = cluster
}

func (p *AppBuilder) SetNetParser(netParser cfacade.INetParser) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[SetNetParser] can only be called before Startup.")
		return
	}
	if netParser == nil {
		return
	}

	p.netParser = netParser
}

// SetActorOptions applies actor system options. Call it before Startup();
// time-wheel options (tick/hint) only take effect before the system starts.
func (p *AppBuilder) SetActorOptions(opts ...cactor.Option) {
	if p.state.Load() != appStateInit {
		clog.Errorf("[SetActorOptions] can only be called before Startup.")
		return
	}

	for _, opt := range opts {
		if opt != nil {
			opt(p.actorSystem)
		}
	}
}
