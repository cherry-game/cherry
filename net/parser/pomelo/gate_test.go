package pomelo

import (
	"encoding/json"
	ccode "github.com/cherry-game/cherry/code"
	"io"
	"net"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	pmessage "github.com/cherry-game/cherry/net/parser/pomelo/message"
	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
)

type gateTestSerializer struct {
	cfacade.ISerializer
}

func (gateTestSerializer) Name() string { return "json" }

type gateTestApp struct {
	cfacade.IApplication
	actorSystem cfacade.IActorSystem
	running     bool
}

func (*gateTestApp) NodeID() string { return "gate_test" }

func (p *gateTestApp) Running() bool { return p.running }

func (p *gateTestApp) ActorSystem() cfacade.IActorSystem { return p.actorSystem }

func (*gateTestApp) Serializer() cfacade.ISerializer { return gateTestSerializer{} }

type gateTestActorSystem struct {
	cfacade.IActorSystem
	createErrCode int32
	createID      string
	createCalls   int32
}

func (p *gateTestActorSystem) CreateActor(id string, handler cfacade.IActorHandler) (cfacade.IActor, int32) {
	p.createCalls++
	p.createID = id
	return nil, p.createErrCode
}

// gateTestActorHandler is never invoked because CreateActor fails; embedding
// the interface satisfies IActorHandler without implementing every callback.
type gateTestActorHandler struct {
	cfacade.IActorHandler
}

type gateTestConnector struct {
	cfacade.ComponentBase
	onConnect cfacade.OnConnectFunc
	started   int32
}

func (*gateTestConnector) Name() string { return "gate_test_connector" }

func (p *gateTestConnector) Start() { atomic.AddInt32(&p.started, 1) }

func (p *gateTestConnector) OnRunning() { p.Start() }

func (p *gateTestConnector) OnConnect(fn cfacade.OnConnectFunc) { p.onConnect = fn }

type gateTestConn struct {
	closed atomic.Bool
}

