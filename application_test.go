package cherry

import (
	ccode "github.com/cherry-game/cherry/code"
	ctime "github.com/cherry-game/cherry/extend/time"
	cfacade "github.com/cherry-game/cherry/facade"
	cactor "github.com/cherry-game/cherry/net/actor"
	cserializer "github.com/cherry-game/cherry/net/serializer"
	cprofile "github.com/cherry-game/cherry/profile"
	"sync"
	"testing"
	"time"
)

type orderComponent struct {
	cfacade.ComponentBase
	name       string
	record     func(string)
	runningCh  chan struct{}
	afterInitF func()
	runningF   func()
}

func newOrderComponent(name string, record func(string), runningCh chan struct{}) *orderComponent {
	return &orderComponent{name: name, record: record, runningCh: runningCh}
}

func (p *orderComponent) Name() string { return p.name }

func (p *orderComponent) SetApp(app cfacade.IApplication) {
	p.record(p.name + ":set")
	p.ComponentBase.SetApp(app)
}

func (p *orderComponent) Init()         { p.record(p.name + ":init") }
func (p *orderComponent) OnAfterInit()  { p.record(p.name + ":after-init"); p.notifyAfterInit() }
func (p *orderComponent) OnBeforeStop() { p.record(p.name + ":before-stop") }
func (p *orderComponent) OnStop()       { p.record(p.name + ":stop") }
func (p *orderComponent) OnRunning() {
	p.record(p.name + ":running")
	if p.runningCh != nil {
		close(p.runningCh)
	}
	if p.runningF != nil {
		p.runningF()
	}
}

func (p *orderComponent) notifyAfterInit() {
	if p.afterInitF != nil {
		p.afterInitF()
	}
}

// testClusterComponent is a builtin cluster component stub recording lifecycle events.
type testClusterComponent struct {
	orderComponent
}

func (p *testClusterComponent) Mode() string                                { return "test-cluster" }
func (p *testClusterComponent) PublishLocal(string, *cfacade.Message) error { return nil }
func (p *testClusterComponent) PublishRemote(string, *cfacade.Message) error {
	return nil
}
func (p *testClusterComponent) PublishRemoteType(string, *cfacade.Message) error { return nil }
func (p *testClusterComponent) RequestRemote(string, *cfacade.Message, ...time.Duration) ([]byte, error) {
	return nil, nil
}
func (p *testClusterComponent) RequestSync(string, []byte, ...time.Duration) ([]byte, error) {
	return nil, nil
}
func (p *testClusterComponent) RequestReply(string, string, []byte) error { return nil }
func (p *testClusterComponent) RawPublish(string, []byte) error           { return nil }
func (p *testClusterComponent) RawRequest(string, []byte, ...time.Duration) ([]byte, error) {
	return nil, nil
}

// testDiscoveryComponent is a builtin discovery component stub recording lifecycle events.
type testDiscoveryComponent struct {
	orderComponent
}

func (p *testDiscoveryComponent) Mode() string                    { return "test-discovery" }
func (p *testDiscoveryComponent) Map() map[string]cfacade.IMember { return nil }
func (p *testDiscoveryComponent) ListByType(string, ...string) []cfacade.IMember {
	return nil
}
func (p *testDiscoveryComponent) Random(string) (cfacade.IMember, bool)    { return nil, false }
func (p *testDiscoveryComponent) GetMember(string) (cfacade.IMember, bool) { return nil, false }
func (p *testDiscoveryComponent) UpdateSetting(string, string)             {}
func (p *testDiscoveryComponent) UpdateSettings(map[string]string)         {}
func (p *testDiscoveryComponent) OnAddMember(cfacade.MemberListener)       {}
func (p *testDiscoveryComponent) OnUpdateMember(cfacade.MemberListener)    {}
func (p *testDiscoveryComponent) OnRemoveMember(cfacade.MemberListener)    {}
func (p *testDiscoveryComponent) OnConnect(cfacade.ConnectListener)        {}
func (p *testDiscoveryComponent) OnDisconnect(cfacade.DisconnectListener)  {}
func (p *testDiscoveryComponent) OnReconnect(cfacade.ReconnectListener)    {}

