package cherryDiscovery

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cnats "github.com/cherry-game/cherry/net/nats"
	cproto "github.com/cherry-game/cherry/net/proto"
	cprofile "github.com/cherry-game/cherry/profile"
	"github.com/nats-io/nats.go"
	"google.golang.org/protobuf/proto"
)

// Discovery subject formats.
const (
	baseSubjectFormat     = "cherry.%s.discovery.%s"
	eventSubjectFormat    = "cherry.%s.discovery.%s.event"
	requestSubjectFormat  = "cherry.%s.discovery.%s.request"
	wildcardSubjectFormat = "cherry.%s.discovery.%s.>"
)

// Discovery message headers.
const (
	actionHeader = "action"         // NATS header key carrying the action name
	targetHeader = "target_node_id" // optional NATS header key limiting an action to one node
)

// Worker -> master request actions.
const (
	actionRegister          = "register"           // register or refresh the worker's member info
	actionHeartbeat         = "heartbeat"          // worker liveness heartbeat
	actionUpdateRequest     = "update_request"     // worker asks the master to update its member settings
	actionUnregisterRequest = "unregister_request" // worker asks the master to remove it
)

// Master -> node actions and master-internal actions.
const (
	actionAdd              = "add"               // a member was added or its registration changed
	actionUpdate           = "update"            // a member's settings changed
	actionRemove           = "remove"            // a member was removed
	actionRegisterReply    = "register_reply"    // full member list snapshot for the registering worker
	actionRegisterRequired = "register_required" // ask an unknown worker to register again
	actionCheckTimeout     = "check_timeout"     // trigger a serialized timeout scan on the master
)

// natsPublisher is the minimal publish dependency used by discovery. The real
// implementation is the discovery NATS connect; tests can inject a fake.
type natsPublisher interface {
	PublishMsg(msg *nats.Msg) error
}

// ComponentMaster implements NATS-based master/worker discovery.
//
// Protocol overview:
//  1. Start a single master node first.
//  2. Subjects under cherry.<prefix>.discovery.<masterID>:
//     - .event: subscribed by all nodes; carries master broadcasts, register_reply
//     snapshots and register_required hints.
//     - .request: subscribed by the master only; carries worker requests
//     (register/update_request/unregister_request/heartbeat) and master
//     internal check_timeout. Workers never see each other's requests.
//     The master subscribes with a wildcard (cherry.<prefix>.discovery.<masterID>.>)
//     so all actions are handled by one subscription callback in order.
//  3. Workers send register / update_request / unregister_request / heartbeat
//     requests to the master. The master is the single writer for membership: it
//     applies changes and broadcasts add / update / remove, and sends targeted
//     register_reply (full member snapshot) / register_required messages on the
//     event subject using the target_node_id header.
//  4. Workers periodically send heartbeats on the request subject; the master
//     publishes a check_timeout action there to evict timed-out members and
//     broadcasts remove on the event subject.
//  5. Workers send an unregister_request on shutdown.
//
// The local node's member lives in memberMap under app.NodeID(); there is no
// separate copy. lastAtMap stores heartbeat timestamps on the master.
// ctx/cancel control the lifecycle of background goroutines (ticker, heartbeat check).
type ComponentMaster struct {
	ComponentDefault
	prefix            string                         // NATS subject prefix (default "node")
	eventSubject      string                         // master -> nodes subject (all nodes subscribe)
	requestSubject    string                         // worker -> master subject (master only)
	lastAtMap         sync.Map                       // key:nodeID, value:int64 (heartbeat timestamps, master only)
	heartbeatInterval time.Duration                  // worker heartbeat interval (configurable)
	masterID          string                         // the designated master node ID from config
	ctx               context.Context                // lifecycle context for background goroutines
	cancel            context.CancelFunc             // cancel func
	registered        atomic.Bool                    // worker has received its initial member list
	connect           *cnats.Connect                 // NATS connect for subscribe/lifecycle
	publisher         natsPublisher                  // publishes discovery messages (defaults to connect)
	actionHandlers    map[string]func(msg *nats.Msg) // action -> handler, built in init
}

func (m *ComponentMaster) Mode() string {
	return "nats"
}

