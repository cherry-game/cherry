package cherryDiscovery

import (
	"sync"
	"time"

	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nuid"
	"google.golang.org/protobuf/proto"
)

// --- Server role ---
//
// componentMasterServer holds the server role state and handlers. It embeds
// componentMasterBase for shared configuration, publishing and member helpers.
//
// The server is the single membership writer: it handles client register /
// update_request / unregister_request / heartbeat requests, evicts timed-out
// members and broadcasts add / update / remove to all nodes.
type componentMasterServer struct {
	*componentMasterBase
	lastAtMap sync.Map                       // key:nodeID, value:int64 (heartbeat timestamps)
	handlers  map[string]func(msg *nats.Msg) // action -> handler, built in init
}

// init initializes the server role state with a fresh boot epoch (stored on
// the shared base and attached to every message the server publishes), then
// builds the action handler table and subscribes to the request subject so
// every client request and the internal check_timeout reach the server's
// single callback in order.
func (s *componentMasterServer) init() {
	s.serverEpoch = nuid.Next()
	s.initHandlers()

	if err := s.connect.Subscribe(s.requestSubject, s.handleMessage); err != nil {
		clog.Warnf("[subscribe] fail. subject = %s, err = %s", s.requestSubject, err)
	}
}

// initHandlers builds the actions handled by the server role.
func (s *componentMasterServer) initHandlers() {
	s.handlers = map[string]func(msg *nats.Msg){
		actionRegister:          s.handleRegisterAction,
		actionUpdateRequest:     s.handleUpdateRequestAction,
		actionUnregisterRequest: s.handleUnregisterRequestAction,
		actionHeartbeat:         s.handleHeartbeatAction,
		actionCheckTimeout:      s.handleCheckTimeoutAction,
	}
}

// handleMessage dispatches one incoming request-subject message to the server
// action handler. Unknown actions log a warning.
func (s *componentMasterServer) handleMessage(msg *nats.Msg) {
	if msg == nil {
		return
	}

	action := msg.Header.Get(actionHeader)
	handler, found := s.handlers[action]
	if !found {
		clog.Warnf("[handleMessage] unknown action. action = %s", action)
		return
	}

	handler(msg)
}

// start launches the server background loop (timeout scanning).
func (s *componentMasterServer) start() {
	go s.heartbeatCheck()
}

// sendUpdateMember broadcasts a local settings change to all nodes.
func (s *componentMasterServer) sendUpdateMember(member *cproto.Member) {
	s.publishMember(actionUpdate, member, false)
}

func (s *componentMasterServer) handleRegisterAction(msg *nats.Msg) {
	newMember, ok := s.decodeMember(msg.Data, actionRegister)
	if !ok {
		return
	}

	// Never let a client overwrite the server's own member entry.
	if newMember.NodeID == s.App().NodeID() {
		return
	}

	// Initialize heartbeat timestamp to now so the new member isn't
	// immediately considered timed out.
	s.lastAtMap.Store(newMember.NodeID, time.Now().UnixMilli())

	existing, found := s.GetProtoMember(newMember.NodeID)
	memberChanged := !found || !proto.Equal(existing, newMember)
	if memberChanged {
		s.upsertMember(newMember)
		if err := s.publishAction(actionAdd, msg.Data); err != nil {
			clog.Warnf("[%s] broadcast add fail. err = %s", actionRegister, err)
		}
	}

	memberListBytes, err := s.memberList2Bytes()
	if err != nil {
		clog.Warnf("[%s] member list marshal fail. err = %s", actionRegister, err)
		return
	}
	if err = s.publishActionTo(actionRegisterReply, newMember.NodeID, memberListBytes); err != nil {
		clog.Warnf("[%s] reply member list fail. err = %s", actionRegister, err)
	}
}

func (s *componentMasterServer) handleUpdateRequestAction(msg *nats.Msg) {
	member, ok := s.decodeMember(msg.Data, actionUpdateRequest)
	if !ok {
		return
	}

	if member.NodeID == s.App().NodeID() {
		return
	}

	if !s.ComponentDefault.UpdateMember(member) {
		return
	}

	s.lastAtMap.Store(member.NodeID, time.Now().UnixMilli())
	if err := s.publishAction(actionUpdate, msg.Data); err != nil {
		clog.Warnf("[%s] broadcast update fail. err = %s", actionUpdateRequest, err)
	}
}

func (s *componentMasterServer) handleUnregisterRequestAction(msg *nats.Msg) {
	nodeID, ok := s.decodeNodeID(msg.Data, actionUnregisterRequest)
	if !ok {
		return
	}

	if nodeID == s.App().NodeID() {
		return
	}

	s.RemoveMember(nodeID)
	if err := s.publishAction(actionRemove, msg.Data); err != nil {
		clog.Warnf("[%s] broadcast remove fail. err = %s", actionUnregisterRequest, err)
	}
}

