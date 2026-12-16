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
	app := newTestApplication(Standalone)

	extra := &registerExtraComponent{name: "extra"}
	comp := &registerDuringInitComponent{
		name:      "comp",
		extra:     extra,
		runningCh: make(chan struct{}),
	}
	app.Register(comp)

	done := make(chan struct{})
	go func() {
		app.Startup()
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
}
