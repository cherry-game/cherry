package cherryDiscovery

import (
	"strconv"
	"time"

	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nuid"
	"google.golang.org/protobuf/proto"
)

// --- Server role ---
//
// componentMasterServer holds the server role state. It embeds
// componentMasterBase for shared configuration, publishing and member helpers.
//
// The server is the single membership writer. All state is owned by one run
// goroutine: the request-subject subscription callback only feeds an internal
// inbox channel, and the run loop also runs a local timeout ticker. Membership
// changes are batched and broadcast as a full snapshot (actionSnapshot) with the
// server epoch and a monotonically increasing revision header (starting at 1).
type componentMasterServer struct {
	*componentMasterBase
	states            map[string]*nodeState // key:nodeID (heartbeat timestamp + current client instance ID; run loop only)
	inbox             chan *nats.Msg        // client request inbox drained by the run loop
	wake              chan struct{}         // signals a local member change (server UpdateSetting)
	revision          uint64                // snapshot revision, starts at 1 and increments on membership changes (run loop only)
	dirty             bool                  // membership changed since the last snapshot (run loop only)
	snapshotRequested bool                  // a register was processed: always broadcast a snapshot (run loop only)
}

// nodeState tracks per-node liveness and identity on the server. The server
// state is owned by the run loop, so no synchronization is needed.
type nodeState struct {
	lastAt     int64  // last heartbeat timestamp (ms)
	instanceID string // current client instance ID
}

const (
	serverInboxSize    = 1024        // buffered client request channel drained by the run loop
	serverTimeoutCheck = time.Second // local interval for scanning timed-out members
)

// setup prepares the server's internal state. It is called from init and by
// test helpers that drive the handlers directly.
func (s *componentMasterServer) setup() {
	if s.states == nil {
		s.states = make(map[string]*nodeState)
	}
	if s.revision == 0 {
		s.revision = 1
	}
	if s.inbox == nil {
		s.inbox = make(chan *nats.Msg, serverInboxSize)
	}
	if s.wake == nil {
		s.wake = make(chan struct{}, 1)
	}
}

// init initializes the server role state with a fresh boot epoch (stored on
// the shared base and attached to every message the server publishes), sets up
// the internal channels and subscribes to the request subject. The subscription
// callback only enqueues messages; processing happens in the run loop.
func (s *componentMasterServer) init() {
	s.setup()
	s.serverEpoch = nuid.Next()

	if err := s.connect.Subscribe(s.requestSubject, s.handleMessage); err != nil {
		clog.Warnf("Subscribe fail. subject = %s, err = %s", s.requestSubject, err)
	}
}

// handleMessage is the request-subject subscription callback: it only enqueues
// the message into the internal inbox consumed by the run loop.
func (s *componentMasterServer) handleMessage(msg *nats.Msg) {
	if msg == nil {
		return
	}

	select {
	case s.inbox <- msg:
	case <-s.ctx.Done():
	}
}

// start launches the server run loop.
func (s *componentMasterServer) start() {
	go s.run()
}

// onStop notifies clients that the discovery server is shutting down so they
// stop heartbeats and retry register until a server is available again.
func (s *componentMasterServer) onStop() {
	if s.publisher == nil {
		return
	}

	if err := s.publish(s.newMessage(s.eventSubject, actionServerOffline, nil)); err != nil {
		clog.Warnf("Publish server offline fail. err = %s", err)
	}
}

// run is the single goroutine owning the server state. It processes inbox
// messages and the local timeout ticker, batches membership changes and
// broadcasts one full snapshot after each batch.
func (s *componentMasterServer) run() {
	ticker := time.NewTicker(serverTimeoutCheck)
	defer ticker.Stop()

	// Broadcast the initial snapshot (revision 1) so clients observe the new
	// server epoch.
	s.broadcastSnapshot()
	s.dirty = false
	s.snapshotRequested = false

	for {
		select {
		case <-s.ctx.Done():
			clog.Info("Server run loop is exit.")
			return
		case msg := <-s.inbox:
			s.process(msg)
		case <-s.wake:
			s.dirty = true
		case <-ticker.C:
			s.checkMemberTimeout()
		}

		s.drainInbox()
		s.flushSnapshot()
	}
}