type stopOrderActor struct {
	cactor.Base
	record func(string)
}

func (p *stopOrderActor) AliasID() string { return "stop_order_actor" }

func (p *stopOrderActor) OnStop() {
	p.record("actor:stop")
}

func assertEvents(t *testing.T, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("unexpected events: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q (all events: %v)", i, got[i], want[i], got)
		}
	}
}

// TestApplicationComponents_GroupsAndLookup verifies that Find, All and Remove
// only operate on custom components.
func TestApplicationComponents_GroupsAndLookup(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application
	record := func(string) {}

	app.cluster = &testClusterComponent{orderComponent{name: "cluster_component", record: record}}
	app.discovery = &testDiscoveryComponent{orderComponent{name: "discovery_component", record: record}}
	app.actorSystem = cactor.NewSystem()

	cus1 := newOrderComponent("cus1", record, nil)
	cus2 := newOrderComponent("cus2", record, nil)

	// AppBuilder composes lifecycle lists.
	builder.Register(cus1, cus2)
	builder.composeComponents()

	if app.Find("cluster_component") != nil || app.Find("discovery_component") != nil || app.Find("actor_component") != nil {
		t.Fatal("Find must not return builtin components")
	}
	if app.Find("cus1") != cus1 || app.Find("cus2") != cus2 {
		t.Fatal("Find should return custom components")
	}
	if app.Find("") != nil || app.Find("missing") != nil {
		t.Fatal("Find should return nil for empty or unknown names")
	}

	all := app.All()
	if len(all) != 2 || all[0] != cus1 || all[1] != cus2 {
		t.Fatalf("All should return custom components in order, got %d items", len(all))
	}
	all[0] = nil
	if app.Find("cus1") != cus1 {
		t.Fatal("mutating All result must not affect internal component list")
	}
	all = app.All()
	if len(all) != 2 || all[0] != cus1 || all[1] != cus2 {
		t.Fatalf("mutating All result must not affect internal order, got %d items", len(all))
	}

	// Nil and empty names are rejected by Register.
	app.Register(nil)
	app.Register(newOrderComponent("", record, nil))
	if got := len(app.All()); got != 2 {
		t.Fatalf("rejected components changed custom count to %d, want 2", got)
	}

	// A valid custom component registers successfully.
	cus3 := newOrderComponent("cus3", record, nil)
	app.Register(cus3)
	if app.Find("cus3") != cus3 {
		t.Fatal("Register should add valid custom component")
	}
	all = app.All()
	if len(all) != 3 || all[0] != cus1 || all[1] != cus2 || all[2] != cus3 {
		t.Fatalf("unexpected custom components after Register: %d items", len(all))
	}

	// Remove never touches builtin components.
	if app.Remove("cluster_component") != nil || app.Remove("discovery_component") != nil || app.Remove("actor_component") != nil {
		t.Fatal("Remove must not remove builtin components")
	}
	if app.cluster == nil || app.discovery == nil || app.actorSystem == nil {
		t.Fatal("Remove must keep builtin components intact")
	}

	if app.Remove("cus2") != cus2 {
		t.Fatal("Remove should remove from custom components")
	}
	if app.Remove("missing") != nil || app.Remove("") != nil {
		t.Fatal("Remove of unknown or empty name should return nil")
	}

	all = app.All()
	if len(all) != 2 || all[0] != cus1 || all[1] != cus3 {
		t.Fatalf("unexpected custom components after Remove: %d items", len(all))
	}
}

