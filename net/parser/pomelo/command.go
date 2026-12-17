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
// A Command must be created with NewCommand(): its default fields and maps such as
// sysData and onPacketFuncMap are initialized by the constructor, and a zero-value
// &Command{} will panic in Init when it writes to those nil maps.
// Fields are private; configure via methods before Gate.Load() starts agents.
type (
	Command struct {
		writeBacklog       int                         // write/pending channel buffer size
		sysData            map[string]interface{}      // system data sent during handshake
		heartbeatTime      time.Duration               // heartbeat interval
		handshakeBytes     []byte                      // pre-encoded handshake packet
		heartbeatBytes     []byte                      // pre-encoded heartbeat packet
		onPacketFuncMap    map[ppacket.Type]PacketFunc // packet type → handler
		onDataRouteFunc    DataRouteFunc               // data message routing handler
		codec              pmessage.Codec              // route dictionary and encoding options
		readMaxPacketSize  int                         // max incoming packet size
		writeMaxPacketSize int                         // max outgoing packet size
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

// NewCommand creates a Command with default values and initialized maps.
// Always construct a Command through NewCommand(); do not use a zero-value &Command{}.
func NewCommand() *Command {
	return &Command{
		writeBacklog:       64,
		sysData:            make(map[string]interface{}),
		heartbeatTime:      60 * time.Second,
		handshakeBytes:     make([]byte, 0),
		heartbeatBytes:     make([]byte, 0),
		onPacketFuncMap:    make(map[ppacket.Type]PacketFunc, 4),
		onDataRouteFunc:    DefaultDataRoute,
		readMaxPacketSize:  ppacket.DefaultMaxPacketSize,
		writeMaxPacketSize: ppacket.DefaultMaxPacketSize,
	}
}

// Init initializes the command layer: fills sysData, pre-encodes handshake/heartbeat packets,
// and installs the default packet handlers.
// Configuration must be completed before Gate.Load() calls Init; the command is
// immutable at runtime once agents are serving.
func (p *Command) Init(app cfacade.IApplication) {
	p.SetData(DataHeartbeat, p.heartbeatTime.Seconds())
	p.SetData(DataDict, p.codec.Dictionary())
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

	p.handshakeBytes, err = ppacket.Encode(ppacket.Handshake, handshakeBytes, p.writeMaxPacketSize)
	if err != nil {
		clog.Error(err)
		return
	}

	clog.Infof("[initCommand] handshake data = %v", handshakeData)
}

func (p *Command) SetHeartbeatBytes() {
	heartbeatBytes, err := ppacket.Encode(ppacket.Heartbeat, nil, p.writeMaxPacketSize)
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

func (p *Command) SetReadMaxPacketSize(size int) {
	if size <= 0 {
		size = ppacket.DefaultMaxPacketSize
	}
	p.readMaxPacketSize = size
}

func (p *Command) SetWriteMaxPacketSize(size int) {
	if size <= 0 {
		size = ppacket.DefaultMaxPacketSize
	}
	p.writeMaxPacketSize = size
}

// EncodePacket encodes a packet with this command's write packet size limit.
func (p *Command) EncodePacket(typ byte, data []byte) ([]byte, error) {
	return ppacket.Encode(typ, data, p.writeMaxPacketSize)
}

func (p *Command) SetDictionary(dict map[string]uint16) {
	p.codec.SetDictionary(dict)
}

func (p *Command) SetDataCompression(compression bool) {
	p.codec.SetDataCompression(compression)
}

// EncodeMessage encodes a message with this command's route dictionary and
// compression options.
func (p *Command) EncodeMessage(m *pmessage.Message) ([]byte, error) {
	return p.codec.EncodeMessage(m)
}

// DecodeMessage decodes a message with this command's route dictionary.
func (p *Command) DecodeMessage(data []byte) (pmessage.Message, error) {
	return p.codec.DecodeMessage(data)
}

// HandshakeCommand is the packet handler for the initial client handshake.
// It transitions the agent from AgentStarted to AgentWaitAck and sends the
// pre-encoded handshake bytes.
func HandshakeCommand(agent *Agent, _ *ppacket.Packet) {
	if !agent.state.CompareAndSwap(AgentStarted, AgentWaitAck) {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Warnf("[sid = %s,uid = %d] Handshake ignored in state %d",
				agent.SID(), agent.UID(), agent.State())
		}
		return
	}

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
// It transitions the agent from AgentWaitAck to AgentWorking state.
func HandshakeACKCommand(agent *Agent, _ *ppacket.Packet) {
	if !agent.state.CompareAndSwap(AgentWaitAck, AgentWorking) {
		if clog.PrintLevel(zapcore.DebugLevel) {
			clog.Warnf("[sid = %s,uid = %d] HandshakeACK ignored in state %d",
				agent.SID(), agent.UID(), agent.State())
		}
		return
	}

	if clog.PrintLevel(zapcore.DebugLevel) {
		clog.Debugf("[sid = %s,uid = %d] Request handshakeACK. [address = %s]",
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

	msg, err := agent.cmd.DecodeMessage(pkg.Data())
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