func (p *gateTestConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (p *gateTestConn) Write(b []byte) (int, error)      { return len(b), nil }
func (p *gateTestConn) Close() error                     { p.closed.Store(true); return nil }
func (p *gateTestConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (p *gateTestConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (p *gateTestConn) SetDeadline(time.Time) error      { return nil }
func (p *gateTestConn) SetReadDeadline(time.Time) error  { return nil }
func (p *gateTestConn) SetWriteDeadline(time.Time) error { return nil }

// When CreateActor fails the connection must be closed without binding the sid
// or starting the agent.
func TestGateOnConnectCreateActorFailureClosesConn(t *testing.T) {
	actorSystem := &gateTestActorSystem{createErrCode: ccode.ActorIDIsNil}
	app := &gateTestApp{actorSystem: actorSystem}
	gate := NewGate(app)

	conn := &gateTestConn{}
	var (
		captured     *Agent
		onCloseCalls atomic.Int32
	)
	gate.SetNewAgentFunc(func(agent *Agent) cfacade.IActorHandler {
		captured = agent
		agent.AddOnClose(func(*Agent) { onCloseCalls.Add(1) })
		return &gateTestActorHandler{}
	})

	before := Count()
	gate.onConnect(conn)

	if !conn.closed.Load() {
		t.Fatal("conn should be closed when CreateActor fails")
	}
	if actorSystem.createCalls != 1 {
		t.Fatalf("CreateActor calls = %d, want 1", actorSystem.createCalls)
	}
	if captured == nil {
		t.Fatal("newAgentFunc was not called")
	}
	if actorSystem.createID != string(captured.SID()) {
		t.Fatalf("CreateActor id = %q, want sid %q", actorSystem.createID, captured.SID())
	}
	if state := captured.State(); state != AgentInit {
		t.Fatalf("agent state = %d, want AgentInit (Run must not start)", state)
	}
	if got := onCloseCalls.Load(); got != 0 {
		t.Fatalf("onClose callback called %d times, want 0 (agent never started)", got)
	}
	if _, found := GetAgentWithSID(captured.SID()); found {
		t.Fatal("failed agent must not be bound in the sid map")
	}
	if after := Count(); after != before {
		t.Fatalf("agent count changed from %d to %d", before, after)
	}
}

func newLoadableTestGate(t *testing.T) (*Gate, *gateTestConnector) {
	t.Helper()

	gate := NewGate(&gateTestApp{})
	gate.SetNewAgentFunc(func(agent *Agent) cfacade.IActorHandler {
		return &gateTestActorHandler{}
	})
	connector := &gateTestConnector{}
	gate.AddConnector(connector)
	return gate, connector
}

// NewGate installs a default agent factory so Load works without SetNewAgentFunc.
func TestGateDefaultAgentFuncLoads(t *testing.T) {
	gate := NewGate(&gateTestApp{})
	connector := &gateTestConnector{}
	gate.AddConnector(connector)

	gate.Load()

	if atomic.LoadInt32(&connector.started) != 0 {
		t.Fatalf("connector Start calls = %d, want 0 before OnRunning", atomic.LoadInt32(&connector.started))
	}
	if connector.onConnect == nil {
		t.Fatal("connector OnConnect callback was not registered")
	}
	connector.OnRunning()
	if atomic.LoadInt32(&connector.started) != 1 {
		t.Fatalf("connector Start calls = %d, want 1 after OnRunning", atomic.LoadInt32(&connector.started))
	}

	agent := NewAgent(gate.app, gate.Command(), &gateTestConn{}, "default-agent", "gate_test.default-agent")
	handler := gate.newAgentFunc(agent)
	actor, ok := handler.(*AgentActor)
	if !ok {
		t.Fatalf("default newAgentFunc returned %T, want *AgentActor", handler)
	}
	if actor.Agent() != agent {
		t.Fatal("default AgentActor does not hold the created agent")
	}
}

type handshakeTestPayload struct {
	Code int                        `json:"code"`
	Sys  map[string]json.RawMessage `json:"sys"`
}

func decodeHandshake(t *testing.T, cmd *Command) handshakeTestPayload {
	t.Helper()

	packets, err := ppacket.Decode(cmd.handshakeBytes, ppacket.DefaultMaxPacketSize)
	if err != nil {
		t.Fatalf("decode handshake packet failed: %v", err)
	}
	if len(packets) != 1 {
		t.Fatalf("handshake packet count = %d, want 1", len(packets))
	}
	if packets[0].Type() != ppacket.Handshake {
		t.Fatalf("packet type = %d, want Handshake", packets[0].Type())
	}

	var payload handshakeTestPayload
	if err := json.Unmarshal(packets[0].Data(), &payload); err != nil {
		t.Fatalf("unmarshal handshake payload failed: %v", err)
	}
	return payload
}

func assertHandshakeSys(t *testing.T, payload handshakeTestPayload, heartbeatSeconds float64, customKey, customValue string, dict map[string]uint16) {
	t.Helper()

	if payload.Code != 200 {
		t.Fatalf("handshake code = %d, want 200", payload.Code)
	}

	var gotHeartbeat float64
	if err := json.Unmarshal(payload.Sys[DataHeartbeat], &gotHeartbeat); err != nil {
		t.Fatalf("unmarshal heartbeat failed: %v", err)
	}
	if gotHeartbeat != heartbeatSeconds {
		t.Fatalf("handshake heartbeat = %v, want %v", gotHeartbeat, heartbeatSeconds)
	}

	var gotCustom string
	if err := json.Unmarshal(payload.Sys[customKey], &gotCustom); err != nil {
		t.Fatalf("unmarshal custom sys data failed: %v", err)
	}
	if gotCustom != customValue {
		t.Fatalf("handshake sys[%s] = %q, want %q", customKey, gotCustom, customValue)
	}

	var gotDict map[string]uint16
	if err := json.Unmarshal(payload.Sys[DataDict], &gotDict); err != nil {
		t.Fatalf("unmarshal dict failed: %v", err)
	}
	if !reflect.DeepEqual(gotDict, dict) {
		t.Fatalf("handshake dict = %v, want %v", gotDict, dict)
	}
}

// The default Command is configured before Load, and Load encodes the handshake
// from that final configuration.
func TestGateDefaultCommandConfiguredBeforeLoad(t *testing.T) {
	gate, connector := newLoadableTestGate(t)
	dict := map[string]uint16{"game.player.login": 1}

	gate.Command().SetHeartbeat(30 * time.Second)
	gate.Command().SetSysData("custom", "v")
	gate.Command().SetDictionary(dict)

	if len(gate.Command().handshakeBytes) != 0 {
		t.Fatal("handshake must not be encoded before Load")
	}

	gate.Load()

	if atomic.LoadInt32(&connector.started) != 0 {
		t.Fatalf("connector Start calls = %d, want 0 before OnRunning", atomic.LoadInt32(&connector.started))
	}
	if connector.onConnect == nil {
		t.Fatal("connector OnConnect callback was not registered")
	}
	connector.OnRunning()
	if atomic.LoadInt32(&connector.started) != 1 {
		t.Fatalf("connector Start calls = %d, want 1 after OnRunning", atomic.LoadInt32(&connector.started))
	}
	assertHandshakeSys(t, decodeHandshake(t, gate.Command()), 30, "custom", "v", dict)
}

// A pre-configured Command replaces the default one and is initialized by Load.
func TestGateSetCommandCustom(t *testing.T) {
	gate, connector := newLoadableTestGate(t)
	dict := map[string]uint16{"game.player.login": 1, "game.player.push": 2}

	cmd := NewCommand()
	cmd.SetHeartbeat(15 * time.Second)
	cmd.SetSysData("k", "v")
	cmd.SetDictionary(dict)
	gate.SetCommand(cmd)

	if gate.Command() != cmd {
		t.Fatal("Gate.Command() did not return the injected command")
	}
	if len(cmd.handshakeBytes) != 0 {
		t.Fatal("handshake must not be encoded before Load")
	}

	gate.Load()

	if atomic.LoadInt32(&connector.started) != 0 {
		t.Fatalf("connector Start calls = %d, want 0 before OnRunning", atomic.LoadInt32(&connector.started))
	}
	if connector.onConnect == nil {
		t.Fatal("connector OnConnect callback was not registered")
	}
	connector.OnRunning()
	if atomic.LoadInt32(&connector.started) != 1 {
		t.Fatalf("connector Start calls = %d, want 1 after OnRunning", atomic.LoadInt32(&connector.started))
	}
	assertHandshakeSys(t, decodeHandshake(t, cmd), 15, "k", "v", dict)

	if route, found := cmd.codec.GetRoute(2); !found || route != "game.player.push" {
		t.Fatalf("GetRoute(2) = %q, %v; want game.player.push", route, found)
	}
	if code, found := cmd.codec.GetCode("game.player.login"); !found || code != 1 {
		t.Fatalf("GetCode(game.player.login) = %d, %v; want 1", code, found)
	}

	encoded, err := cmd.EncodeMessage(&pmessage.Message{
		Type:  pmessage.Push,
		Route: "game.player.push",
		Data:  []byte("ok"),
	})
	if err != nil {
		t.Fatalf("EncodeMessage failed: %v", err)
	}
	if encoded[0]&pmessage.RouteCompressMask == 0 {
		t.Fatal("route should be compressed with the injected dictionary")
	}
}

func TestGateSetCommandIgnoredWhenNilOrRunning(t *testing.T) {
	gate, _ := newLoadableTestGate(t)
	original := gate.Command()

	gate.SetCommand(nil)
	if gate.Command() != original {
		t.Fatal("SetCommand(nil) must be ignored")
	}

	gate.app = &gateTestApp{running: true}
	custom := NewCommand()
	gate.SetCommand(custom)
	if gate.Command() != original {
		t.Fatal("SetCommand must be ignored while the application is running")
	}
}

// A zero-value Gate can be composed with SetApp, SetCommand and SetNewAgentFunc
// and then loaded successfully.
func TestGateZeroValueComposedLoad(t *testing.T) {
	app := &gateTestApp{}
	cmd := NewCommand()
	connector := &gateTestConnector{}

	var gate Gate
	gate.SetApp(app)
	gate.SetCommand(cmd)
	gate.SetNewAgentFunc(func(agent *Agent) cfacade.IActorHandler {
		return &gateTestActorHandler{}
	})
	gate.AddConnector(connector)

	if gate.App() != app {
		t.Fatal("SetApp did not store the application")
	}

	gate.Load()

	if atomic.LoadInt32(&connector.started) != 0 {
		t.Fatalf("connector Start calls = %d, want 0 before OnRunning", atomic.LoadInt32(&connector.started))
	}
	if connector.onConnect == nil {
		t.Fatal("connector OnConnect callback was not registered")
	}
	connector.OnRunning()
	if atomic.LoadInt32(&connector.started) != 1 {
		t.Fatalf("connector Start calls = %d, want 1 after OnRunning", atomic.LoadInt32(&connector.started))
	}
	if len(cmd.handshakeBytes) == 0 {
		t.Fatal("Load should initialize and encode the handshake")
	}
}

func TestGateSetAppIgnoredWhenNilOrRunning(t *testing.T) {
	app := &gateTestApp{}
	gate := &Gate{}
	gate.SetApp(nil)
	if gate.App() != nil {
		t.Fatal("SetApp(nil) must be ignored")
	}

	gate.SetApp(app)
	if gate.App() != app {
		t.Fatal("SetApp did not store the application")
	}

	runningGate := &Gate{}
	runningApp := &gateTestApp{running: true}
	runningGate.SetApp(runningApp)
	otherApp := &gateTestApp{}
	runningGate.SetApp(otherApp)
	if runningGate.App() != runningApp {
		t.Fatal("SetApp must be ignored while the application is running")
	}
}

func TestGateLoadPanicsWithoutApp(t *testing.T) {
	var gate Gate
	gate.SetNewAgentFunc(func(agent *Agent) cfacade.IActorHandler {
		return &gateTestActorHandler{}
	})
	gate.AddConnector(&gateTestConnector{})

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Load should panic when app is nil")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "App is nil") {
			t.Fatalf("panic = %v, want message containing App is nil", r)
		}
	}()

	gate.Load()
}