// Init sets up the master component: loads local member info, builds the
// event/request subjects, registers action handlers and subscribes to the
// proper subject for its role. Background loops are started later by OnRunning.
func (m *ComponentMaster) Init() {
	m.init()
}

// UpdateSetting updates a single setting on this member (including local
// listeners) and notifies the master (worker) or broadcasts the change (master).
func (m *ComponentMaster) UpdateSetting(key, value string) {
	m.ComponentDefault.UpdateSetting(key, value)
	m.sendUpdateMember(m.selfMember())
}

// UpdateSettings updates multiple settings on this member (including local
// listeners) and notifies the master (worker) or broadcasts the change (master).
func (m *ComponentMaster) UpdateSettings(setting map[string]string) {
	m.ComponentDefault.UpdateSettings(setting)
	m.sendUpdateMember(m.selfMember())
}

// selfMember returns the current immutable self-member snapshot.
func (m *ComponentMaster) selfMember() *cproto.Member {
	member, found := m.GetProtoMember(m.App().NodeID())
	if !found {
		return nil
	}

	return member
}

// OnStop performs a graceful shutdown: background loops are cancelled first,
// then workers send an unregister request before the NATS connection closes.
func (m *ComponentMaster) OnStop() {
	if m.cancel != nil {
		m.cancel()
	}

	if m.isClient() {
		m.sendUnregister(m.App().NodeID())
		clog.Debugf("[OnStop] NodeID = %s is unregister", m.App().NodeID())
	}

	if m.connect != nil {
		// Publish is async: flush pending messages (e.g. unregister_request)
		// to the NATS server before closing the connection. A timeout just
		// means we stop waiting and close anyway.
		_ = m.connect.FlushTimeout(time.Second)
		m.connect.Close()
	}
}

// OnRunning starts the discovery background loops once the application is
// running: the master starts timeout checking, workers start heartbeat/register.
func (m *ComponentMaster) OnRunning() {
	if m.isMaster() {
		go m.heartbeatCheck()
	} else {
		go m.clientTicker()
	}
}

func (m *ComponentMaster) isMaster() bool {
	return m.App().NodeID() == m.masterID
}

func (m *ComponentMaster) isClient() bool {
	return m.App().NodeID() != m.masterID
}

// buildSubject formats the discovery base subject from prefix and masterID.
func (m *ComponentMaster) buildSubject() string {
	return fmt.Sprintf(baseSubjectFormat, m.prefix, m.masterID)
}

// buildEventSubject formats the event subject subscribed by all nodes.
func (m *ComponentMaster) buildEventSubject() string {
	return fmt.Sprintf(eventSubjectFormat, m.prefix, m.masterID)
}

// buildRequestSubject formats the master-only request subject.
func (m *ComponentMaster) buildRequestSubject() string {
	return fmt.Sprintf(requestSubjectFormat, m.prefix, m.masterID)
}

// buildWildcardSubject formats the master subscription covering event and
// request subjects.
func (m *ComponentMaster) buildWildcardSubject() string {
	return fmt.Sprintf(wildcardSubjectFormat, m.prefix, m.masterID)
}

// init performs the full initialization sequence:
// load local member → register action handlers → build subjects → subscribe.
func (m *ComponentMaster) init() {
	m.loadThisMember()
	m.initActionHandlers()

	m.eventSubject = m.buildEventSubject()
	m.requestSubject = m.buildRequestSubject()

	// Build cancel context for background goroutine lifecycle
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.heartbeatInterval = m.resolveHeartbeatInterval()

	m.subscribeAll()

	clog.Infof("[init] Discovery = %s is init. [isMaster = %v, nodeID = %s]", m.Mode(), m.isMaster(), m.App().NodeID())
}

