package cherryDiscovery

import (
	"sync"
	"sync/atomic"
	"time"

	cstring "github.com/cherry-game/cherry/extend/string"
	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nuid"
)

// --- Client role ---
//
// componentMasterClient holds the client role state. It embeds
// componentMasterBase for shared configuration, publishing and member helpers.
//
// A client registers with the server, sends heartbeats and settings updates,
// and applies full member snapshots from the server. When the server epoch
// changes (server restart), snapshot-absent members are kept during a grace
// period and pruned after the deadline unless the latest snapshot contains them.
type componentMasterClient struct {
	*componentMasterBase
	registered    atomic.Bool               // server snapshot contains this node's member
	kicked        atomic.Bool               // this instance was kicked by the server (duplicate node ID)
	clientMu      sync.Mutex                // guards observedEpoch, lastRevision, graceDeadline, graceSnapshot
	observedEpoch string                    // latest server epoch seen ("" before first snapshot)
	lastRevision  uint64                    // last applied snapshot revision in the current epoch
	graceDeadline time.Time                 // end of the post-restart grace period; zero when inactive
	graceSnapshot map[string]*cproto.Member // latest snapshot members during the grace period
}

// graceHeartbeatFactor sets the post-restart grace window in heartbeat
// intervals (3x heartbeatInterval): after a server epoch change, snapshot-absent
// members are kept for this window so peers can re-register before pruning.
const graceHeartbeatFactor = 3

// init initializes the client role state: generate this process's instance ID
// and subscribe to the event subject that all nodes subscribe to.
func (c *componentMasterClient) init() {
	c.instanceID = nuid.Next()

	if err := c.connect.Subscribe(c.eventSubject, c.handleMessage); err != nil {
		clog.Warnf("Subscribe fail. subject = %s, err = %s", c.eventSubject, err)
	}
}

// handleMessage dispatches one incoming discovery message to the client action
// handler. A kicked client ignores all further server traffic.
func (c *componentMasterClient) handleMessage(msg *nats.Msg) {
	if msg == nil || c.kicked.Load() {
		return
	}

	action := msg.Header.Get(actionHeader)
	switch action {
	case actionSnapshot:
		c.handleSnapshot(msg)
	case actionKick:
		c.handleKickAction(msg)
	case actionServerOffline:
		c.handleServerOffline(msg)
	default:
		clog.Warnf("Handle message error. action = %s", action)
	}
}

// start launches the client background loop (register/heartbeat ticker).
func (c *componentMasterClient) start() {
	go c.clientTicker()
}

// stop asks the server to remove this client from the member table. A kicked
// instance is already replaced, so it skips the unregister request.
func (c *componentMasterClient) stop() {
	if c.kicked.Load() {
		return
	}

	c.sendUnregister(c.App().NodeID())
	clog.Debugf("[OnStop] NodeID = %s is unregister", c.App().NodeID())
}