// TestComposeComponents_DuplicatePanics verifies duplicate component names
// panic during AppBuilder composition.
func TestComposeComponents_DuplicatePanics(t *testing.T) {
	record := func(string) {}
	cases := []struct {
		name  string
		setup func(builder *AppBuilder)
	}{
		{
			name: "builtin name",
			setup: func(builder *AppBuilder) {
				builder.cluster = &testClusterComponent{orderComponent{name: "cluster_component", record: record}}
				builder.Register(newOrderComponent("cluster_component", record, nil))
			},
		},
		{
			name: "custom duplicate",
			setup: func(builder *AppBuilder) {
				builder.Register(
					newOrderComponent("dup", record, nil),
					newOrderComponent("dup", record, nil),
				)
			},
		},
		{
			name: "actorSystem name",
			setup: func(builder *AppBuilder) {
				builder.actorSystem = cactor.NewSystem()
				builder.Register(newOrderComponent("actor_component", record, nil))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			builder := newTestBuilder(Standalone)
			tc.setup(builder)
			defer func() {
				if recover() == nil {
					t.Fatal("expected panic for duplicate component name")
				}
			}()
			builder.composeComponents()
		})
	}
}

// testConnector is a minimal IConnector recording component lifecycle events.
type testConnector struct {
	cfacade.ComponentBase
	name   string
	record func(string)
}

func (p *testConnector) Name() string { return p.name }
func (p *testConnector) SetApp(app cfacade.IApplication) {
	p.record(p.name + ":set")
	p.ComponentBase.SetApp(app)
}
func (p *testConnector) Init()         { p.record(p.name + ":init") }
func (p *testConnector) OnAfterInit()  { p.record(p.name + ":after-init") }
func (p *testConnector) OnRunning()    { p.record(p.name + ":running") }
func (p *testConnector) OnBeforeStop() { p.record(p.name + ":before-stop") }
func (p *testConnector) OnStop()       { p.record(p.name + ":stop") }
func (p *testConnector) OnConnect(cfacade.OnConnectFunc) {
}

type testNetParser struct {
	connectors []cfacade.IConnector
}

func (p *testNetParser) Load() {}
func (p *testNetParser) AddConnector(connector cfacade.IConnector) {
	p.connectors = append(p.connectors, connector)
}
func (p *testNetParser) Connectors() []cfacade.IConnector { return p.connectors }

// TestStartup_LifecycleOrder verifies the fixed framework-managed lifecycle order:
//
//	Set/Init/OnRunning: cluster -> discovery -> actorSystem -> custom -> connectors
//	OnAfterInit:        cluster -> discovery -> custom -> actorSystem -> connectors
//	OnBeforeStop/OnStop: connectors -> actorSystem -> custom -> discovery -> cluster
func TestStartup_LifecycleOrder(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application
	app.isFrontend = true

	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}

	app.actorSystem = cactor.NewSystem()
	app.actorSystem.Add(&stopOrderActor{record: record})
	app.cluster = &testClusterComponent{orderComponent{name: "cluster_component", record: record}}
	app.discovery = &testDiscoveryComponent{orderComponent{name: "discovery_component", record: record}}

	runningCh := make(chan struct{})

	var (
		actorExistsAtAfterInit bool
		actorExistsAtRunning   bool
	)
	cus1 := newOrderComponent("cus1", record, nil)
	cus1.afterInitF = func() {
		_, actorExistsAtAfterInit = app.actorSystem.GetActor("stop_order_actor")
	}
	cus2 := newOrderComponent("cus2", record, runningCh)
	cus2.runningF = func() {
		_, actorExistsAtRunning = app.actorSystem.GetActor("stop_order_actor")
	}
	conn := &testConnector{name: "conn1", record: record}
	parser := &testNetParser{connectors: []cfacade.IConnector{conn}}

	app.Register(cus1, cus2)
	app.netParser = parser
	app.OnStartup(func() {
		record("on-startup")
	})

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-runningCh:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return after Shutdown")
	}

	mu.Lock()
	defer mu.Unlock()

	// AddActors actors are created by actorSystem.OnAfterInit after custom
	// components have been initialized.
	if actorExistsAtAfterInit {
		t.Fatal("AddActors actor should not exist during custom OnAfterInit")
	}
	if !actorExistsAtRunning {
		t.Fatal("AddActors actor should exist during OnRunning")
	}

	want := []string{
		"cluster_component:set", "discovery_component:set", "cus1:set", "cus2:set", "conn1:set",
		"cluster_component:init", "discovery_component:init", "cus1:init", "cus2:init", "conn1:init",
		"cluster_component:after-init", "discovery_component:after-init", "cus1:after-init", "cus2:after-init", "conn1:after-init",
		"on-startup",
		"cluster_component:running", "discovery_component:running", "cus1:running", "cus2:running", "conn1:running",
		"conn1:before-stop", "cus1:before-stop", "cus2:before-stop", "discovery_component:before-stop", "cluster_component:before-stop",
		"conn1:stop", "actor:stop", "cus1:stop", "cus2:stop", "discovery_component:stop", "cluster_component:stop",
	}
	assertEvents(t, events, want)
}

