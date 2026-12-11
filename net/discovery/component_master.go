package cherryDiscovery

import (
	"context"
	"fmt"
	"sync"
	"time"

	ctime "github.com/cherry-game/cherry/extend/time"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cnats "github.com/cherry-game/cherry/net/nats"
	cproto "github.com/cherry-game/cherry/net/proto"
	cprofile "github.com/cherry-game/cherry/profile"
	"github.com/nats-io/nats.go"
)

// registerRequired is a marker byte sent back to unknown heartbeat senders
// to trigger a full registration request.
var registerRequired = []byte{0x01}

// ComponentMaster implements NATS-based master/worker discovery.
//
// Protocol overview:
//  1. Start a single master node first.
//  2. Worker nodes send a register message (cherry.<prefix>.discovery.<masterID>.register) to the master.
//  3. The master replies with the full member list and broadcasts the new member via add subject.
//  4. Workers periodically send heartbeat messages; the master removes members that time out.
//  5. Workers broadcast remove messages on shutdown.
//
// natsSubjects holds the NATS subject strings built from prefix and masterID.
// The local node's member lives in memberMap under app.NodeID(); there is no
// separate copy. lastAtMap stores heartbeat timestamps on the master.
// ctx/cancel control the lifecycle of background goroutines (ticker, heartbeat check).
type (
	ComponentMaster struct {
		ComponentDefault
		natsSubjects
		lastAtMap         sync.Map           // key:nodeID, value:int64 (heartbeat timestamps, master only)
		heartbeatInterval time.Duration      // worker heartbeat interval (configurable)
		masterID          string             // the designated master node ID from config
		ctx               context.Context    // lifecycle context for background goroutines
		cancel            context.CancelFunc // cancel func
		replySubject      string             // reply subject base for RequestSync responses
		publishConnect    *cnats.Connect     // send: Publish/RequestSync/ReplySync
		subscribeConnect  *cnats.Connect     // receive: Subscribe
	}

	natsSubjects struct {
		prefix           string // NATS subject prefix (default "node")
		registerSubject  string // master: receive register; worker: send register
		addSubject       string // master: broadcast add; worker: receive add
		updateSubject    string // both: receive update notifications
		removeSubject    string // both: receive remove notifications
		heartbeatSubject string // master: receive heartbeat; worker: send heartbeat
	}
)

func (m *ComponentMaster) Mode() string {
	return "nats"
}

// Init sets up the master component: loads local member info, builds NATS subjects,
// and starts the appropriate subscriptions and background loops based on role.
func (m *ComponentMaster) Init() {
	m.init()
}

// UpdateSetting updates a single setting on this member and broadcasts the change.
func (m *ComponentMaster) UpdateSetting(key, value string) {
	member := m.updateSelfSettings(map[string]string{key: value})
	m.sendUpdateMember(member)
}

// UpdateSettings updates multiple settings on this member and broadcasts the change.
func (m *ComponentMaster) UpdateSettings(setting map[string]string) {
	member := m.updateSelfSettings(setting)
	m.sendUpdateMember(member)
}

// updateSelfSettings publishes a new immutable copy of the local node's member
// with the given settings applied. memberMap is the single source of truth;
// writers are serialized by mutex so concurrent settings updates cannot lose
// changes. Returns nil when the local member is not in the table.
func (m *ComponentMaster) updateSelfSettings(settings map[string]string) *cproto.Member {
	selfNodeID := m.App().NodeID()

	m.mutex.Lock()
	updated, found := m.GetCloneMember(selfNodeID)
	if !found {
		m.mutex.Unlock()
		return nil
	}

	for key, value := range settings {
		updated.UpdateSetting(key, value)
	}

	m.memberMap.Store(selfNodeID, updated)
	m.mutex.Unlock()

	return updated
}

// selfMember returns the current immutable self-member snapshot.
func (m *ComponentMaster) selfMember() *cproto.Member {
	member, found := m.GetProtoMember(m.App().NodeID())
	if !found {
		return nil
	}

	return member
}

