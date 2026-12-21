package cherryDiscovery

import (
	"sync"
	"sync/atomic"
	"time"

	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
)

// --- Client role ---
//
// componentMasterClient holds the client role state and handlers. It embeds
// componentMasterBase for shared configuration, publishing and member helpers.
//
// A client registers with the server, sends heartbeats, applies membership
// snapshots/broadcasts and defers removals after a server restart (server epoch
// change) for a grace period.
type componentMasterClient struct {
	*componentMasterBase
	registered     atomic.Bool                    // client has received its initial member list
	clientMu       sync.Mutex                     // guards observedEpoch, epochRollover and pendingRemoval
	observedEpoch  string                         // latest server epoch seen ("" before first server message)
	epochRollover  bool                           // set when the server epoch changes; consumed by the next snapshot reconcile
	pendingRemoval map[string]time.Time           // snapshot-absent members awaiting grace expiry (nodeID -> deadline)
	removalGrace   time.Duration                  // grace period for snapshot-absent members after a server restart
	handlers       map[string]func(msg *nats.Msg) // action -> handler, built in init
}

// init initializes the client role state: clients defer removing
// snapshot-absent members for three heartbeat intervals after detecting a
// server restart (see applyMemberList), then builds the action handler table
// and subscribes to the event subject that all nodes subscribe to.
func (c *componentMasterClient) init() {
	c.removalGrace = 3 * c.heartbeatInterval
	c.initHandlers()

	if err := c.connect.Subscribe(c.eventSubject, c.handleMessage); err != nil {
		clog.Warnf("[subscribe] fail. subject = %s, err = %s", c.eventSubject, err)
	}
}

// initHandlers builds the actions handled by the client role.
func (c *componentMasterClient) initHandlers() {
	c.handlers = map[string]func(msg *nats.Msg){
		actionRegisterReply:    c.handleRegisterReplyAction,
		actionAdd:              c.handleAddAction,
		actionUpdate:           c.handleUpdateAction,
		actionRemove:           c.handleRemoveAction,
		actionRegisterRequired: c.handleRegisterRequiredAction,
	}
}

// handleMessage dispatches one incoming discovery message to the client action
// handler after observing the server epoch carried by the message.
func (c *componentMasterClient) handleMessage(msg *nats.Msg) {
	if msg == nil {
		return
	}

	c.observeMasterEpoch(msg.Header.Get(epochHeader))

	action := msg.Header.Get(actionHeader)
	handler, found := c.handlers[action]
	if !found {
		clog.Warnf("[handleMessage] unknown action. action = %s", action)
		return
	}

	handler(msg)
}

// start launches the client background loop (register/heartbeat ticker).
func (c *componentMasterClient) start() {
	go c.clientTicker()
}

// onStop asks the server to remove this client from the member table.
func (c *componentMasterClient) onStop() {
	c.sendUnregister(c.App().NodeID())
	clog.Debugf("[OnStop] NodeID = %s is unregister", c.App().NodeID())
}

// sendUpdateMember sends a settings update request to the server.
func (c *componentMasterClient) sendUpdateMember(member *cproto.Member) {
	c.publishMember(actionUpdateRequest, member, true)
}

// observeMasterEpoch records the server epoch carried by an incoming message.
// The first observed epoch is stored without side effects (normal behavior on
// first registration); a changed non-empty epoch means the server restarted,
// so the next snapshot reconcile defers removals with the grace period.
// Messages without the header are treated as unchanged (legacy tolerance).
func (c *componentMasterClient) observeMasterEpoch(epoch string) {
	if epoch == "" {
		return
	}

	c.clientMu.Lock()
	defer c.clientMu.Unlock()

	if c.observedEpoch == "" {
		c.observedEpoch = epoch
		return
	}

	if c.observedEpoch != epoch {
		c.observedEpoch = epoch
		c.epochRollover = true
	}
}

// consumeEpochRollover reports whether the server epoch changed since the last
// snapshot reconcile and resets the flag.
func (c *componentMasterClient) consumeEpochRollover() bool {
	c.clientMu.Lock()
	defer c.clientMu.Unlock()

	rollover := c.epochRollover
	c.epochRollover = false
	return rollover
}

// addPendingRemovals schedules snapshot-absent members for removal after the
// grace deadline.
func (c *componentMasterClient) addPendingRemovals(nodeIDs []string, deadline time.Time) {
	if len(nodeIDs) == 0 {
		return
	}

	c.clientMu.Lock()
	defer c.clientMu.Unlock()

	if c.pendingRemoval == nil {
		c.pendingRemoval = make(map[string]time.Time)
	}
	for _, nodeID := range nodeIDs {
		c.pendingRemoval[nodeID] = deadline
	}
}

// clearPendingRemoval cancels a scheduled removal because the member was seen
// again (snapshot, add or update broadcast, or remove broadcast).
func (c *componentMasterClient) clearPendingRemoval(nodeID string) {
	c.clientMu.Lock()
	defer c.clientMu.Unlock()

	delete(c.pendingRemoval, nodeID)
}

// sweepPendingRemovals removes members whose grace period has expired. It is
// called from clientTicker. Expired members are removed outside the lock so
// listeners can safely re-enter discovery.
func (c *componentMasterClient) sweepPendingRemovals(now time.Time) {
	var expired []string

	c.clientMu.Lock()
	for nodeID, deadline := range c.pendingRemoval {
		if !now.Before(deadline) {
			expired = append(expired, nodeID)
			delete(c.pendingRemoval, nodeID)
		}
	}
	c.clientMu.Unlock()

	for _, nodeID := range expired {
		c.ComponentDefault.RemoveMember(nodeID)
	}
}