// TestComposeComponents_ParserConnectorDuplicatePanics verifies a connector
// whose name conflicts with another component panics during composition.
func TestComposeComponents_ParserConnectorDuplicatePanics(t *testing.T) {
	builder := newTestBuilder(Standalone)
	record := func(string) {}

	cus := newOrderComponent("dup_conn", record, nil)
	conn := &testConnector{name: "dup_conn", record: record}
	builder.Register(cus)
	builder.netParser = &testNetParser{connectors: []cfacade.IConnector{conn}}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for duplicate connector name")
		}
	}()

	builder.composeComponents()
}

// TestRemoveBuiltinComponent_StillRunsLifecycle verifies that attempting to
// remove a builtin component by name leaves it in the framework lifecycle.
func TestRemoveBuiltinComponent_StillRunsLifecycle(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application

	var mu sync.Mutex
	var events []string
	record := func(e string) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}

	runningCh := make(chan struct{})
	app.cluster = &testClusterComponent{orderComponent{name: "cluster_component", record: record}}
	cus1 := newOrderComponent("cus1", record, runningCh)

	app.Register(cus1)

	if app.Remove("cluster_component") != nil {
		t.Fatal("Remove must not remove builtin component")
	}

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-runningCh:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return after Shutdown")
	}

	mu.Lock()
	defer mu.Unlock()

	want := []string{
		"cluster_component:set", "cus1:set",
		"cluster_component:init", "cus1:init",
		"cluster_component:after-init", "cus1:after-init",
		"cluster_component:running", "cus1:running",
		"cus1:before-stop", "cluster_component:before-stop",
		"cus1:stop", "cluster_component:stop",
	}
	assertEvents(t, events, want)
}

// earlyTimerActor adds a timer in OnInit, which requires the actor system's
// time wheel to be started before the actor is created.
type earlyTimerActor struct {
	cactor.Base
	timerFired chan struct{}
	stopped    chan struct{}
}

func (p *earlyTimerActor) AliasID() string { return "early_timer_actor" }

func (p *earlyTimerActor) OnInit() {
	p.Timer().AddOnce(20*time.Millisecond, func() {
		select {
		case p.timerFired <- struct{}{}:
		default:
		}
	})
}

func (p *earlyTimerActor) OnStop() { close(p.stopped) }

// earlyActorComponent creates an Actor in Init to reproduce the startup order
// where custom components are initialized after actorSystem's time wheel starts.
type earlyActorComponent struct {
	cfacade.ComponentBase
	name      string
	runningCh chan struct{}
	createFn  func(app cfacade.IApplication)
}

func (p *earlyActorComponent) Name() string { return p.name }
func (p *earlyActorComponent) Init()        { p.createFn(p.App()) }
func (p *earlyActorComponent) OnRunning()   { close(p.runningCh) }