// drainInbox processes all messages currently queued without blocking.
func (s *componentMasterServer) drainInbox() {
	for {
		select {
		case msg := <-s.inbox:
			s.process(msg)
		default:
			return
		}
	}
}

// flushSnapshot broadcasts a snapshot when membership changed or a register
// was processed, then clears the pending flags.
func (s *componentMasterServer) flushSnapshot() {
	if !s.dirty && !s.snapshotRequested {
		return
	}

	s.broadcastSnapshot()
	s.dirty = false
	s.snapshotRequested = false
}

// process dispatches one client request message to its handler.
func (s *componentMasterServer) process(msg *nats.Msg) {
	if msg == nil {
		return
	}

	action := msg.Header.Get(actionHeader)
	switch action {
	case actionRegister:
		s.handleRegister(msg)
	case actionHeartbeat:
		s.handleHeartbeat(msg)
	case actionUpdate:
		s.handleUpdate(msg)
	case actionUnregister:
		s.handleUnregister(msg)
	default:
		clog.Warnf("Handle message error. action = %s", action)
	}
}

// broadcastSnapshot publishes the full member table on the event subject with
// the server epoch and revision headers. The revision increments only when
// membership actually changed (dirty).
func (s *componentMasterServer) broadcastSnapshot() {
	if s.publisher == nil {
		return
	}

	if s.dirty {
		s.revision++
	}

	memberListBytes, err := s.memberList2Bytes()
	if err != nil {
		clog.Warnf("Member list marshal fail. err = %s", err)
		return
	}

	msg := s.newMessage(s.eventSubject, actionSnapshot, memberListBytes)
	msg.Header.Set(revisionHeader, strconv.FormatUint(s.revision, 10))
	if err = s.publish(msg); err != nil {
		clog.Warnf("Publish snapshot fail. err = %s", err)
	}
}