// OnStop performs a graceful shutdown: workers broadcast a remove message
// before the NATS connections close, then background loops are cancelled.
func (m *ComponentMaster) OnStop() {
	if m.isClient() {
		m.sendRemove(m.App().NodeID())
		clog.Debugf("[OnStop] NodeID = %s is unregister", m.App().NodeID())
	}

	if m.publishConnect != nil {
		_ = m.publishConnect.FlushTimeout(time.Second)
	}

	if m.cancel != nil {
		m.cancel()
	}

	if m.publishConnect != nil {
		m.publishConnect.Close()
	}
	if m.subscribeConnect != nil {
		m.subscribeConnect.Close()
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

// buildSubject formats a NATS subject template with prefix and masterID.
func (m *ComponentMaster) buildSubject(subject string) string {
	return fmt.Sprintf(subject, m.prefix, m.masterID)
}

// init performs the full initialization sequence:
// load config → build subjects → init based on role (master or worker).
func (m *ComponentMaster) init() {
	m.loadThisMember()

	// Build NATS subjects for all discovery messages
	m.registerSubject = m.buildSubject("cherry.%s.discovery.%s.register")
	m.addSubject = m.buildSubject("cherry.%s.discovery.%s.add")
	m.updateSubject = m.buildSubject("cherry.%s.discovery.%s.update")
	m.removeSubject = m.buildSubject("cherry.%s.discovery.%s.remove")
	m.heartbeatSubject = m.buildSubject("cherry.%s.discovery.%s.heartbeat")

	// Build cancel context for background goroutine lifecycle
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.heartbeatInterval = m.resolveHeartbeatInterval()

	m.masterInit()
	m.clientInit()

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

	// The reply subject base must be unique per node (nodeID), otherwise two
	// workers would subscribe the same reply subject and responses would cross-talk.
	m.replySubject = fmt.Sprintf("cherry.%s.discovery.reply.%s", m.prefix, m.App().NodeID())

	var err error
	m.publishConnect, err = cnats.NewConnectFromConfig(config, "discovery-publish")
	if err != nil {
		panic(err)
	}
	m.subscribeConnect, err = cnats.NewConnectFromConfig(config, "discovery-subscribe")
	if err != nil {
		panic(err)
	}
	m.publishConnect.Connect()
	m.subscribeConnect.Connect()

	if err = m.publishConnect.SubscribeReply(m.replySubject); err != nil {
		panic(err)
	}

	// Register self in the local member table. The timeout scan skips self, so
	// no lastAtMap entry is needed for the local node.
	m.ComponentDefault.AddMember(NewMemberWithApp(m.App()))
}

// masterInit sets up subscriptions that only the master node needs:
// register, update, remove, and heartbeat (with timeout checking).
func (m *ComponentMaster) masterInit() {
	if !m.isMaster() {
		return
	}

	m.registerSubscribe()
	m.updateSubscribe()
	m.removeSubscribe()
	m.heartbeatSubscribe()
}

// clientInit sets up subscriptions that worker nodes need:
// add (to learn about new members), update, remove, and periodic heartbeat/register.
func (m *ComponentMaster) clientInit() {
	if !m.isClient() {
		return
	}

	m.addSubscribe()
	m.updateSubscribe()
	m.removeSubscribe()
}

// addSubscribe handles "member added" broadcasts from the master.
// New members are added to the local table unless they are self.
func (m *ComponentMaster) addSubscribe() {
	err := m.subscribeConnect.Subscribe(m.addSubject, func(msg *nats.Msg) {
		addMember, err := m.bytes2Member(msg.Data)
		if err != nil {
			clog.Warnf("[addSubscribe] bytes to Member error. err = %s", err)
			return
		}

		if addMember.NodeID == m.App().NodeID() {
			return
		}

		if !m.ComponentDefault.UpdateMember(addMember) {
			m.ComponentDefault.AddMember(addMember)
		}
	})
	if err != nil {
		clog.Warnf("[addSubscribe] fail. subject = %s, err = %s", m.addSubject, err)
	}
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
// It performs one full registration before the heartbeat loop: a worker that
// crashed and restarted within the master's heartbeat timeout is still known to
// the master, so heartbeats alone would not request re-registration and the
// local member table would stay incomplete. Afterwards a heartbeat reply that
// carries the registerRequired marker also triggers a full registration.
func (m *ComponentMaster) clientTicker() {
	// Initial full sync before regular heartbeats (also covers a late-starting
	// master; a failed attempt is retried through the heartbeat path).
	m.sendRegister2Master()

	ticker := time.NewTicker(m.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			clog.Info("[clientTicker] Is exit.")
			return
		case <-ticker.C:
			// Heartbeat first; if master replies with registerRequired marker,
			// send a full registration to sync the member list.
			if m.sendHeartbeat2Master() {
				m.sendRegister2Master()
			}
		}
	}
}

// sendHeartbeat2Master sends a heartbeat request to the master.
// Returns true when the master replies with the registerRequired marker (the
// node is unknown and must re-register); returns false when the node is known
// (empty reply) or on error.
func (m *ComponentMaster) sendHeartbeat2Master() bool {
	nodeIDBytes, err := m.NodeID2Bytes(m.App().NodeID())
	if err != nil {
		clog.Warnf("[sendHeartbeat2Master] NodeID to bytes error. err = %s", err)
		return false
	}

	reqID := cnats.NewStringReqID()
	rspData, err := m.publishConnect.RequestSync(reqID, m.heartbeatSubject, nodeIDBytes)
	if err != nil {
		clog.Warnf("[sendHeartbeat2Master] Fail. master = %s, err = %s", m.masterID, err)
		return false
	}

	return len(rspData) > 0
}

// sendRegister2Master sends a full registration to the master and processes
// the member list reply, adding any members not yet known locally.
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

	reqID := cnats.NewStringReqID()
	rspData, err := m.publishConnect.RequestSync(reqID, m.registerSubject, memberBytes)
	if err != nil {
		clog.Warnf("[sendRegister2Master] Fail. master = %s, err = %s", m.masterID, err)
		return
	}

	clog.Infof("[sendRegister2Master] OK. master = %s", m.masterID)

	memberList, err := m.bytes2MemberList(rspData)
	if err != nil {
		clog.Warnf("[sendRegister2Master] Rsp data error. err = %s", err)
		return
	}

	for _, member := range memberList.GetList() {
		if member.NodeID == selfMember.NodeID {
			continue
		}

		if !m.ComponentDefault.UpdateMember(member) {
			m.ComponentDefault.AddMember(member)
		}
	}
}

// sendUpdateMember broadcasts updated member info (typically settings changes)
// to all nodes via the update subject.
func (m *ComponentMaster) sendUpdateMember(member *cproto.Member) {
	if member == nil {
		return
	}

	memberBytes, err := m.member2Bytes(member)
	if err != nil {
		clog.Warnf("[sendUpdateMember] member marshal error. err = %s", err)
		return
	}

	err = m.publishConnect.Publish(m.updateSubject, memberBytes)
	if err != nil {
		clog.Warnf("[sendUpdateMember] Fail. master = %s, err = %s", m.masterID, err)
		return
	}
}

// sendRemove publishes a remove notification to the master/peers for the given nodeID.
func (m *ComponentMaster) sendRemove(nodeID string) {
	if m.publishConnect == nil {
		return
	}

	nodeBytes, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		clog.Warnf("[sendRemove] NodeID2Bytes error. err = %s", err)
		return
	}

	err = m.publishConnect.Publish(m.removeSubject, nodeBytes)
	if err != nil {
		clog.Warnf("[sendRemove] Publish fail. err = %s", err)
	}
}