// TestStartup_CustomInitCreateActorStartsWithTimeWheel verifies that a custom
// component can create an Actor (and add a timer in its OnInit) during Init,
// because actorSystem is attached and its time wheel starts before custom
// components.
func TestStartup_CustomInitCreateActorStartsWithTimeWheel(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application
	app.actorSystem = cactor.NewSystem()

	runningCh := make(chan struct{})
	timerFired := make(chan struct{}, 1)
	actorStopped := make(chan struct{})

	var mu sync.Mutex
	var createErrCode int32
	var createdActor *cactor.Actor

	custom := &earlyActorComponent{
		name:      "early_actor_creator",
		runningCh: runningCh,
		createFn: func(app cfacade.IApplication) {
			ia, errCode := app.ActorSystem().CreateActor("early_timer_actor", &earlyTimerActor{
				timerFired: timerFired,
				stopped:    actorStopped,
			})
			mu.Lock()
			createErrCode = errCode
			if actor, ok := ia.(*cactor.Actor); ok {
				createdActor = actor
			}
			mu.Unlock()
		},
	}
	app.Register(custom)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	defer func() {
		app.Shutdown()
		select {
		case <-done:
		case <-time.After(shutdownTestTimeout):
		}
	}()

	select {
	case <-runningCh:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	mu.Lock()
	errCode := createErrCode
	actor := createdActor
	mu.Unlock()

	if ccode.IsFail(errCode) {
		t.Fatalf("CreateActor in custom Init failed: errCode = %d", errCode)
	}
	if actor == nil {
		t.Fatal("CreateActor in custom Init returned no *Actor")
	}

	deadline := time.After(shutdownTestTimeout)
	for actor.State() != cactor.WorkerState {
		select {
		case <-time.After(time.Millisecond):
		case <-deadline:
			t.Fatalf("actor state = %d, want WorkerState", actor.State())
		}
	}

	select {
	case <-timerFired:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("timer added in actor OnInit did not fire")
	}

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return after Shutdown")
	}

	select {
	case <-actorStopped:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("actor OnStop was not called")
	}
}

type registerExtraComponent struct {
	cfacade.ComponentBase
	name          string
	initCalled    bool
	runningCalled bool
}

func (p *registerExtraComponent) Name() string { return p.name }
func (p *registerExtraComponent) Init()        { p.initCalled = true }
func (p *registerExtraComponent) OnRunning()   { p.runningCalled = true }

type registerDuringInitComponent struct {
	cfacade.ComponentBase
	name      string
	extra     cfacade.IComponentHandler
	runningCh chan struct{}
}

func (p *registerDuringInitComponent) Name() string { return p.name }

func (p *registerDuringInitComponent) Init() {
	p.App().Register(p.extra)
}

func (p *registerDuringInitComponent) OnRunning() {
	close(p.runningCh)
}

// TestRegisterRejectedAfterStartupBegins verifies that components registered
// once Startup has begun (e.g. during Init) are rejected instead of joining
// with a partial lifecycle.
func TestRegisterRejectedAfterStartupBegins(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application

	extra := &registerExtraComponent{name: "extra"}
	comp := &registerDuringInitComponent{
		name:      "comp",
		extra:     extra,
		runningCh: make(chan struct{}),
	}
	app.Register(comp)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-comp.runningCh:
	case <-time.After(2 * time.Second):
		t.Fatal("OnRunning was not called")
	}

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Startup did not return after Shutdown")
	}

	if app.Find(extra.Name()) != nil {
		t.Fatal("component registered during Init should be rejected")
	}
	if extra.initCalled || extra.runningCalled {
		t.Fatal("late-registered component must not run lifecycle hooks")
	}

	app.Register(&registerExtraComponent{name: "after"})
	if app.Find("after") != nil {
		t.Fatal("component registered after Startup should be rejected")
	}

	if app.Remove("comp") != nil {
		t.Fatal("component removed after Startup should be rejected")
	}
	if app.Find("comp") == nil {
		t.Fatal("component should remain registered after rejected Remove")
	}

	app.OnShutdown(func() {})
	if len(app.onShutdownFn) != 0 {
		t.Fatal("OnShutdown called after Startup should be rejected")
	}

	app.OnStartup(func() {})
	if len(app.onStartupFn) != 0 {
		t.Fatal("OnStartup called after Startup should be rejected")
	}

	builder.SetCluster(&testClusterComponent{})
	if builder.cluster != nil {
		t.Fatal("SetCluster after Startup should be rejected")
	}
	builder.SetNetParser(&testNetParser{})
	if builder.netParser != nil {
		t.Fatal("SetNetParser after Startup should be rejected")
	}
}