// loadThisMember reads NATS/member config from profile and constructs the local member.
// Config path: cluster.<mode>  e.g. cluster.nats
func (m *ComponentMaster) loadThisMember() {
	config := cprofile.GetConfig("cluster").GetConfig(m.Mode())
	if config.LastError() != nil {
		clog.Fatalf("[loadMember] Nats config not found. err = %v", config.LastError())
	}

	m.prefix = config.GetString("prefix", "node")

	m.masterID = config.GetString("master_node_id")
	if m.masterID == "" {
		clog.Fatal("[loadMember] Master node id not in config.")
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

// subscribeAll subscribes to the discovery subjects. Workers subscribe only to
// the event subject; the master subscribes with a wildcard covering both event
// and request subjects, so every discovery action is handled by its single
// subscription callback in order.
func (m *ComponentMaster) subscribeAll() {
	subject := m.eventSubject
	if m.isMaster() {
		subject = m.buildWildcardSubject()
	}

	err := m.connect.Subscribe(subject, func(msg *nats.Msg) {
		m.handleMessage(msg)
	})
	if err != nil {
		clog.Warnf("[subscribeAll] fail. subject = %s, err = %s", subject, err)
	}
}

// publishAction publishes a payload on the event subject with the action
// carried in the NATS message header.
func (m *ComponentMaster) publishAction(action string, payload []byte) error {
	return m.publishOn(m.eventSubject, action, "", payload)
}

// publishActionTo publishes an action targeted at one node on the event
// subject. All nodes receive it; only the target node handles it.
func (m *ComponentMaster) publishActionTo(action, targetNodeID string, payload []byte) error {
	return m.publishOn(m.eventSubject, action, targetNodeID, payload)
}

// publishRequest publishes a request on the master-only request subject.
func (m *ComponentMaster) publishRequest(action string, payload []byte) error {
	return m.publishOn(m.requestSubject, action, "", payload)
}

func (m *ComponentMaster) publishOn(subject, action, targetNodeID string, payload []byte) error {
	msg := &nats.Msg{
		Subject: subject,
		Header:  nats.Header{},
		Data:    payload,
	}
	msg.Header.Set(actionHeader, action)
	if targetNodeID != "" {
		msg.Header.Set(targetHeader, targetNodeID)
	}

	if m.publisher == nil {
		return fmt.Errorf("discovery connect is not connected")
	}

	return m.publisher.PublishMsg(msg)
}

// initActionHandlers registers the discovery action handlers.
func (m *ComponentMaster) initActionHandlers() {
	m.actionHandlers = map[string]func(msg *nats.Msg){
		actionRegister:          m.handleRegisterAction,
		actionRegisterReply:     m.handleRegisterReplyAction,
		actionAdd:               m.handleAddAction,
		actionUpdateRequest:     m.handleUpdateRequestAction,
		actionUpdate:            m.handleUpdateAction,
		actionUnregisterRequest: m.handleUnregisterRequestAction,
		actionRemove:            m.handleRemoveAction,
		actionHeartbeat:         m.handleHeartbeatAction,
		actionRegisterRequired:  m.handleRegisterRequiredAction,
		actionCheckTimeout:      m.handleCheckTimeoutAction,
	}
}

func (m *ComponentMaster) handleMessage(msg *nats.Msg) {
	if msg == nil {
		return
	}

	action := msg.Header.Get(actionHeader)
	handler, found := m.actionHandlers[action]
	if !found {
		clog.Warnf("[handleMessage] unknown action. action = %s", action)
		return
	}

	handler(msg)
}

func (m *ComponentMaster) handleRegisterAction(msg *nats.Msg) {
	if !m.isMaster() {
		return
	}

	newMember, err := m.bytes2Member(msg.Data)
	if err != nil {
		clog.Warnf("[handleRegister] bytes to Member error. err = %s", err)
		return
	}

	// Never let a worker overwrite the master's own member entry.
	if newMember.NodeID == m.App().NodeID() {
		return
	}

	// Initialize heartbeat timestamp to now so the new member isn't
	// immediately considered timed out.
	m.lastAtMap.Store(newMember.NodeID, time.Now().UnixMilli())

	memberChanged := false
	if existing, found := m.GetProtoMember(newMember.NodeID); found {
		if !proto.Equal(existing, newMember) {
			m.ComponentDefault.UpdateMember(newMember)
			memberChanged = true
		}
	} else {
		m.ComponentDefault.AddMember(newMember)
		memberChanged = true
	}

	if memberChanged {
		if err = m.publishAction(actionAdd, msg.Data); err != nil {
			clog.Warnf("[handleRegister] broadcast add fail. err = %s", err)
		}
	}

	memberListBytes, err := m.memberList2Bytes()
	if err != nil {
		clog.Warnf("[handleRegister] member list marshal fail. err = %s", err)
		return
	}
	if err = m.publishActionTo(actionRegisterReply, newMember.NodeID, memberListBytes); err != nil {
		clog.Warnf("[handleRegister] reply member list fail. err = %s", err)
	}
}

func (m *ComponentMaster) handleRegisterReplyAction(msg *nats.Msg) {
	if m.isMaster() {
		return
	}

	if msg.Header.Get(targetHeader) != m.App().NodeID() {
		return
	}

	clog.Infof("[sendRegister2Master] OK. master = %s", m.masterID)

	if err := m.applyMemberList(msg.Data); err != nil {
		clog.Warnf("[sendRegister2Master] Rsp data error. err = %s", err)
		return
	}

	m.registered.Store(true)
}

// canApplyBroadcast reports whether this worker is allowed to apply membership
// broadcasts (registered workers only; the master applies changes directly).
func (m *ComponentMaster) canApplyBroadcast() bool {
	return m.isClient() && m.registered.Load()
}

func (m *ComponentMaster) handleAddAction(msg *nats.Msg) {
	if !m.canApplyBroadcast() {
		return
	}

	addMember, err := m.bytes2Member(msg.Data)
	if err != nil {
		clog.Warnf("[handleAdd] bytes to Member error. err = %s", err)
		return
	}

	if addMember.NodeID == m.App().NodeID() {
		return
	}

	if !m.ComponentDefault.UpdateMember(addMember) {
		m.ComponentDefault.AddMember(addMember)
	}
}

// applyMemberList makes the local member table match the authoritative snapshot
// from the master: stale members not in the snapshot are removed, and snapshot
// members are added or updated.
func (m *ComponentMaster) applyMemberList(data []byte) error {
	memberList, err := m.bytes2MemberList(data)
	if err != nil {
		return err
	}

	selfNodeID := m.App().NodeID()
	snapshot := make(map[string]*cproto.Member, len(memberList.GetList()))
	for _, member := range memberList.GetList() {
		if member.NodeID == "" || member.NodeID == selfNodeID {
			continue
		}
		snapshot[member.NodeID] = member
	}

	var staleNodeIDs []string
	m.memberMap.Range(func(key, value any) bool {
		nodeID, ok := key.(string)
		if !ok || nodeID == selfNodeID {
			return true
		}
		if _, found := snapshot[nodeID]; !found {
			staleNodeIDs = append(staleNodeIDs, nodeID)
		}
		return true
	})

	for _, nodeID := range staleNodeIDs {
		m.RemoveMember(nodeID)
	}

	for _, member := range snapshot {
		if !m.ComponentDefault.UpdateMember(member) {
			m.ComponentDefault.AddMember(member)
		}
	}

	return nil
}

func (m *ComponentMaster) handleUpdateRequestAction(msg *nats.Msg) {
	if !m.isMaster() {
		return
	}

	member, err := m.bytes2Member(msg.Data)
	if err != nil {
		clog.Warnf("[handleUpdate] bytes to member error. err = %s", err)
		return
	}

	if member.NodeID == m.App().NodeID() {
		return
	}

	if !m.ComponentDefault.UpdateMember(member) {
		return
	}

	m.lastAtMap.Store(member.NodeID, time.Now().UnixMilli())
	if err = m.publishAction(actionUpdate, msg.Data); err != nil {
		clog.Warnf("[handleUpdateRequest] broadcast update fail. err = %s", err)
	}
}

func (m *ComponentMaster) handleUpdateAction(msg *nats.Msg) {
	if !m.canApplyBroadcast() {
		return
	}

	member, err := m.bytes2Member(msg.Data)
	if err != nil {
		clog.Warnf("[handleUpdate] bytes to member error. err = %s", err)
		return
	}

	m.applyUpdate(member)
}

func (m *ComponentMaster) handleUnregisterRequestAction(msg *nats.Msg) {
	if !m.isMaster() {
		return
	}

	nodeID, err := m.bytes2NodeID(msg.Data)
	if err != nil {
		clog.Warnf("[handleUnregisterRequest] bytes to NodeID error. err = %s", err)
		return
	}

	if nodeID == m.App().NodeID() {
		return
	}

	m.RemoveMember(nodeID)
	if err = m.publishAction(actionRemove, msg.Data); err != nil {
		clog.Warnf("[handleUnregisterRequest] broadcast remove fail. err = %s", err)
	}
}

func (m *ComponentMaster) handleRemoveAction(msg *nats.Msg) {
	if !m.canApplyBroadcast() {
		return
	}

	nodeID, err := m.bytes2NodeID(msg.Data)
	if err != nil {
		clog.Warnf("[handleRemove] bytes to NodeID error. err = %s", err)
		return
	}

	// Never remove self via this path.
	if nodeID == m.App().NodeID() {
		return
	}

	m.RemoveMember(nodeID)
}

func (m *ComponentMaster) handleHeartbeatAction(msg *nats.Msg) {
	if !m.isMaster() {
		return
	}

	nodeID, err := m.bytes2NodeID(msg.Data)
	if err != nil {
		clog.Warnf("[handleHeartbeat] bytes to NodeID error. err = %v", err)
		return
	}

	if !m.updateNodeLastAt(nodeID) {
		// Unknown node: tell it to send a full registration.
		if err = m.publishActionTo(actionRegisterRequired, nodeID, nil); err != nil {
			clog.Warnf("[handleHeartbeat] publish register_required fail. err = %s", err)
		}
	}
}

func (m *ComponentMaster) handleRegisterRequiredAction(msg *nats.Msg) {
	if m.isMaster() {
		return
	}

	if msg.Header.Get(targetHeader) != m.App().NodeID() {
		return
	}

	m.registered.Store(false)
}

func (m *ComponentMaster) handleCheckTimeoutAction(_ *nats.Msg) {
	if !m.isMaster() {
		return
	}

	m.checkMemberTimeout()
}

// resolveHeartbeatInterval returns the configured worker heartbeat interval,
// clamped so the heartbeat timeout can still cover at least three intervals.
func (m *ComponentMaster) resolveHeartbeatInterval() time.Duration {
	intervalSec := m.App().Settings().GetInt64("cluster_heartbeat_interval", 1)
	if intervalSec < 1 {
		intervalSec = 1
	}

	timeoutSec := m.App().Settings().GetInt64("cluster_heartbeat_timeout", 3)
	if timeoutSec > 0 && intervalSec*2 >= timeoutSec {
		intervalSec = timeoutSec / 3
		if intervalSec < 1 {
			intervalSec = 1
		}
		clog.Warnf("[init] heartbeat interval is too large for the timeout; adjusted. [interval = %ds, timeout = %ds]", intervalSec, timeoutSec)
	}

	return time.Duration(intervalSec) * time.Second
}

// clientTicker runs on worker nodes after the application reaches running state.
// It drives the worker lifecycle from one goroutine: while not registered it
// sends register requests periodically until the master's register_reply
// snapshot is applied; once registered it sends periodic heartbeats.
func (m *ComponentMaster) clientTicker() {
	m.registered.Store(false)

	var lastRegisterAt time.Time
	tryRegister := func() {
		if time.Since(lastRegisterAt) < m.connect.Timeout() {
			return
		}
		lastRegisterAt = time.Now()
		m.sendRegister2Master()
	}

	tryRegister()

	ticker := time.NewTicker(m.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			clog.Info("[clientTicker] Is exit.")
			return
		case <-ticker.C:
			if m.ctx.Err() != nil {
				return
			}
			if !m.registered.Load() {
				tryRegister()
				continue
			}
			m.sendHeartbeat2Master()
		}
	}
}

// sendHeartbeat2Master sends a heartbeat message to the master. The master
// publishes actionRegisterRequired if the node is unknown.
func (m *ComponentMaster) sendHeartbeat2Master() {
	nodeIDBytes, err := m.NodeID2Bytes(m.App().NodeID())
	if err != nil {
		clog.Warnf("[sendHeartbeat2Master] NodeID to bytes error. err = %s", err)
		return
	}

	if err = m.publishRequest(actionHeartbeat, nodeIDBytes); err != nil {
		clog.Warnf("[sendHeartbeat2Master] Fail. master = %s, err = %s", m.masterID, err)
	}
}

// sendRegister2Master publishes a full registration request. The targeted
// register_reply snapshot is applied asynchronously by handleRegisterReplyAction.
func (m *ComponentMaster) sendRegister2Master() {
	selfMember := m.selfMember()
	if selfMember == nil {
		clog.Warnf("[sendRegister2Master] local member is not in the member table. nodeID = %s", m.App().NodeID())
		return
	}

	memberBytes, err := m.member2Bytes(selfMember)
	if err != nil {
		clog.Warnf("[sendRegister2Master] member marshal error. err = %s", err)
		return
	}

	if err = m.publishRequest(actionRegister, memberBytes); err != nil {
		clog.Warnf("[sendRegister2Master] Fail. master = %s, err = %s", m.masterID, err)
	}
}

// sendUpdateMember sends a settings update to the master (workers) or
// broadcasts it directly (master).
func (m *ComponentMaster) sendUpdateMember(member *cproto.Member) {
	if member == nil {
		return
	}

	memberBytes, err := m.member2Bytes(member)
	if err != nil {
		clog.Warnf("[sendUpdateMember] member marshal error. err = %s", err)
		return
	}

	if m.isMaster() {
		if err = m.publishAction(actionUpdate, memberBytes); err != nil {
			clog.Warnf("[sendUpdateMember] Fail. master = %s, err = %s", m.masterID, err)
		}
		return
	}

	if err = m.publishRequest(actionUpdateRequest, memberBytes); err != nil {
		clog.Warnf("[sendUpdateMember] Fail. master = %s, err = %s", m.masterID, err)
	}
}

// publishNodeIDAction publishes a NodeID payload with the given action.
// request selects the master-only request subject; otherwise the event subject
// is used.
func (m *ComponentMaster) publishNodeIDAction(action, nodeID string, request bool) {
	nodeBytes, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		clog.Warnf("[publishNodeIDAction] NodeID2Bytes error. action = %s, err = %s", action, err)
		return
	}

	if request {
		err = m.publishRequest(action, nodeBytes)
	} else {
		err = m.publishAction(action, nodeBytes)
	}
	if err != nil {
		clog.Warnf("[publishNodeIDAction] Publish fail. action = %s, err = %s", action, err)
	}
}

