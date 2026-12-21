package cherryDiscovery

import (
	"context"
	"fmt"
	"time"

	cerror "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cnats "github.com/cherry-game/cherry/net/nats"
	cproto "github.com/cherry-game/cherry/net/proto"
	cprofile "github.com/cherry-game/cherry/profile"
	"github.com/nats-io/nats.go"
)

// Discovery subject formats.
const (
	baseSubjectFormat    = "cherry.%s.discovery.%s"
	eventSubjectFormat   = "cherry.%s.discovery.%s.event"
	requestSubjectFormat = "cherry.%s.discovery.%s.request"
)

// Discovery message headers.
const (
	actionHeader = "action"         // NATS header key carrying the action name
	targetHeader = "target_node_id" // optional NATS header key limiting an action to one node
	epochHeader  = "server_epoch"   // server boot epoch attached to every message the server publishes
)

// Client -> server request actions.
const (
	actionRegister          = "register"           // register or refresh the client's member info
	actionHeartbeat         = "heartbeat"          // client liveness heartbeat
	actionUpdateRequest     = "update_request"     // client asks the server to update its member settings
	actionUnregisterRequest = "unregister_request" // client asks the server to remove it
)

// Server -> node actions and server-internal actions.
const (
	actionAdd              = "add"               // a member was added or its registration changed
	actionUpdate           = "update"            // a member's settings changed
	actionRemove           = "remove"            // a member was removed
	actionRegisterReply    = "register_reply"    // full member list snapshot for the registering client
	actionRegisterRequired = "register_required" // ask an unknown client to register again
	actionCheckTimeout     = "check_timeout"     // trigger a serialized timeout scan on the server
)

// natsPublisher is the minimal publish dependency used by discovery. The real
// implementation is the discovery NATS connect; tests can inject a fake.
type natsPublisher interface {
	PublishMsg(msg *nats.Msg) error
}

// componentMasterBase holds the shared state and helpers of ComponentMaster.
// Role-specific state and behavior live in componentMasterServer or componentMasterClient
// (see component_master_server.go / component_master_client.go).
type componentMasterBase struct {
	ComponentDefault
	prefix            string             // NATS subject prefix (default "node")
	eventSubject      string             // server -> nodes subject (all nodes subscribe)
	requestSubject    string             // client -> server subject (server only)
	heartbeatInterval time.Duration      // client heartbeat interval (configurable)
	serverID          string             // the designated server node ID from config (master_node_id)
	serverEpoch       string             // server boot epoch (generated at server init; "" on clients)
	ctx               context.Context    // lifecycle context for background goroutines
	cancel            context.CancelFunc // cancel func
	connect           *cnats.Connect     // NATS connect for subscribe/lifecycle
	publisher         natsPublisher      // publishes discovery messages (defaults to connect)
}

func (m *componentMasterBase) Mode() string {
	return "nats"
}

// selfMember returns the current immutable self-member snapshot.
func (m *componentMasterBase) selfMember() *cproto.Member {
	member, found := m.GetProtoMember(m.App().NodeID())
	if !found {
		return nil
	}

	return member
}

func (m *componentMasterBase) isServer() bool {
	return m.App().NodeID() == m.serverID
}

func (m *componentMasterBase) isClient() bool {
	return !m.isServer()
}

// buildSubject formats the discovery base subject from prefix and serverID.
func (m *componentMasterBase) buildSubject() string {
	return fmt.Sprintf(baseSubjectFormat, m.prefix, m.serverID)
}

// buildEventSubject formats the event subject subscribed by all nodes.
func (m *componentMasterBase) buildEventSubject() string {
	return fmt.Sprintf(eventSubjectFormat, m.prefix, m.serverID)
}

// buildRequestSubject formats the server-only request subject.
func (m *componentMasterBase) buildRequestSubject() string {
	return fmt.Sprintf(requestSubjectFormat, m.prefix, m.serverID)
}

// init runs the shared initialization sequence: subjects, lifecycle context
// and heartbeat interval. Role-specific initialization runs afterwards in the
// selected role's init.
func (m *componentMasterBase) init() {
	m.eventSubject = m.buildEventSubject()
	m.requestSubject = m.buildRequestSubject()

	// Build cancel context for background goroutine lifecycle
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.heartbeatInterval = m.resolveHeartbeatInterval()
}