// testNode is a minimal cfacade.INode for application lifecycle tests.
type testNode struct{}

func (testNode) NodeID() string                { return "test-node" }
func (testNode) NodeType() string              { return "game" }
func (testNode) Address() string               { return "" }
func (testNode) Settings() cfacade.ProfileJSON { return nil }
func (testNode) Enabled() bool                 { return true }

// newTestBuilder builds an AppBuilder with a minimal Application, bypassing
// NewApp's profile-backed logger setup.
func newTestBuilder(mode NodeMode) *AppBuilder {
	builder := &AppBuilder{}
	builder.Application.INode = testNode{}
	builder.Application.serializer = cserializer.NewProtobuf()
	builder.Application.nodeMode = mode
	builder.Application.startTime = ctime.Now()
	builder.Application.dieChan = make(chan bool)
	builder.Application.actorSystem = cactor.NewSystem()
	return builder
}

// recorderComponent records lifecycle events for OnRunning tests.
type recorderComponent struct {
	cfacade.ComponentBase
	name    string
	mu      *sync.Mutex
	events  *[]string
	running *bool
	sig     chan struct{}
}

func (c *recorderComponent) Name() string {
	return c.name
}

func (c *recorderComponent) Init() {
	c.record("init")
}

func (c *recorderComponent) OnAfterInit() {
	c.record("after-init")
}

func (c *recorderComponent) OnRunning() {
	c.record("running")
	c.mu.Lock()
	*c.running = c.App().Running()
	c.mu.Unlock()
	c.sig <- struct{}{}
}

func (c *recorderComponent) record(stage string) {
	c.mu.Lock()
	*c.events = append(*c.events, c.name+":"+stage)
	c.mu.Unlock()
}

// TestOnRunning_AfterRunningInOrder verifies that OnRunning runs after all
// Init/OnAfterInit hooks, is invoked in registration order, and observes a
// running application.
func TestOnRunning_AfterRunningInOrder(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application

	var mu sync.Mutex
	var events []string
	running := false
	sig := make(chan struct{}, 2)

	app.Register(
		&recorderComponent{name: "c1", mu: &mu, events: &events, running: &running, sig: sig},
		&recorderComponent{name: "c2", mu: &mu, events: &events, running: &running, sig: sig},
	)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-sig:
		case <-time.After(2 * time.Second):
			t.Fatal("OnRunning was not called")
		}
	}

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Startup did not return after Shutdown")
	}

	mu.Lock()
	defer mu.Unlock()

	expected := []string{
		"c1:init", "c2:init",
		"c1:after-init", "c2:after-init",
		"c1:running", "c2:running",
	}
	if len(events) != len(expected) {
		t.Fatalf("unexpected lifecycle events: %v", events)
	}
	for i := range expected {
		if events[i] != expected[i] {
			t.Fatalf("unexpected lifecycle event at %d: expected %q, got %q", i, expected[i], events[i])
		}
	}

	if !running {
		t.Fatal("OnRunning observed a non-running application")
	}
}

const shutdownTestTimeout = 5 * time.Second

// shutdownTestNode is a minimal cfacade.INode with valid settings for NewAppNode.
type shutdownTestNode struct{}

func (shutdownTestNode) NodeID() string   { return "shutdown-test-node" }
func (shutdownTestNode) NodeType() string { return "game" }
func (shutdownTestNode) Address() string  { return "" }
func (shutdownTestNode) Settings() cfacade.ProfileJSON {
	return cprofile.Wrap(map[string]any{})
}
func (shutdownTestNode) Enabled() bool { return true }

type shutdownSignalComponent struct {
	cfacade.ComponentBase
	runningCh chan struct{}
}

func (p *shutdownSignalComponent) Name() string { return "shutdown_signal" }

func (p *shutdownSignalComponent) OnRunning() {
	close(p.runningCh)
}

