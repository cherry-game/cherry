package cherry

import (
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	cconst "github.com/cherry-game/cherry/const"
	ctime "github.com/cherry-game/cherry/extend/time"
	cutils "github.com/cherry-game/cherry/extend/utils"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cactor "github.com/cherry-game/cherry/net/actor"
	cserializer "github.com/cherry-game/cherry/net/serializer"
	cprofile "github.com/cherry-game/cherry/profile"
)

const (
	Cluster    NodeMode = 1 // cluster mode
	Standalone NodeMode = 2 // standalone mode
)

// Application lifecycle states.
const (
	appStateInit     int32 = 0 // initial state, before Startup
	appStateStarting int32 = 1 // Startup is initializing components
	appStateRunning  int32 = 2 // application is running
	appStateStopping int32 = 4 // shutdown requested; dieChan closed exactly once
	appStateStopped  int32 = 8 // application has finished shutdown
)

type (
	NodeMode byte

	Application struct {
		cfacade.INode
		isFrontend         bool                        // is frontend node
		nodeMode           NodeMode                    // node mode
		startTime          ctime.CherryTime            // application start time
		state              atomic.Int32                // lifecycle state (appStateInit etc.)
		dieChan            chan bool                   // closed when application shuts down
		onStartupFn        []func()                    // startup hooks executed after OnAfterInit
		onShutdownFn       []func()                    // shutdown hooks executed before component stop
		customComponents   []cfacade.IComponentHandler // developer-registered components (Find)
		startupComponents  []cfacade.IComponentHandler // composed by AppBuilder: SetApp/Init/OnAfterInit/OnRunning order
		shutdownComponents []cfacade.IComponentHandler // composed by AppBuilder: OnBeforeStop/OnStop order
		serializer         cfacade.ISerializer         // serializer
		discovery          cfacade.IDiscoveryComponent // discovery component
		cluster            cfacade.IClusterComponent   // cluster component
		actorSystem        *cactor.System              // actor system (also a component)
		netParser          cfacade.INetParser          // net packet parser
	}
)

// NewApp create new application instance
func NewApp(profileFilePath, nodeID string, isFrontend bool, mode NodeMode) *Application {
	node, err := cprofile.Init(profileFilePath, nodeID)
	if err != nil {
		panic(err)
	}

	return NewAppNode(node, isFrontend, mode)
}

func NewAppNode(node cfacade.INode, isFrontend bool, mode NodeMode) *Application {
	app := &Application{}
	initApplication(app, node, isFrontend, mode)
	return app
}

// initApplication initializes an Application with logger/profile setup; shared
// by NewAppNode and AppBuilder.
func initApplication(app *Application, node cfacade.INode, isFrontend bool, mode NodeMode) {
	// set logger
	clog.SetPrintLevel(clog.GetLevel(cprofile.PrintLevel()))
	clog.SetNodeLogger(node)

	// print version info
	clog.Info(cconst.GetLOGO())

	app.INode = node
	app.serializer = cserializer.NewProtobuf()
	app.isFrontend = isFrontend
	app.nodeMode = mode
	app.startTime = ctime.Now()
	app.dieChan = make(chan bool)
	app.actorSystem = cactor.NewSystem()
}

func (a *Application) IsFrontend() bool {
	return a.isFrontend
}

func (a *Application) NodeMode() NodeMode {
	return a.nodeMode
}

func (a *Application) Running() bool {
	return a.state.Load() == appStateRunning
}

func (a *Application) DieChan() chan bool {
	return a.dieChan
}

// Register adds custom components before Startup. Duplicate names are checked
// by AppBuilder when composing lifecycle lists. It is main-thread startup code:
// calls once Startup has begun or while the application is running are ignored.
func (a *Application) Register(components ...cfacade.IComponentHandler) {
	if a.state.Load() != appStateInit {
		clog.Errorf("[Register] components can only be registered before Startup.")
		return
	}

	for _, c := range components {
		if c == nil || c.Name() == "" {
			clog.Errorf("[component = %T] name is nil", c)
			return
		}
		a.customComponents = append(a.customComponents, c)
	}
}