func (s *componentMasterServer) handleHeartbeatAction(msg *nats.Msg) {
	nodeID, ok := s.decodeNodeID(msg.Data, actionHeartbeat)
	if !ok {
		return
	}

	if !s.updateNodeLastAt(nodeID) {
		// Unknown client: tell it to send a full registration.
		if err := s.publishActionTo(actionRegisterRequired, nodeID, nil); err != nil {
			clog.Warnf("[%s] publish register_required fail. err = %s", actionHeartbeat, err)
		}
	}
}

func (s *componentMasterServer) handleCheckTimeoutAction(_ *nats.Msg) {
	s.checkMemberTimeout()
}

// heartbeatCheck runs on the server node: every second it publishes a
// check_timeout action on the discovery subject. The server's single
// subscription callback performs the actual scan, so timeout removals are
// serialized with register/update/unregister/heartbeat processing.
func (s *componentMasterServer) heartbeatCheck() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			clog.Info("[heartbeatCheck] check is exit.")
			return
		case <-ticker.C:
			if err := s.publishRequest(actionCheckTimeout, nil); err != nil {
				clog.Warnf("[heartbeatCheck] publish check_timeout fail. err = %s", err)
			}
		}
	}
}

// touchAndCheckMemberTimeout reports whether the given member's latest heartbeat
// timestamp has exceeded its configured heartbeat timeout. A member with no
// recorded timestamp is touched with nowMillis (side effect) and not evicted
// this round.
func (s *componentMasterServer) touchAndCheckMemberTimeout(protoMember *cproto.Member, nowMillis int64) bool {
	value, found := s.lastAtMap.Load(protoMember.NodeID)
	if !found {
		s.lastAtMap.Store(protoMember.NodeID, nowMillis)
		// The member may have been removed concurrently; drop the timestamp
		// instead of leaving an entry that would never be cleaned up.
		if _, ok := s.GetProtoMember(protoMember.NodeID); !ok {
			s.lastAtMap.Delete(protoMember.NodeID)
		}
		return false
	}

	lastAtMillis, ok := value.(int64)
	if !ok {
		s.lastAtMap.Store(protoMember.NodeID, nowMillis)
		return false
	}

	return lastAtMillis+protoMember.HeartbeatTimeout < nowMillis
}

// isNodeTimeout looks up the member and delegates to touchAndCheckMemberTimeout.
func (s *componentMasterServer) isNodeTimeout(nodeID string, nowMillis int64) bool {
	member, found := s.GetProtoMember(nodeID)
	if !found {
		return false
	}

	return s.touchAndCheckMemberTimeout(member, nowMillis)
}

// checkMemberTimeout scans all known members and evicts those whose last
// heartbeat timestamp exceeds their configured heartbeat timeout. The local
// node is never evicted. Each candidate is re-checked right before removal as
// a defensive guard for direct/concurrent callers (production calls are
// serialized by the single discovery subscription callback).
func (s *componentMasterServer) checkMemberTimeout() {
	now := time.Now().UnixMilli()
	selfNodeID := s.App().NodeID()

	var timeoutNodeIDS []string
	s.memberMap.Range(func(key, value any) bool {
		protoMember, ok := value.(*cproto.Member)
		if !ok {
			clog.Warnf("[checkMemberTimeout] Member type error. Member = %v", value)
			return true
		}

		if protoMember.NodeID == selfNodeID {
			return true
		}

		if s.touchAndCheckMemberTimeout(protoMember, now) {
			timeoutNodeIDS = append(timeoutNodeIDS, protoMember.NodeID)
		}

		return true
	})

	for _, nodeID := range timeoutNodeIDS {
		if !s.isNodeTimeout(nodeID, time.Now().UnixMilli()) {
			continue
		}

		s.RemoveMember(nodeID)
		s.sendRemove(nodeID)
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
func (s *componentMasterServer) updateNodeLastAt(nodeID string) bool {
	s.lastAtMap.Store(nodeID, time.Now().UnixMilli())

	if _, found := s.GetProtoMember(nodeID); !found {
		s.lastAtMap.Delete(nodeID)
		return false
	}

	return true
}

// RemoveMember deletes the member and its heartbeat timestamp.
func (s *componentMasterServer) RemoveMember(nodeID string) {
	s.lastAtMap.Delete(nodeID)
	s.ComponentDefault.RemoveMember(nodeID)
}

// sendRemove broadcasts a removal event from the server.
func (s *componentMasterServer) sendRemove(nodeID string) {
	s.publishNodeIDAction(actionRemove, nodeID, false)
}
