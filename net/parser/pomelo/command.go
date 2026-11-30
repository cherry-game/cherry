package pomelo

import (
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	pmessage "github.com/cherry-game/cherry/net/parser/pomelo/message"
	ppacket "github.com/cherry-game/cherry/net/parser/pomelo/packet"
	jsoniter "github.com/json-iterator/go"
	"go.uber.org/zap/zapcore"
)

// Command holds the parser-level configuration shared by all agents, including
// heartbeat timing, handshake payload, and the registered packet/data-route handlers.
// Fields are private; configure via methods.
type (
	Command struct {
		writeBacklog    int                         // write/pending channel buffer size
		sysData         map[string]interface{}      // system data sent during handshake
		heartbeatTime   time.Duration               // heartbeat interval
		handshakeBytes  []byte                      // pre-encoded handshake packet
		heartbeatBytes  []byte                      // pre-encoded heartbeat packet
		onPacketFuncMap map[ppacket.Type]PacketFunc // packet type → handler
		onDataRouteFunc DataRouteFunc               // data message routing handler
	}

	// PacketFunc is called when a packet of a registered type arrives.
	PacketFunc func(agent *Agent, packet *ppacket.Packet)

	// DataRouteFunc is called to route a decoded data message to the target actor.
	DataRouteFunc func(agent *Agent, route *pmessage.Route, msg *pmessage.Message)
)

// System data keys sent in the handshake response.
const (
	DataHeartbeat  = "heartbeat"  // heartbeat interval in seconds
	DataDict       = "dict"       // route compression dictionary
	DataSerializer = "serializer" // serializer name
)

// NewCommand creates a Command with default values.
func NewCommand() *Command {
	return &Command{
		writeBacklog:    64,
		sysData:         make(map[string]interface{}),
		heartbeatTime:   60 * time.Second,
		handshakeBytes:  make([]byte, 0),
		heartbeatBytes:  make([]byte, 0),
		onPacketFuncMap: make(map[ppacket.Type]PacketFunc, 4),
		onDataRouteFunc: DefaultDataRoute,
	}
}

// Init initializes the command layer: fills sysData, pre-encodes handshake/heartbeat packets,
// and installs the default packet handlers.
func (p *Command) Init(app cfacade.IApplication) {
	p.SetData(DataHeartbeat, p.heartbeatTime.Seconds())
	p.SetData(DataDict, pmessage.GetDictionary())
	p.SetData(DataSerializer, app.Serializer().Name())

	p.SetHandshakeBytes()
	p.SetHeartbeatBytes()

	p.SetOnPacketFunc()
}

func (p *Command) SetData(name string, value interface{}) {
	if _, found := p.sysData[name]; !found {
		p.sysData[name] = value
	}
}

func (p *Command) SetHandshakeBytes() {
	handshakeData := map[string]interface{}{
		"code": 200,
		"sys":  p.sysData,
	}

	handshakeBytes, err := jsoniter.Marshal(handshakeData)
	if err != nil {
		clog.Error(err)
		return
	}

	p.handshakeBytes, err = ppacket.Encode(ppacket.Handshake, handshakeBytes)
	if err != nil {
		clog.Error(err)
		return
	}

	clog.Infof("[initCommand] handshake data = %v", handshakeData)
}

func (p *Command) SetHeartbeatBytes() {
	heartbeatBytes, err := ppacket.Encode(ppacket.Heartbeat, nil)
	if err != nil {
		clog.Error(err)
		return
	}

	p.heartbeatBytes = heartbeatBytes
}

func (p *Command) SetOnPacketFunc() {
	packetFuncMaps := map[ppacket.Type]PacketFunc{
		ppacket.Handshake:    HandshakeCommand,
		ppacket.HandshakeAck: HandshakeACKCommand,
		ppacket.Heartbeat:    HeartbeatCommand,
		ppacket.Data:         DataCommand,
	}

	for name, packetFunc := range packetFuncMaps {
		_, found := p.onPacketFuncMap[name]
		if !found {
			p.onPacketFuncMap[name] = packetFunc
		}
	}
}