// sendUnregister asks the master to remove this worker from the member table.
func (m *ComponentMaster) sendUnregister(nodeID string) {
	m.publishNodeIDAction(actionUnregisterRequest, nodeID, true)
}

// sendRemove broadcasts a removal event from the master.
func (m *ComponentMaster) sendRemove(nodeID string) {
	m.publishNodeIDAction(actionRemove, nodeID, false)
}

// heartbeatCheck runs on the master node: every second it publishes a
// check_timeout action on the discovery subject. The master's single
// subscription callback performs the actual scan, so timeout removals are
// serialized with register/update/unregister/heartbeat processing.
func (m *ComponentMaster) heartbeatCheck() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			clog.Info("[heartbeatCheck] check is exit.")
			return
		case <-ticker.C:
			if err := m.publishRequest(actionCheckTimeout, nil); err != nil {
				clog.Warnf("[heartbeatCheck] publish check_timeout fail. err = %s", err)
			}
		}
	}
}

// memberTimeout reports whether the given member's latest heartbeat timestamp
// has exceeded its configured heartbeat timeout. A member with no recorded
// timestamp is treated as just seen: the current time is recorded and the member
// is not evicted this round.
func (m *ComponentMaster) memberTimeout(protoMember *cproto.Member, nowMillis int64) bool {
	value, found := m.lastAtMap.Load(protoMember.NodeID)
	if !found {
		m.lastAtMap.Store(protoMember.NodeID, nowMillis)
		// The member may have been removed concurrently; drop the timestamp
		// instead of leaving an entry that would never be cleaned up.
		if _, ok := m.GetProtoMember(protoMember.NodeID); !ok {
			m.lastAtMap.Delete(protoMember.NodeID)
		}
		return false
	}

	lastAtMillis, ok := value.(int64)
	if !ok {
		m.lastAtMap.Store(protoMember.NodeID, nowMillis)
		return false
	}

	return lastAtMillis+protoMember.HeartbeatTimeout < nowMillis
}