// Find searches custom components only; system components are framework-managed.
func (a *Application) Find(name string) cfacade.IComponent {
	if name == "" {
		return nil
	}

	for _, component := range a.customComponents {
		if component != nil && component.Name() == name {
			return component
		}
	}
	return nil
}

// Remove removes a custom component by name. It is only allowed before Startup;
// builtin components are never removed.
func (a *Application) Remove(name string) cfacade.IComponent {
	if name == "" {
		return nil
	}
	if a.state.Load() != appStateInit {
		clog.Errorf("[Remove] components can only be removed before Startup.")
		return nil
	}

	for i := 0; i < len(a.customComponents); i++ {
		component := a.customComponents[i]
		if component != nil && component.Name() == name {
			a.customComponents = append(a.customComponents[:i], a.customComponents[i+1:]...)
			return component
		}
	}
	return nil
}

// All returns a copy of custom components in registration order.
func (a *Application) All() []cfacade.IComponent {
	components := make([]cfacade.IComponent, len(a.customComponents))
	for i, c := range a.customComponents {
		components[i] = c
	}
	return components
}

// OnStartup registers startup callbacks before Startup. Callbacks run after
// every component's OnAfterInit and before the application becomes running.
// Calls once Startup has begun are ignored.
func (a *Application) OnStartup(fn ...func()) {
	if a.state.Load() != appStateInit {
		clog.Errorf("[OnStartup] callbacks can only be registered before Startup.")
		return
	}
	a.onStartupFn = append(a.onStartupFn, fn...)
}

// OnShutdown registers shutdown callbacks before Startup. Calls once Startup
// has begun are ignored.
func (a *Application) OnShutdown(fn ...func()) {
	if a.state.Load() != appStateInit {
		clog.Errorf("[OnShutdown] callbacks can only be registered before Startup.")
		return
	}
	a.onShutdownFn = append(a.onShutdownFn, fn...)
}

// Startup load components before startup.
// An Application starts up once and shuts down once: Shutdown is a runtime
// manual call and is not expected to run concurrently with startup.
func (a *Application) Startup() {
	if a.state.Load() != appStateInit {
		clog.Error("Application has already started.")
		return
	}

	defer func() {
		clog.Flush()
	}()

	// Freeze component registration before running lifecycle hooks.
	a.state.Store(appStateStarting)

	clog.Info("-------------------------------------------------")
	clog.Infof("[nodeID      = %s] application is starting...", a.NodeID())
	clog.Infof("[nodeType    = %s]", a.NodeType())
	clog.Infof("[pid         = %d]", os.Getpid())
	clog.Infof("[startTime   = %s]", a.StartTime())
	clog.Infof("[profilePath = %s]", cprofile.Path())
	clog.Infof("[profileName = %s]", cprofile.Name())
	clog.Infof("[env         = %s]", cprofile.Env())
	clog.Infof("[debug       = %v]", cprofile.Debug())
	clog.Infof("[printLevel  = %s]", cprofile.PrintLevel())
	clog.Infof("[logLevel    = %s]", clog.DefaultLogger.LogLevel)
	clog.Infof("[stackLevel  = %s]", clog.DefaultLogger.StackLevel)
	clog.Infof("[writeFile   = %v]", clog.DefaultLogger.EnableWriteFile)
	clog.Infof("[serializer  = %s]", a.serializer.Name())
	clog.Info("-------------------------------------------------")

	// Set: order composed by AppBuilder
	for _, c := range a.startupComponents {
		a.setComponent(c)
	}
	clog.Info("-------------------------------------------------")

	// Init: order composed by AppBuilder
	for _, c := range a.startupComponents {
		a.initComponent(c)
	}
	clog.Info("-------------------------------------------------")

	// OnAfterInit: order composed by AppBuilder
	for _, c := range a.startupComponents {
		a.afterInitComponent(c)
	}

	// execute startup callbacks (e.g. load net packet parser)
	for _, f := range a.onStartupFn {
		f()
	}

	// set application is running
	a.state.Store(appStateRunning)

	// OnRunning: order composed by AppBuilder
	for _, c := range a.startupComponents {
		a.runningComponent(c)
	}

	clog.Info("-------------------------------------------------")
	clog.Infof("[spend time = %dms] application is running.", a.startTime.NowDiffMillisecond())
	clog.Info("-------------------------------------------------")

	sg := make(chan os.Signal, 1)
	signal.Notify(sg, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM)
	defer signal.Stop(sg)

	select {
	case <-a.dieChan:
		clog.Info("Invoke shutdown().")
	case s := <-sg:
		clog.Infof("Receive shutdown signal = %v.", s)
	}

	// stop status
	a.state.Store(appStateStopped)

	clog.Info("------- application will shutdown -------")

	if a.onShutdownFn != nil {
		for _, f := range a.onShutdownFn {
			cutils.Try(func() {
				f()
			}, func(errString string) {
				clog.Warnf("[onShutdownFn] error = %s", errString)
			})
		}
	}

	// OnBeforeStop: order composed by AppBuilder
	for _, c := range a.shutdownComponents {
		a.beforeStopComponent(c)
	}

	// OnStop: order composed by AppBuilder
	for _, c := range a.shutdownComponents {
		a.stopComponent(c)
	}

	clog.Info("------- application has been shutdown... -------")
}