// heartbeatCheck runs on the master node: every second it iterates all members
// and removes those whose latest heartbeat + HeartbeatTimeout exceeds the
// current time. Also sends a remove broadcast for each timed-out member.
func (m *ComponentMaster) heartbeatCheck() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.ctx.Done():
			clog.Info("[heartbeatCheck] check is exit.")
			return
		case <-ticker.C:
			m.checkMemberTimeout()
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
// node is never evicted. Each candidate is re-checked against the latest
// lastAtMap right before removal, because a heartbeat or re-registration may
// arrive between the scan and the removal.
func (m *ComponentMaster) checkMemberTimeout() {
	now := ctime.Now().ToMillisecond()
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
		if !m.isNodeTimeout(nodeID, ctime.Now().ToMillisecond()) {
			continue
		}

		m.RemoveMember(nodeID)
		m.sendRemove(nodeID)
	}
}

// registerSubscribe handles incoming register requests on the master.
// Steps: 1) record the heartbeat time in lastAtMap, 2) add to the local table,
// 3) broadcast add to all workers, 4) reply with the full member list.
func (m *ComponentMaster) registerSubscribe() {
	err := m.subscribeConnect.Subscribe(m.registerSubject, func(msg *nats.Msg) {
		newMember, err := m.bytes2Member(msg.Data)
		if err != nil {
			clog.Warnf("[registerSubscribe] bytes to Member error. err = %s", err)
			return
		}

		// Initialize heartbeat timestamp to now so the new member isn't
		// immediately considered timed out.
		m.lastAtMap.Store(newMember.NodeID, ctime.Now().ToMillisecond())
		if !m.ComponentDefault.UpdateMember(newMember) {
			m.ComponentDefault.AddMember(newMember)
		}
		m.sendAdd(newMember)
		m.replyMemberList(msg)
	})
	if err != nil {
		clog.Warnf("[registerSubscribe] fail. subject = %s, err = %s", m.registerSubject, err)
	}
}