// isNodeTimeout looks up the member and delegates to memberTimeout.
func (m *ComponentMaster) isNodeTimeout(nodeID string, nowMillis int64) bool {
	member, found := m.GetProtoMember(nodeID)
	if !found {
		return false
	}

	return m.memberTimeout(member, nowMillis)
}

// checkMemberTimeout scans all known members and evicts those whose last
// heartbeat timestamp exceeds their configured heartbeat timeout. The local
// node is never evicted. Each candidate is re-checked right before removal as
// a defensive guard for direct/concurrent callers (production calls are
// serialized by the single discovery subscription callback).
func (m *ComponentMaster) checkMemberTimeout() {
	now := time.Now().UnixMilli()
	selfNodeID := m.App().NodeID()

	var timeoutNodeIDS []string
	m.memberMap.Range(func(key, value any) bool {
		protoMember, ok := value.(*cproto.Member)
		if !ok {
			clog.Warnf("[checkMemberTimeout] Member type error. Member = %v", value)
			return true
		}

		if protoMember.NodeID == selfNodeID {
			return true
		}

		if m.memberTimeout(protoMember, now) {
			timeoutNodeIDS = append(timeoutNodeIDS, protoMember.NodeID)
		}

		return true
	})

	for _, nodeID := range timeoutNodeIDS {
		if !m.isNodeTimeout(nodeID, time.Now().UnixMilli()) {
			continue
		}

		m.RemoveMember(nodeID)
		m.sendRemove(nodeID)
	}
}