// Shutdown requests shutdown once. It must be called serially from a single
// goroutine; repeated sequential calls after the first observe
// appStateStopping/appStateStopped and are ignored. It never blocks.
func (a *Application) Shutdown() {
	state := a.state.Load()
	if state == appStateStopping || state == appStateStopped {
		return
	}
	a.state.Store(appStateStopping)
	close(a.dieChan)
}

func (a *Application) Serializer() cfacade.ISerializer {
	return a.serializer
}

func (a *Application) Discovery() cfacade.IDiscovery {
	return a.discovery
}

func (a *Application) Cluster() cfacade.ICluster {
	return a.cluster
}

func (a *Application) ActorSystem() cfacade.IActorSystem {
	return a.actorSystem
}

func (p *AppBuilder) NetParser() cfacade.INetParser {
	return p.netParser
}

func (a *Application) StartTime() string {
	return a.startTime.ToDateTimeFormat()
}

// Component lifecycle hooks in execution order.

func (a *Application) setComponent(c cfacade.IComponentHandler) {
	if c == nil {
		return
	}
	c.SetApp(a)
	clog.Infof("[component = %s] is added.", c.Name())
}

func (a *Application) initComponent(c cfacade.IComponentHandler) {
	if c == nil {
		return
	}
	clog.Infof("[component = %s] -> OnInit().", c.Name())
	c.Init()
}

func (a *Application) afterInitComponent(c cfacade.IComponentHandler) {
	if c == nil {
		return
	}
	clog.Infof("[component = %s] -> OnAfterInit().", c.Name())
	c.OnAfterInit()
}

func (a *Application) runningComponent(c cfacade.IComponentHandler) {
	if c == nil {
		return
	}
	clog.Infof("[component = %s] -> OnRunning().", c.Name())
	c.OnRunning()
}

func (a *Application) beforeStopComponent(c cfacade.IComponentHandler) {
	if c == nil {
		return
	}
	cutils.Try(func() {
		clog.Infof("[component = %s] -> OnBeforeStop().", c.Name())
		c.OnBeforeStop()
	}, func(errString string) {
		clog.Warnf("[component = %s] -> OnBeforeStop(). error = %s", c.Name(), errString)
	})
}

func (a *Application) stopComponent(c cfacade.IComponentHandler) {
	cutils.Try(func() {
		clog.Infof("[component = %s] -> OnStop().", c.Name())
		c.OnStop()
	}, func(errString string) {
		clog.Warnf("[component = %s] -> OnStop(). error = %s", c.Name(), errString)
	})
}