func (c *componentMasterClient) handleRegisterReplyAction(msg *nats.Msg) {
	if !c.isTargetedToMe(msg) {
		return
	}

	clog.Infof("[sendRegister2Server] OK. server = %s", c.serverID)

	if err := c.applyMemberList(msg.Data); err != nil {
		clog.Warnf("[sendRegister2Server] Rsp data error. err = %s", err)
		return
	}

	c.registered.Store(true)
}

// canApplyBroadcast reports whether this client is allowed to apply membership
// broadcasts (only after its initial member list has been received).
func (c *componentMasterClient) canApplyBroadcast() bool {
	return c.registered.Load()
}

func (c *componentMasterClient) handleAddAction(msg *nats.Msg) {
	if !c.canApplyBroadcast() {
		return
	}

	addMember, ok := c.decodeMember(msg.Data, actionAdd)
	if !ok {
		return
	}

	if addMember.NodeID == c.App().NodeID() {
		return
	}

	c.clearPendingRemoval(addMember.NodeID)
	c.upsertMember(addMember)
}

func (c *componentMasterClient) handleUpdateAction(msg *nats.Msg) {
	if !c.canApplyBroadcast() {
		return
	}

	member, ok := c.decodeMember(msg.Data, actionUpdate)
	if !ok {
		return
	}

	c.applyUpdate(member)
}

func (c *componentMasterClient) handleRemoveAction(msg *nats.Msg) {
	if !c.canApplyBroadcast() {
		return
	}

	nodeID, ok := c.decodeNodeID(msg.Data, actionRemove)
	if !ok {
		return
	}

	// Never remove self via this path.
	if nodeID == c.App().NodeID() {
		return
	}

	c.clearPendingRemoval(nodeID)
	c.ComponentDefault.RemoveMember(nodeID)
}

func (c *componentMasterClient) handleRegisterRequiredAction(msg *nats.Msg) {
	if !c.isTargetedToMe(msg) {
		return
	}

	c.registered.Store(false)
}

// applyMemberList makes the local member table match the authoritative snapshot
// from the server: stale members not in the snapshot are removed, and snapshot
// members are added or updated.
func (c *componentMasterClient) applyMemberList(data []byte) error {
	memberList, err := c.bytes2MemberList(data)
	if err != nil {
		return err
	}

	selfNodeID := c.App().NodeID()
	snapshot := make(map[string]*cproto.Member, len(memberList.GetList()))
	for _, member := range memberList.GetList() {
		if member.NodeID == "" || member.NodeID == selfNodeID {
			continue
		}
		snapshot[member.NodeID] = member
	}

	var staleNodeIDs []string
	c.memberMap.Range(func(key, value any) bool {
		nodeID, ok := key.(string)
		if !ok || nodeID == selfNodeID {
			return true
		}
		if _, found := snapshot[nodeID]; !found {
			staleNodeIDs = append(staleNodeIDs, nodeID)
		}
		return true
	})

	// After a server restart the first snapshot only contains clients that have
	// already re-registered. Defer removing snapshot-absent members so healthy
	// nodes that re-register shortly after are not announced as removed.
	if c.consumeEpochRollover() {
		c.addPendingRemovals(staleNodeIDs, time.Now().Add(c.removalGrace))
	} else {
		for _, nodeID := range staleNodeIDs {
			c.ComponentDefault.RemoveMember(nodeID)
		}
	}

	for _, member := range snapshot {
		c.clearPendingRemoval(member.NodeID)
		c.upsertMember(member)
	}

	return nil
}

// applyUpdate applies a settings update broadcast by the server on clients.
// Updates only refresh members already present locally; an unknown node is
// ignored so a delayed broadcast cannot resurrect a removed member.
func (c *componentMasterClient) applyUpdate(member *cproto.Member) {
	if member.NodeID == c.App().NodeID() {
		return
	}

	c.clearPendingRemoval(member.NodeID)
	c.ComponentDefault.UpdateMember(member)
}

// clientTicker runs on client nodes after the application reaches running state.
// It drives the client lifecycle from one goroutine: while not registered it
// sends register requests periodically until the server's register_reply
// snapshot is applied; once registered it sends periodic heartbeats.
func (c *componentMasterClient) clientTicker() {
	c.registered.Store(false)

	var lastRegisterAt time.Time
	tryRegister := func() {
		if time.Since(lastRegisterAt) < c.connect.Timeout() {
			return
		}
		lastRegisterAt = time.Now()
		c.sendRegister2Server()
	}

	tryRegister()

	ticker := time.NewTicker(c.heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			clog.Info("[clientTicker] Is exit.")
			return
		case <-ticker.C:
			if c.ctx.Err() != nil {
				return
			}
			c.sweepPendingRemovals(time.Now())
			if !c.registered.Load() {
				tryRegister()
				continue
			}
			c.sendHeartbeat2Server()
		}
	}
}

// sendHeartbeat2Server sends a heartbeat message to the server. The server
// publishes actionRegisterRequired if the node is unknown.
func (c *componentMasterClient) sendHeartbeat2Server() {
	c.publishNodeIDAction(actionHeartbeat, c.App().NodeID(), true)
}

// sendRegister2Server publishes a full registration request. The targeted
// register_reply snapshot is applied asynchronously by handleRegisterReplyAction.
func (c *componentMasterClient) sendRegister2Server() {
	selfMember := c.selfMember()
	if selfMember == nil {
		clog.Warnf("[sendRegister2Server] local member is not in the member table. nodeID = %s", c.App().NodeID())
		return
	}

	c.publishMember(actionRegister, selfMember, true)
}

// sendUnregister asks the server to remove this client from the member table.
func (c *componentMasterClient) sendUnregister(nodeID string) {
	c.publishNodeIDAction(actionUnregisterRequest, nodeID, true)
}