// heartbeatSubscribe handles heartbeat pings on the master.
// Known members get their heartbeat timestamp updated in lastAtMap and an empty
// reply. Unknown members get a registerRequired marker reply to trigger full registration.
func (m *ComponentMaster) heartbeatSubscribe() {
	err := m.subscribeConnect.Subscribe(m.heartbeatSubject, func(msg *nats.Msg) {
		nodeID, err := m.bytes2NodeID(msg.Data)
		if err != nil {
			clog.Warnf("[heartbeatSubscribe] bytes to NodeID error. err = %v", err)
			return
		}

		reqID := msg.Header.Get(cnats.REQ_ID)

		if m.updateNodeLastAt(nodeID) {
			m.publishConnect.RequestReply(reqID, msg.Reply, nil)
		} else {
			// Unknown node: signal it to send a full registration
			m.publishConnect.RequestReply(reqID, msg.Reply, registerRequired)
		}
	})
	if err != nil {
		clog.Warnf("[heartbeatSubscribe] fail. subject = %s, err = %s", m.heartbeatSubject, err)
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
	m.lastAtMap.Store(nodeID, ctime.Now().ToMillisecond())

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

// replyMemberList sends the full member list back to a requesting node
// as a reply to the given NATS message.
func (m *ComponentMaster) replyMemberList(msg *nats.Msg) {
	memberListBytes, err := m.memberList2Bytes()
	if err != nil {
		clog.Warnf("[replyMemberList] Marshal fail. err = %s", err)
		return
	}

	reqID := msg.Header.Get(cnats.REQ_ID)
	err = m.publishConnect.RequestReply(reqID, msg.Reply, memberListBytes)
	if err != nil {
		clog.Warnf("[replyMemberList] Reply fail. err = %s", err)
	}
}

// sendAdd broadcasts a member add notification to all nodes.
func (m *ComponentMaster) sendAdd(member *cproto.Member) {
	memberBytes, err := m.member2Bytes(member)
	if err != nil {
		clog.Warnf("[sendAdd] Marshal fail. err = %s", err)
		return
	}

	err = m.publishConnect.Publish(m.addSubject, memberBytes)
	if err != nil {
		clog.Warnf("[sendAdd] Publish fail. err = %s", err)
	}
}

// removeSubscribe handles incoming remove notifications.
// Both master and workers ignore self-remove to prevent accidental self-deletion.
func (m *ComponentMaster) removeSubscribe() {
	err := m.subscribeConnect.Subscribe(m.removeSubject, func(msg *nats.Msg) {
		nodeID, err := m.bytes2NodeID(msg.Data)
		if err != nil {
			clog.Warnf("[removeSubscribe] bytes to NodeID error. err = %s", err)
			return
		}

		// Never remove self via this path — applies to both master and workers
		if nodeID == m.App().NodeID() {
			return
		}

		m.RemoveMember(nodeID)
	})
	if err != nil {
		clog.Warnf("[removeSubscribe] fail. subject = %s, err = %s", m.removeSubject, err)
	}
}

// applyUpdate applies a settings update from another node. Updates only refresh
// members already present locally; an unknown node is ignored so a delayed
// broadcast cannot resurrect a removed member. On the master, an accepted update
// is also treated as a liveness signal and refreshes lastAtMap.
func (m *ComponentMaster) applyUpdate(member *cproto.Member) {
	if member.NodeID == m.App().NodeID() {
		return
	}

	if !m.ComponentDefault.UpdateMember(member) {
		return
	}

	if m.isMaster() {
		m.lastAtMap.Store(member.NodeID, ctime.Now().ToMillisecond())
	}
}

// updateSubscribe handles incoming member update notifications.
// Updates from self are ignored; updates for unknown members are ignored.
func (m *ComponentMaster) updateSubscribe() {
	err := m.subscribeConnect.Subscribe(m.updateSubject, func(msg *nats.Msg) {
		member, err := m.bytes2Member(msg.Data)
		if err != nil {
			clog.Warnf("[updateSubscribe] bytes to member error. err = %s", err)
			return
		}

		m.applyUpdate(member)
	})
	if err != nil {
		clog.Warnf("[updateSubscribe] fail. subject = %s, err = %s", m.updateSubject, err)
	}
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
	clusterHeartbeatTimeout := app.Settings().GetInt64("cluster_heartbeat_timeout", 3) * ctime.MillisecondsPerSecond

	return &cproto.Member{
		NodeID:           app.NodeID(),
		NodeType:         app.NodeType(),
		Address:          app.RpcAddress(),
		HeartbeatTimeout: clusterHeartbeatTimeout,
		Settings:         make(map[string]string),
	}
}