// loadThisMember reads NATS/member config from profile and constructs the local member.
// Config path: cluster.<mode>  e.g. cluster.nats
func (m *componentMasterBase) loadThisMember() {
	config := cprofile.GetConfig("cluster").GetConfig(m.Mode())
	if config.LastError() != nil {
		clog.Fatalf("[loadMember] Nats config not found. err = %v", config.LastError())
	}

	m.prefix = config.GetString("prefix", "node")

	m.serverID = config.GetString("master_node_id")
	if m.serverID == "" {
		clog.Fatal("[loadMember] Server node id not in config.")
	}

	var err error
	m.connect, err = cnats.NewConnectFromConfig(config, "discovery")
	if err != nil {
		panic(err)
	}
	m.connect.Connect()
	m.publisher = m.connect

	// Register self in the local member table. The timeout scan skips self, so
	// no lastAtMap entry is needed for the local node.
	m.ComponentDefault.AddMember(NewMemberWithApp(m.App()))
}

// publishAction publishes a payload on the event subject with the action
// carried in the NATS message header.
func (m *componentMasterBase) publishAction(action string, payload []byte) error {
	return m.publishOn(m.eventSubject, action, "", payload)
}

// publishActionTo publishes an action targeted at one node on the event
// subject. All nodes receive it; only the target node handles it.
func (m *componentMasterBase) publishActionTo(action, targetNodeID string, payload []byte) error {
	return m.publishOn(m.eventSubject, action, targetNodeID, payload)
}

// publishRequest publishes a request on the server-only request subject.
func (m *componentMasterBase) publishRequest(action string, payload []byte) error {
	return m.publishOn(m.requestSubject, action, "", payload)
}

func (m *componentMasterBase) publishOn(subject, action, targetNodeID string, payload []byte) error {
	if m.publisher == nil {
		return cerror.Errorf("Discovery connect is not connected. subject = %s, action = %s", subject, action)
	}

	msg := &nats.Msg{
		Subject: subject,
		Header:  nats.Header{},
		Data:    payload,
	}
	msg.Header.Set(actionHeader, action)
	if targetNodeID != "" {
		msg.Header.Set(targetHeader, targetNodeID)
	}
	if m.serverEpoch != "" {
		msg.Header.Set(epochHeader, m.serverEpoch)
	}

	return m.publisher.PublishMsg(msg)
}

// publishPayload publishes payload with action on the request subject when
// request is true, otherwise on the event subject.
func (m *componentMasterBase) publishPayload(action string, payload []byte, request bool) error {
	if request {
		return m.publishRequest(action, payload)
	}
	return m.publishAction(action, payload)
}

// publishNodeIDAction publishes a NodeID payload with the given action.
// request selects the server-only request subject; otherwise the event subject
// is used.
func (m *componentMasterBase) publishNodeIDAction(action, nodeID string, request bool) {
	nodeBytes, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		clog.Warnf("Publish nodeID action error. action = %s, err = %s", action, err)
		return
	}

	if err = m.publishPayload(action, nodeBytes, request); err != nil {
		clog.Warnf("Publish nodeID action error. action = %s, err = %s", action, err)
	}
}

// publishMember publishes a member payload with the given action. request
// selects the server-only request subject; otherwise the event subject is used.
func (m *componentMasterBase) publishMember(action string, member *cproto.Member, request bool) {
	if member == nil {
		return
	}

	memberBytes, err := m.member2Bytes(member)
	if err != nil {
		clog.Warnf("Publish member error. action = %s, err = %s", action, err)
		return
	}

	if err = m.publishPayload(action, memberBytes, request); err != nil {
		clog.Warnf("Publish member error. action = %s, err = %s", action, err)
	}
}

// isTargetedToMe reports whether msg's target_node_id header addresses this node.
func (m *componentMasterBase) isTargetedToMe(msg *nats.Msg) bool {
	return msg.Header.Get(targetHeader) == m.App().NodeID()
}