// updateNodeLastAt records a heartbeat timestamp outside the immutable member
// entry, so frequent heartbeats do not clone members or take the write lock.
// Returns false when the member is unknown.
//
// The timestamp is stored before the existence check: a concurrent RemoveMember
// deletes both the member and its timestamp, but it may run between an existence
// check and the store. Re-checking after the store and dropping the timestamp if
// the member is gone closes that window.
func (m *ComponentMaster) updateNodeLastAt(nodeID string) bool {
	m.lastAtMap.Store(nodeID, time.Now().UnixMilli())

	if _, found := m.GetProtoMember(nodeID); !found {
		m.lastAtMap.Delete(nodeID)
		return false
	}

	return true
}

// RemoveMember deletes the member and its heartbeat timestamp.
func (m *ComponentMaster) RemoveMember(nodeID string) {
	m.lastAtMap.Delete(nodeID)
	m.ComponentDefault.RemoveMember(nodeID)
}

// applyUpdate applies a settings update broadcast by the master on workers.
// Updates only refresh members already present locally; an unknown node is
// ignored so a delayed broadcast cannot resurrect a removed member.
func (m *ComponentMaster) applyUpdate(member *cproto.Member) {
	if member.NodeID == m.App().NodeID() {
		return
	}

	m.ComponentDefault.UpdateMember(member)
}