func (p *Command) SetHeartbeat(t time.Duration) {
	if t.Seconds() < 1 {
		t = 60 * time.Second
	}
	p.heartbeatTime = t
}

func (p *Command) SetOnDataRoute(fn DataRouteFunc) {
	if fn != nil {
		p.onDataRouteFunc = fn
	}
}

func (p *Command) SetOnPacket(typ ppacket.Type, fn PacketFunc) {
	p.onPacketFuncMap[typ] = fn
}

func (p *Command) SetWriteBacklog(size int) {
	p.writeBacklog = size
}

func (p *Command) SetSysData(key string, value interface{}) {
	p.sysData[key] = value
}

func (*Command) SetReadMaxPacketSize(size int) {
	if size <= 0 {
		size = 1 << 24
	}
	ppacket.ReadMaxPacketSize = size
}

func (*Command) SetWriteMaxPacketSize(size int) {
	if size <= 0 {
		size = 1 << 24
	}
	ppacket.WriteMaxPacketSize = size
}

func (*Command) SetDictionary(dict map[string]uint16) {
	pmessage.SetDictionary(dict)
}

func (*Command) SetDataCompression(compression bool) {
	pmessage.SetDataCompression(compression)
}

// HandshakeCommand is the packet handler for the initial client handshake.
// It sets the agent to AgentWaitAck and sends the pre-encoded handshake bytes.
func HandshakeCommand(agent *Agent, _ *ppacket.Packet) {
	agent.SetState(AgentWaitAck)
	agent.SendRaw(agent.cmd.handshakeBytes)

	if clog.PrintLevel(zapcore.DebugLevel) {
		clog.Debugf("[sid = %s,uid = %d] Request handshake. [address = %s]",
			agent.SID(),
			agent.UID(),
			agent.RemoteAddr(),
		)
	}
}

// HandshakeACKCommand is the packet handler for the handshake acknowledgement.
// It transitions the agent to AgentWorking state.
func HandshakeACKCommand(agent *Agent, _ *ppacket.Packet) {
	agent.SetState(AgentWorking)

	if clog.PrintLevel(zapcore.DebugLevel) {
		clog.Debugf("[sid = %s,uid = %d] request handshakeACK. [address = %s]",
			agent.SID(),
			agent.UID(),
			agent.RemoteAddr(),
		)
	}
}

// HeartbeatCommand is the packet handler for heartbeat packets.
// It replies with the pre-encoded heartbeat bytes.
func HeartbeatCommand(agent *Agent, _ *ppacket.Packet) {
	agent.SendRaw(agent.cmd.heartbeatBytes)
}

// DataCommand is the packet handler for data packets. It decodes the message,
// resolves the route, and dispatches via the configured onDataRouteFunc.
func DataCommand(agent *Agent, pkg *ppacket.Packet) {
	if agent.State() != AgentWorking {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Warnf("[sid = %s,uid = %d] Data State is not working. [state = %d]",
				agent.SID(),
				agent.UID(),
				agent.State(),
			)
		}
		return
	}

	msg, err := pmessage.Decode(pkg.Data())
	if err != nil {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Warnf("[sid = %s,uid = %d] Data message decode error. [data = %s, error = %s]",
				agent.SID(),
				agent.UID(),
				pkg.Data(),
				err,
			)
		}
		return
	}

	route, err := pmessage.DecodeRoute(msg.Route)
	if err != nil {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Warnf("[sid = %s,uid = %d] Data Message decode route error. [data = %s, error = %s]",
				agent.SID(),
				agent.UID(),
				pkg.Data(),
				err,
			)
		}
		return
	}

	agent.cmd.onDataRouteFunc(agent, route, &msg)
}