// resolveHeartbeatInterval returns the configured client heartbeat interval,
// clamped so the heartbeat timeout can still cover at least three intervals.
func (m *componentMasterBase) resolveHeartbeatInterval() time.Duration {
	intervalSec := m.App().Settings().GetInt64("cluster_heartbeat_interval", 1)
	if intervalSec < 1 {
		intervalSec = 1
	}

	timeoutSec := m.App().Settings().GetInt64("cluster_heartbeat_timeout", 3)
	if timeoutSec > 0 && intervalSec*2 >= timeoutSec {
		configuredSec := intervalSec
		intervalSec = timeoutSec / 3
		if intervalSec < 1 {
			intervalSec = 1
		}

		clog.Warnf("Initialize heartbeat interval is too large for the timeout; adjusted. [interval = %ds, adjusted = %ds, timeout = %ds]",
			configuredSec,
			intervalSec,
			timeoutSec,
		)
	}

	return time.Duration(intervalSec) * time.Second
}

// upsertMember replaces an existing member entry or adds a new one.
func (m *componentMasterBase) upsertMember(member *cproto.Member) {
	if !m.ComponentDefault.UpdateMember(member) {
		m.ComponentDefault.AddMember(member)
	}
}

// --- Serialization helpers ---

func (m *componentMasterBase) member2Bytes(member *cproto.Member) ([]byte, error) {
	// Clone before marshaling: protobuf Marshal may mutate message-internal
	// state, so the stored immutable member must not be marshaled directly.
	return m.App().Serializer().Marshal(member.Clone())
}

func (m *componentMasterBase) bytes2Member(data []byte) (*cproto.Member, error) {
	member := &cproto.Member{}
	err := m.App().Serializer().Unmarshal(data, member)
	if err != nil {
		return nil, err
	}

	if member.NodeID == "" || member.NodeType == "" {
		return nil, cerror.Error("invalid member: nodeID or nodeType is empty")
	}

	return member, nil
}

// decodeMember decodes a member payload for the given action, logging a warning
// when the payload is invalid.
func (m *componentMasterBase) decodeMember(data []byte, action string) (*cproto.Member, bool) {
	member, err := m.bytes2Member(data)
	if err != nil {
		clog.Warnf("Bytes to member error. action = %s, err = %s", action, err)
		return nil, false
	}

	return member, true
}

// decodeNodeID decodes a NodeID payload for the given action, logging a warning
// when the payload is invalid.
func (m *componentMasterBase) decodeNodeID(data []byte, action string) (string, bool) {
	nodeID, err := m.bytes2NodeID(data)
	if err != nil {
		clog.Warnf("[%s] bytes to NodeID error. err = %s", action, err)
		return "", false
	}

	return nodeID, true
}

// memberList2Bytes builds a MemberList proto from snapshots of the current
// memberMap and serializes it.
func (m *componentMasterBase) memberList2Bytes() ([]byte, error) {
	memberList := &cproto.MemberList{}
	m.memberMap.Range(func(key, value any) bool {
		member, ok := value.(*cproto.Member)
		if !ok {
			return true
		}
		memberList.List = append(memberList.List, member.Clone())
		return true
	})

	return m.App().Serializer().Marshal(memberList)
}

func (m *componentMasterBase) bytes2MemberList(data []byte) (*cproto.MemberList, error) {
	memberList := &cproto.MemberList{}
	err := m.App().Serializer().Unmarshal(data, memberList)
	if err != nil {
		return nil, err
	}
	return memberList, nil
}

func (m *componentMasterBase) NodeID2Bytes(nodeID string) ([]byte, error) {
	return m.App().Serializer().Marshal(&cproto.NodeID{Value: nodeID})
}

func (m *componentMasterBase) bytes2NodeID(data []byte) (string, error) {
	nodeIDProto := &cproto.NodeID{}
	err := m.App().Serializer().Unmarshal(data, nodeIDProto)
	if err != nil {
		return "", err
	}
	return nodeIDProto.Value, nil
}

// NewMemberWithApp creates a *cproto.Member populated from the application's node identity.
// HeartbeatTimeout is read from the "cluster_heartbeat_timeout" setting (default 3s).
func NewMemberWithApp(app cfacade.IApplication) *cproto.Member {
	clusterHeartbeatTimeout := app.Settings().GetInt64("cluster_heartbeat_timeout", 3) * time.Second.Milliseconds()

	return &cproto.Member{
		NodeID:           app.NodeID(),
		NodeType:         app.NodeType(),
		HeartbeatTimeout: clusterHeartbeatTimeout,
		Settings:         make(map[string]string),
	}
}
