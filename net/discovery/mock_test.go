package cherryDiscovery

import (
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	cfacade "github.com/cherry-game/cherry/facade"
	cnats "github.com/cherry-game/cherry/net/nats"
)

// mockSerializer implements cfacade.ISerializer using protobuf marshal/unmarshal.
type mockSerializer struct{}

func (mockSerializer) Marshal(v any) ([]byte, error)   { return proto.Marshal(v.(proto.Message)) }
func (mockSerializer) Unmarshal(b []byte, v any) error { return proto.Unmarshal(b, v.(proto.Message)) }
func (mockSerializer) Name() string                    { return "protobuf" }

// mockApp is a minimal cfacade.IApplication implementation for testing.
// Only the fields needed by each test need to be set; unused interface methods
// return zero values.
type mockApp struct {
	cfacade.INode
	nodeID    string
	nodeType  string
	settings  cfacade.ProfileJSON
	isRunning bool
	serial    cfacade.ISerializer
	shutdowns atomic.Int32
	cluster   cfacade.ICluster
}

func (a *mockApp) NodeID() string                        { return a.nodeID }
func (a *mockApp) NodeType() string                      { return a.nodeType }
func (a *mockApp) Settings() cfacade.ProfileJSON         { return a.settings }
func (a *mockApp) Running() bool                         { return a.isRunning }
func (a *mockApp) Serializer() cfacade.ISerializer       { return a.serial }
func (a *mockApp) DieChan() chan bool                    { return nil }
func (a *mockApp) IsFrontend() bool                      { return false }
func (a *mockApp) Register(...cfacade.IComponentHandler) {}
func (a *mockApp) Find(string) cfacade.IComponent        { return nil }
func (a *mockApp) Remove(string) cfacade.IComponent      { return nil }
func (a *mockApp) All() []cfacade.IComponent             { return nil }
func (a *mockApp) OnStartup(...func())                   {}
func (a *mockApp) OnShutdown(...func())                  {}
func (a *mockApp) Startup()                              {}
func (a *mockApp) Shutdown()                             { a.shutdowns.Add(1) }
func (a *mockApp) Discovery() cfacade.IDiscovery         { return nil }
func (a *mockApp) Cluster() cfacade.ICluster             { return a.cluster }
func (a *mockApp) ActorSystem() cfacade.IActorSystem     { return nil }
func (a *mockApp) Address() string                       { return "" }
func (a *mockApp) Enabled() bool                         { return true }

// mockCluster is a minimal cfacade.ICluster recording Close calls.
type mockCluster struct {
	closeCalls atomic.Int32
}

func (c *mockCluster) Mode() string                                     { return "mock" }
func (c *mockCluster) PublishLocal(string, *cfacade.Message) error      { return nil }
func (c *mockCluster) PublishRemote(string, *cfacade.Message) error     { return nil }
func (c *mockCluster) PublishRemoteType(string, *cfacade.Message) error { return nil }
func (c *mockCluster) RequestRemote(string, *cfacade.Message, ...time.Duration) ([]byte, error) {
	return nil, nil
}
func (c *mockCluster) RequestSync(string, []byte, ...time.Duration) ([]byte, error) { return nil, nil }
func (c *mockCluster) RequestReply(string, string, []byte) error                    { return nil }
func (c *mockCluster) RawPublish(string, []byte) error                              { return nil }
func (c *mockCluster) RawRequest(string, []byte, ...time.Duration) ([]byte, error)  { return nil, nil }
func (c *mockCluster) Close()                                                       { c.closeCalls.Add(1) }

// newTestComponentMaster creates a ComponentMaster with a mock app pre-configured
// for testing. The mock provides a protobuf serializer and basic node identity.
// publisher is left nil so tests that trigger publish hit the nil-publisher
// guard instead of panicking.
func newTestComponentMaster(nodeID, serverID string) *ComponentMaster {
	m := &ComponentMaster{
		componentMasterBase: componentMasterBase{
			serverID: serverID,
			connect:  cnats.NewConnect("test"),
		},
	}
	app := &mockApp{
		nodeID:   nodeID,
		nodeType: "game",
		serial:   mockSerializer{},
	}
	m.SetApp(app)
	if m.isServer() {
		s := &componentMasterServer{componentMasterBase: &m.componentMasterBase}
		s.setup()
		m.server = s
	} else {
		c := &componentMasterClient{componentMasterBase: &m.componentMasterBase}
		m.client = c
	}
	return m
}

// asServer returns the server role of m, failing the test for non-server nodes.
func asServer(t *testing.T, m *ComponentMaster) *componentMasterServer {
	t.Helper()
	if m.server == nil {
		t.Fatal("expected server role")
	}
	return m.server
}

// asClient returns the client role of m, failing the test for non-client nodes.
func asClient(t *testing.T, m *ComponentMaster) *componentMasterClient {
	t.Helper()
	if m.client == nil {
		t.Fatal("expected client role")
	}
	return m.client
}