// TestShutdown_RepeatedSequentialCallsIgnored verifies the first Shutdown
// closes dieChan and later sequential Shutdown calls return promptly without
// panicking or re-closing the channel.
func TestShutdown_RepeatedSequentialCallsIgnored(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application

	// Repeated sequential calls must not block or panic.
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10; i++ {
			app.Shutdown()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("repeated Shutdown calls blocked")
	}

	if got := app.state.Load(); got != appStateStopping {
		t.Fatalf("state after Shutdown = %d, want %d", got, appStateStopping)
	}
	if app.Running() {
		t.Fatal("Running() should be false after Shutdown")
	}

	// The signalling channel must be closed after Shutdown.
	select {
	case _, ok := <-app.DieChan():
		if ok {
			t.Fatal("DieChan received a value instead of being closed")
		}
	case <-time.After(shutdownTestTimeout):
		t.Fatal("DieChan was not closed after Shutdown")
	}

	// Another sequential call after dieChan is closed must stay a no-op.
	noopDone := make(chan struct{})
	go func() {
		app.Shutdown()
		close(noopDone)
	}()
	select {
	case <-noopDone:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Shutdown after closing dieChan blocked")
	}
}

// TestDieChan_MultipleReceiversWokenOnShutdown verifies closing dieChan wakes
// every waiter and that repeated receives return immediately.
func TestDieChan_MultipleReceiversWokenOnShutdown(t *testing.T) {
	builder := newTestBuilder(Standalone)
	app := &builder.Application

	const waiters = 8
	var wg sync.WaitGroup
	wg.Add(waiters)
	started := make(chan struct{}, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			defer wg.Done()
			started <- struct{}{}
			select {
			case _, ok := <-app.DieChan():
				if ok {
					t.Errorf("DieChan received a value instead of being closed")
				}
			case <-time.After(shutdownTestTimeout):
				t.Errorf("waiter was not woken by Shutdown")
			}
		}()
	}
	for i := 0; i < waiters; i++ {
		<-started
	}

	app.Shutdown()

	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()
	select {
	case <-allDone:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("not all DieChan waiters were woken")
	}

	// Subsequent receives on the closed channel must return immediately.
	for i := 0; i < 3; i++ {
		select {
		case _, ok := <-app.DieChan():
			if ok {
				t.Fatal("DieChan received a value on closed channel")
			}
		default:
			t.Fatal("receive on closed DieChan blocked")
		}
	}
}

// TestStartup_ExitsOnShutdown verifies Startup blocks until Shutdown and then
// returns cleanly.
func TestStartup_ExitsOnShutdown(t *testing.T) {
	builder := ConfigureNode(shutdownTestNode{}, false, Standalone)
	app := &builder.Application
	comp := &shutdownSignalComponent{runningCh: make(chan struct{})}
	builder.Register(comp)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-comp.runningCh:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	if !app.Running() {
		t.Fatal("application should be running after OnRunning")
	}

	app.Shutdown()

	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return after Shutdown")
	}

	if app.Running() {
		t.Fatal("application should not be running after Startup returns")
	}
	if got := app.state.Load(); got != appStateStopped {
		t.Fatalf("state after Startup returned = %d, want %d", got, appStateStopped)
	}

	// Shutdown after Startup has returned must not block either.
	shutdownDone := make(chan struct{})
	go func() {
		app.Shutdown()
		close(shutdownDone)
	}()
	select {
	case <-shutdownDone:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Shutdown after Startup returned blocked")
	}
}

// TestStartup_ExitsWhenShutdownBeforeStartup verifies a pre-closed dieChan
// lets Startup pass the wait immediately instead of blocking forever.
func TestStartup_ExitsWhenShutdownBeforeStartup(t *testing.T) {
	builder := ConfigureNode(shutdownTestNode{}, false, Standalone)
	app := &builder.Application
	app.Shutdown()

	if got := app.state.Load(); got != appStateStopping {
		t.Fatalf("state after Shutdown = %d, want %d", got, appStateStopping)
	}
	if app.Running() {
		t.Fatal("Running() should be false while stopping")
	}

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return when dieChan was already closed")
	}

	if got := app.state.Load(); got != appStateStopping {
		t.Fatalf("state after Startup returned = %d, want %d", got, appStateStopping)
	}
	if app.Running() {
		t.Fatal("Running() should be false after Startup returns early")
	}
	select {
	case _, ok := <-app.DieChan():
		if ok {
			t.Fatal("DieChan received a value instead of being closed")
		}
	default:
		t.Fatal("DieChan should already be closed")
	}
}