// wakeBroadcast signals the run loop to broadcast the current member table.
func (s *componentMasterServer) wakeBroadcast() {
	if s.wake == nil {
		return
	}

	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// state returns the node state for nodeID, creating it when missing.
func (s *componentMasterServer) state(nodeID string) *nodeState {
	st, found := s.states[nodeID]
	if !found {
		st = &nodeState{}
		s.states[nodeID] = st
	}
	return st
}

func (s *componentMasterServer) handleRegister(msg *nats.Msg) {
	newMember, ok := s.decodeMember(msg.Data, actionRegister)
	if !ok {
		return
	}

	// Never let a client overwrite the server's own member entry.
	if newMember.NodeID == s.App().NodeID() {
		return
	}

	now := time.Now().UnixMilli()
	inst := msg.Header.Get(instanceHeader)
	st := s.state(newMember.NodeID)

	// A different instance registering the same nodeID takes over the node:
	// kick the old instance and replace the member.
	if inst != "" && st.instanceID != "" && st.instanceID != inst {
		s.publishKick(newMember.NodeID, st.instanceID)
		s.RemoveMember(newMember.NodeID)
		st = s.state(newMember.NodeID)
		st.instanceID = inst
		st.lastAt = now
		s.upsertMember(newMember)
		s.dirty = true
	} else {
		if inst != "" {
			st.instanceID = inst
		}

		// Initialize heartbeat timestamp to now so the new member isn't
		// immediately considered timed out.
		st.lastAt = now

		existing, found := s.GetProtoMember(newMember.NodeID)
		if !found || !proto.Equal(existing, newMember) {
			s.upsertMember(newMember)
			s.dirty = true
		}
	}

	// Always broadcast a snapshot so the registering client gets confirmation.
	s.snapshotRequested = true
}

func (s *componentMasterServer) handleHeartbeat(msg *nats.Msg) {
	nodeID, ok := s.decodeNodeID(msg.Data, actionHeartbeat)
	if !ok {
		return
	}

	if s.rejectStaleInstance(nodeID, msg.Header.Get(instanceHeader)) {
		return
	}

	// Unknown nodes are ignored; clients re-register after a server restart
	// when they observe the new epoch.
	if _, found := s.GetProtoMember(nodeID); !found {
		return
	}

	s.state(nodeID).lastAt = time.Now().UnixMilli()
}

func (s *componentMasterServer) handleUpdate(msg *nats.Msg) {
	member, ok := s.decodeMember(msg.Data, actionUpdate)
	if !ok {
		return
	}

	if member.NodeID == s.App().NodeID() {
		return
	}

	if s.rejectStaleInstance(member.NodeID, msg.Header.Get(instanceHeader)) {
		return
	}

	if !s.ComponentDefault.UpdateMember(member) {
		return
	}

	s.state(member.NodeID).lastAt = time.Now().UnixMilli()
	s.dirty = true
}

func (s *componentMasterServer) handleUnregister(msg *nats.Msg) {
	nodeID, ok := s.decodeNodeID(msg.Data, actionUnregister)
	if !ok {
		return
	}

	if nodeID == s.App().NodeID() {
		return
	}

	if s.rejectStaleInstance(nodeID, msg.Header.Get(instanceHeader)) {
		return
	}

	s.RemoveMember(nodeID)
	s.dirty = true
}

// rejectStaleInstance reports whether a client request comes from a stale
// instance of nodeID (the nodeID is now owned by a newer instance). The stale
// instance is kicked again and the request must be ignored. A missing header or
// missing record is not considered stale.
func (s *componentMasterServer) rejectStaleInstance(nodeID, inst string) bool {
	if inst == "" {
		return false
	}

	st := s.states[nodeID]
	if st == nil || st.instanceID == "" || st.instanceID == inst {
		return false
	}

	s.publishKick(nodeID, inst)
	return true
}

// publishKick tells the given client instance that nodeID has been taken over
// by a newer instance; only the targeted node and instance act on it.
func (s *componentMasterServer) publishKick(nodeID, instanceID string) {
	if s.publisher == nil {
		return
	}

	msg := s.newMessage(s.eventSubject, actionKick, nil)
	msg.Header.Set(targetHeader, nodeID)
	msg.Header.Set(instanceHeader, instanceID)
	if err := s.publish(msg); err != nil {
		clog.Warnf("Publish kick fail. nodeID = %s, err = %s", nodeID, err)
	}
}

// checkMemberTimeout scans all known members and evicts those whose last
// heartbeat timestamp exceeds their configured heartbeat timeout. A member
// without a recorded timestamp is treated as just seen and not evicted this
// round. The local node is never evicted.
func (s *componentMasterServer) checkMemberTimeout() {
	now := time.Now().UnixMilli()
	selfNodeID := s.App().NodeID()

	var timeoutNodeIDs []string
	s.memberMap.Range(func(key, value any) bool {
		protoMember, ok := value.(*cproto.Member)
		if !ok {
			clog.Warnf("Check member timeout error. Member = %v", value)
			return true
		}

		if protoMember.NodeID == selfNodeID {
			return true
		}

		st := s.state(protoMember.NodeID)
		if st.lastAt == 0 {
			st.lastAt = now
			return true
		}

		if st.lastAt+protoMember.HeartbeatTimeout < now {
			timeoutNodeIDs = append(timeoutNodeIDs, protoMember.NodeID)
		}

		return true
	})

	for _, nodeID := range timeoutNodeIDs {
		s.RemoveMember(nodeID)
		s.dirty = true
	}
}

// RemoveMember deletes the member along with its heartbeat timestamp and
// instance ID.
func (s *componentMasterServer) RemoveMember(nodeID string) {
	delete(s.states, nodeID)
	s.ComponentDefault.RemoveMember(nodeID)
}
