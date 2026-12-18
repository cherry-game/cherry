package cherry

import (
	ccode "github.com/cherry-game/cherry/code"
	"sync"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	cactor "github.com/cherry-game/cherry/net/actor"
)

type orderComponent struct {
	cfacade.Component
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

func (p *orderComponent) Set(app cfacade.IApplication) {
	p.record(p.name + ":set")
	p.Component.Set(app)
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
	cfacade.Component
	name   string
	record func(string)
}

func (p *testConnector) Name() string { return p.name }
func (p *testConnector) Set(app cfacade.IApplication) {
	p.record(p.name + ":set")
	p.Component.Set(app)
}
func (p *testConnector) Init()         { p.record(p.name + ":init") }
func (p *testConnector) OnAfterInit()  { p.record(p.name + ":after-init") }
func (p *testConnector) OnRunning()    { p.record(p.name + ":running") }
func (p *testConnector) OnBeforeStop() { p.record(p.name + ":before-stop") }
func (p *testConnector) OnStop()       { p.record(p.name + ":stop") }
func (p *testConnector) Start()        {}
func (p *testConnector) Stop()         {}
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
	cfacade.Component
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