type shutdownBlockingOnRunningComponent struct {
	cfacade.ComponentBase
	entered chan struct{}
	release chan struct{}
}

func (p *shutdownBlockingOnRunningComponent) Name() string { return "shutdown_blocking_on_running" }

func (p *shutdownBlockingOnRunningComponent) OnRunning() {
	close(p.entered)
	<-p.release
}

// TestShutdown_StateTransitions verifies the single-enum lifecycle transitions:
// Shutdown moves a running application to appStateStopping immediately, Startup
// converges it to appStateStopped, and later Shutdown calls remain safe.
func TestShutdown_StateTransitions(t *testing.T) {
	builder := ConfigureNode(shutdownTestNode{}, false, Standalone)
	app := &builder.Application
	comp := &shutdownBlockingOnRunningComponent{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	builder.Register(comp)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-comp.entered:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	if !app.Running() {
		t.Fatal("application should be running once OnRunning is entered")
	}

	app.Shutdown()

	if got := app.state.Load(); got != appStateStopping {
		t.Fatalf("state after Shutdown = %d, want %d", got, appStateStopping)
	}
	if app.Running() {
		t.Fatal("Running() should be false while stopping")
	}

	close(comp.release)

	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Startup did not return after Shutdown")
	}

	if got := app.state.Load(); got != appStateStopped {
		t.Fatalf("state after Startup returned = %d, want %d", got, appStateStopped)
	}
	if app.Running() {
		t.Fatal("Running() should be false after stopped")
	}

	// Shutdown after stopped must return promptly without panicking or blocking.
	extraDone := make(chan struct{})
	go func() {
		app.Shutdown()
		close(extraDone)
	}()
	select {
	case <-extraDone:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("Shutdown after stopped blocked")
	}
}

type panicInitComponent struct {
	cfacade.ComponentBase
}

func (p *panicInitComponent) Name() string { return "panic_init" }

func (p *panicInitComponent) Init() {
	panic("init boom")
}

// TestStartup_InitPanicPropagates verifies component Init panics propagate
// out of Startup instead of being recovered and swallowed.
func TestStartup_InitPanicPropagates(t *testing.T) {
	builder := ConfigureNode(shutdownTestNode{}, false, Standalone)
	builder.Register(&panicInitComponent{})

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Startup did not panic when component Init panicked")
		}
		if got, ok := r.(string); !ok || got != "init boom" {
			t.Fatalf("unexpected panic value: %v", r)
		}
	}()

	builder.Startup()
}

// TestStartupSecondCallIgnored verifies a second Startup call returns quickly
// without blocking, panicking, or changing the running state.
func TestStartupSecondCallIgnored(t *testing.T) {
	builder := ConfigureNode(shutdownTestNode{}, false, Standalone)
	app := &builder.Application
	comp := &shutdownSignalComponent{runningCh: make(chan struct{})}
	builder.Register(comp)

	done := make(chan struct{})
	go func() {
		builder.Startup()
		close(done)
	}()

	select {
	case <-comp.runningCh:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("OnRunning was not called")
	}

	if !app.Running() {
		t.Fatal("application should be running after first Startup")
	}

	secondDone := make(chan struct{})
	go func() {
		app.Startup()
		close(secondDone)
	}()
	select {
	case <-secondDone:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("second Startup call blocked")
	}

	if got := app.state.Load(); got != appStateRunning || !app.Running() {
		t.Fatalf("second Startup changed state: got %d, want %d", got, appStateRunning)
	}

	app.Shutdown()

	select {
	case <-done:
	case <-time.After(shutdownTestTimeout):
		t.Fatal("first Startup did not return after Shutdown")
	}

	if got := app.state.Load(); got != appStateStopped {
		t.Fatalf("state after Startup returned = %d, want %d", got, appStateStopped)
	}
}
