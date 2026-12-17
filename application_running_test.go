package cherry

import (
	"sync"
	"testing"
	"time"

	ctime "github.com/cherry-game/cherry/extend/time"
	cfacade "github.com/cherry-game/cherry/facade"
	cactor "github.com/cherry-game/cherry/net/actor"
	cserializer "github.com/cherry-game/cherry/net/serializer"
)

// testNode is a minimal cfacade.INode for application lifecycle tests.
type testNode struct{}

func (testNode) NodeID() string                { return "test-node" }
func (testNode) NodeType() string              { return "game" }
func (testNode) Address() string               { return "" }
func (testNode) RpcAddress() string            { return "" }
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
	cfacade.Component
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
