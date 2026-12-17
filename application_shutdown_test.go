package cherry

import (
	"sync"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	cprofile "github.com/cherry-game/cherry/profile"
)

const shutdownTestTimeout = 5 * time.Second

// shutdownTestNode is a minimal cfacade.INode with valid settings for NewAppNode.
type shutdownTestNode struct{}

func (shutdownTestNode) NodeID() string     { return "shutdown-test-node" }
func (shutdownTestNode) NodeType() string   { return "game" }
func (shutdownTestNode) Address() string    { return "" }
func (shutdownTestNode) RpcAddress() string { return "" }
func (shutdownTestNode) Settings() cfacade.ProfileJSON {
	return cprofile.Wrap(map[string]any{})
}
func (shutdownTestNode) Enabled() bool { return true }

type shutdownSignalComponent struct {
	cfacade.Component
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
	cfacade.Component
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
	cfacade.Component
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