// --- Serialization helpers ---

func (m *ComponentMaster) member2Bytes(member *cproto.Member) ([]byte, error) {
	// Clone before marshaling: protobuf Marshal may mutate message-internal
	// state, so the stored immutable member must not be marshaled directly.
	return m.App().Serializer().Marshal(member.Clone())
}

func (m *ComponentMaster) bytes2Member(data []byte) (*cproto.Member, error) {
	member := &cproto.Member{}
	err := m.App().Serializer().Unmarshal(data, member)
	if err != nil {
		return nil, err
	}

	if member.NodeID == "" || member.NodeType == "" {
		return nil, fmt.Errorf("invalid member: nodeID or nodeType is empty")
	}

	return member, nil
}

// memberList2Bytes builds a MemberList proto from snapshots of the current
// memberMap and serializes it.
func (m *ComponentMaster) memberList2Bytes() ([]byte, error) {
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

func (m *ComponentMaster) bytes2MemberList(data []byte) (*cproto.MemberList, error) {
	memberList := &cproto.MemberList{}
	err := m.App().Serializer().Unmarshal(data, memberList)
	if err != nil {
		return nil, err
	}
	return memberList, nil
}

func (m *ComponentMaster) NodeID2Bytes(nodeID string) ([]byte, error) {
	return m.App().Serializer().Marshal(&cproto.NodeID{Value: nodeID})
}

func (m *ComponentMaster) bytes2NodeID(data []byte) (string, error) {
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
		Address:          app.RpcAddress(),
		HeartbeatTimeout: clusterHeartbeatTimeout,
		Settings:         make(map[string]string),
	}
}
