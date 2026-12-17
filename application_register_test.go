package cherry

import (
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
)

type registerExtraComponent struct {
	cfacade.Component
	name          string
	initCalled    bool
	runningCalled bool
}

func (p *registerExtraComponent) Name() string { return p.name }
func (p *registerExtraComponent) Init()        { p.initCalled = true }
func (p *registerExtraComponent) OnRunning()   { p.runningCalled = true }

type registerDuringInitComponent struct {
	cfacade.Component
	name      string
	extra     cfacade.IComponent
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