// sendUpdateMember sends a settings update request to the server.
func (c *componentMasterClient) sendUpdateMember(member *cproto.Member) {
	if member == nil {
		return
	}

	memberBytes, err := c.member2Bytes(member)
	if err != nil {
		clog.Warnf("Send update to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
		return
	}

	if err = c.sendRequest(actionUpdate, memberBytes); err != nil {
		clog.Warnf("Send update to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
	}
}

// sendRequest publishes a client request on the request subject. A kicked
// client stops talking to the server.
func (c *componentMasterClient) sendRequest(action string, payload []byte) error {
	if c.kicked.Load() {
		return nil
	}

	return c.publish(c.newMessage(c.requestSubject, action, payload))
}

// handleKickAction handles a server kick: a newer instance took over this
// nodeID, so this (old) instance stops talking to the server (ticker exits on
// kicked, further messages are ignored). Kicks addressed to another node or to
// another instance are ignored.
func (c *componentMasterClient) handleKickAction(msg *nats.Msg) {
	if !c.isTargetedToMe(msg) {
		return
	}
	if msg.Header.Get(instanceHeader) != c.instanceID {
		return
	}
	if !c.kicked.CompareAndSwap(false, true) {
		return
	}

	clog.Errorf("Kicked by server: duplicate nodeID. [nodeID = %s, instanceID = %s]", c.App().NodeID(), c.instanceID)
	c.setRegistered(false)
	c.leaveCluster()
}

// leaveCluster clears the local member table and closes the discovery and
// cluster NATS connections so a kicked instance cannot exchange cross-node
// messages anymore.
func (c *componentMasterClient) leaveCluster() {
	c.memberMap.Range(func(key, _ any) bool {
		c.memberMap.Delete(key)
		return true
	})

	if c.connect != nil {
		c.connect.Close()
	}
	if app := c.App(); app != nil {
		if cluster, ok := app.Cluster().(interface{ Close() }); ok {
			cluster.Close()
		}
	}
}

// handleServerOffline handles a graceful server shutdown notice: the client
// marks itself unregistered so the ticker stops heartbeats and retries register
// until a server answers with a snapshot. Notices from an older server epoch are
// ignored.
func (c *componentMasterClient) handleServerOffline(msg *nats.Msg) {
	epoch := msg.Header.Get(epochHeader)
	if epoch != "" && c.observedEpoch != "" && epoch != c.observedEpoch {
		return
	}

	if c.registered.Swap(false) {
		clog.Warnf("Discovery server is offline. [serverID = %s]", c.serverID)
		c.NotifyDisconnected()
	}
}

// handleSnapshot applies an authoritative full member table snapshot from the
// server. Members missing from the snapshot are removed immediately, except
// during the grace period that follows a server epoch change (server restart):
// absent members are kept until the grace deadline and then pruned against the
// latest snapshot received during the grace period.
func (c *componentMasterClient) handleSnapshot(msg *nats.Msg) {
	memberList, err := c.bytes2MemberList(msg.Data)
	if err != nil {
		clog.Warnf("Snapshot data error. err = %s", err)
		return
	}

	selfNodeID := c.App().NodeID()
	var snapshot map[string]*cproto.Member = make(map[string]*cproto.Member, len(memberList.GetList()))
	containsSelf := false
	for _, member := range memberList.GetList() {
		if member == nil || member.NodeID == "" {
			continue
		}
		if member.NodeID == selfNodeID {
			containsSelf = true
			continue
		}
		snapshot[member.NodeID] = member
	}

	now := time.Now()
	epoch := msg.Header.Get(epochHeader)
	revision, _ := cstring.ToUint64(msg.Header.Get(revisionHeader))

	c.clientMu.Lock()
	epochChanged := epoch != "" && epoch != c.observedEpoch
	if epochChanged {
		if c.observedEpoch != "" {
			// Server restarted: keep old members until the grace deadline and
			// prune entries still absent from the latest snapshot afterwards.
			c.graceDeadline = now.Add(graceHeartbeatFactor * c.heartbeatInterval)
			c.graceSnapshot = nil
		}
		c.observedEpoch = epoch
		c.lastRevision = 0
	}

	skipApply := !epochChanged && revision <= c.lastRevision
	inGrace := !c.graceDeadline.IsZero() && now.Before(c.graceDeadline)
	if inGrace {
		c.graceSnapshot = snapshot
	}
	if !skipApply {
		c.lastRevision = revision
	}
	c.clientMu.Unlock()

	if skipApply {
		c.setRegistered(containsSelf)
		return
	}

	for _, member := range snapshot {
		c.upsertMember(member)
	}

	if !inGrace {
		// The snapshot is authoritative: prune local members absent from it.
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

		for _, nodeID := range staleNodeIDs {
			c.ComponentDefault.RemoveMember(nodeID)
		}
	}

	c.setRegistered(containsSelf)
}

// setRegistered updates the registered flag and reports discovery connection
// state transitions to the generic connection event layer: false -> true is a
// connection (first or reconnect), true -> false is a disconnect.
func (c *componentMasterClient) setRegistered(registered bool) {
	if c.registered.Swap(registered) == registered {
		return
	}

	if registered {
		c.NotifyConnected()
	} else {
		c.NotifyDisconnected()
	}
}

// expireGrace prunes members still absent from the latest snapshot once the
// post-restart grace deadline has passed. It is called from clientTicker.
func (c *componentMasterClient) expireGrace(now time.Time) {
	c.clientMu.Lock()
	if c.graceDeadline.IsZero() || now.Before(c.graceDeadline) {
		c.clientMu.Unlock()
		return
	}
	snapshot := c.graceSnapshot
	c.graceDeadline = time.Time{}
	c.graceSnapshot = nil
	c.clientMu.Unlock()

	selfNodeID := c.App().NodeID()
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

	for _, nodeID := range staleNodeIDs {
		c.ComponentDefault.RemoveMember(nodeID)
	}
}

// clientTicker runs on client nodes after the application reaches running state.
// It drives the client lifecycle from one goroutine: while not registered it
// sends register requests periodically until a snapshot contains this node's
// member; once registered it sends periodic heartbeats.
func (c *componentMasterClient) clientTicker() {
	if c.kicked.Load() {
		return
	}

	var lastRegisterAt time.Time
	tryRegister := func() {
		if c.kicked.Load() {
			return
		}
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
			clog.Info("Client ticker is exit.")
			return
		case <-ticker.C:
			if c.ctx.Err() != nil {
				return
			}
			if c.kicked.Load() {
				return
			}
			c.expireGrace(time.Now())
			if !c.registered.Load() {
				tryRegister()
				continue
			}
			c.sendHeartbeat2Server()
		}
	}
}

// sendHeartbeat2Server sends a heartbeat message to the server.
func (c *componentMasterClient) sendHeartbeat2Server() {
	nodeBytes, err := c.NodeID2Bytes(c.App().NodeID())
	if err != nil {
		clog.Warnf("Send heartbeat to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
		return
	}

	if err = c.sendRequest(actionHeartbeat, nodeBytes); err != nil {
		clog.Warnf("Send heartbeat to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
	}
}

// sendRegister2Server publishes a full registration request. The server
// answers by broadcasting a new snapshot.
func (c *componentMasterClient) sendRegister2Server() {
	selfMember := c.selfMember()
	if selfMember == nil {
		clog.Warnf("Send register to server error. nodeID = %s", c.App().NodeID())
		return
	}

	memberBytes, err := c.member2Bytes(selfMember)
	if err != nil {
		clog.Warnf("Send register to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
		return
	}

	if err = c.sendRequest(actionRegister, memberBytes); err != nil {
		clog.Warnf("Send register to server error. nodeID = %s, err = %s", c.App().NodeID(), err)
	}
}

// sendUnregister asks the server to remove this client from the member table.
func (c *componentMasterClient) sendUnregister(nodeID string) {
	nodeBytes, err := c.NodeID2Bytes(nodeID)
	if err != nil {
		clog.Warnf("Send unregister to server error. nodeID = %s, err = %s", nodeID, err)
		return
	}

	if err = c.sendRequest(actionUnregister, nodeBytes); err != nil {
		clog.Warnf("Send unregister to server error. nodeID = %s, err = %s", nodeID, err)
	}
}
