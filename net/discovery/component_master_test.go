package cherryDiscovery

import (
	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
	"testing"
	"time"
)

// TestComponentMaster_Mode verifies the nats mode name.
func TestComponentMaster_Mode(t *testing.T) {
	m := &ComponentMaster{}
	if m.Mode() != "nats" {
		t.Fatalf("expected 'nats', got '%s'", m.Mode())
	}
}

// TestComponentMaster_IsServer verifies isServer returns true when the app's
// NodeID matches the configured serverID.
func TestComponentMaster_IsServer(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	if !m.isServer() {
		t.Fatal("expected isServer=true when NodeID == serverID")
	}
}

// TestComponentMaster_IsServer_False verifies isServer returns false when NodeID
// differs from serverID.
func TestComponentMaster_IsServer_False(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	if m.isServer() {
		t.Fatal("expected isServer=false when NodeID != serverID")
	}
}

// TestComponentMaster_IsClient verifies isClient returns true for client nodes.
func TestComponentMaster_IsClient(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	if !m.isClient() {
		t.Fatal("expected isClient=true for client node")
	}
}

// TestComponentMaster_IsClient_False verifies isClient returns false for the server node.
func TestComponentMaster_IsClient_False(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	if m.isClient() {
		t.Fatal("expected isClient=false for server node")
	}
}

// TestComponentMaster_BuildSubject verifies buildSubject formats the base
// discovery subject with the configured prefix and serverID.
func TestComponentMaster_BuildSubject(t *testing.T) {
	m := &ComponentMaster{}
	m.prefix = "node"
	m.serverID = "master-1"

	result := m.buildSubject()
	expected := "cherry.node.discovery.master-1"
	if result != expected {
		t.Fatalf("expected '%s', got '%s'", expected, result)
	}

	if got := m.buildEventSubject(); got != expected+".event" {
		t.Fatalf("expected '%s.event', got '%s'", expected, got)
	}
	if got := m.buildRequestSubject(); got != expected+".request" {
		t.Fatalf("expected '%s.request', got '%s'", expected, got)
	}
}

// TestComponentMaster_Member2Bytes_Bytes2Member_Roundtrip verifies that serializing
// a member and deserializing it back preserves all fields.
func TestComponentMaster_Member2Bytes_Bytes2Member_Roundtrip(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	original := &cproto.Member{
		NodeID:   "node-1",
		NodeType: "game",
		Settings: map[string]string{"key": "value"},
	}

	bytes, err := m.member2Bytes(original)
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}

	restored, err := m.bytes2Member(bytes)
	if err != nil {
		t.Fatalf("bytes2Member failed: %v", err)
	}

	if restored.NodeID != original.NodeID {
		t.Fatalf("NodeID mismatch: expected %s, got %s", original.NodeID, restored.NodeID)
	}
	if restored.NodeType != original.NodeType {
		t.Fatalf("NodeType mismatch: expected %s, got %s", original.NodeType, restored.NodeType)
	}
	if restored.Settings["key"] != "value" {
		t.Fatalf("Settings mismatch: expected 'value', got '%s'", restored.Settings["key"])
	}
}

// TestComponentMaster_Bytes2Member_InvalidData verifies that deserializing garbage
// data returns an error.
func TestComponentMaster_Bytes2Member_InvalidData(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	_, err := m.bytes2Member([]byte("not valid protobuf"))
	if err == nil {
		t.Fatal("expected error for invalid protobuf data")
	}
}

// TestComponentMaster_Bytes2Member_EmptyIdentity verifies that a member payload
// without nodeID/nodeType is rejected.
func TestComponentMaster_Bytes2Member_EmptyIdentity(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	data, err := m.App().Serializer().Marshal(&cproto.Member{NodeType: "game"})
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	if _, err := m.bytes2Member(data); err == nil {
		t.Fatal("expected error for an empty nodeID")
	}
}

// TestComponentMaster_NodeID2Bytes_Bytes2NodeID_Roundtrip verifies roundtrip
// serialization of a nodeID.
func TestComponentMaster_NodeID2Bytes_Bytes2NodeID_Roundtrip(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	bytes, err := m.NodeID2Bytes("test-node")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}

	nodeID, err := m.bytes2NodeID(bytes)
	if err != nil {
		t.Fatalf("bytes2NodeID failed: %v", err)
	}
	if nodeID != "test-node" {
		t.Fatalf("expected 'test-node', got '%s'", nodeID)
	}
}

// TestComponentMaster_Bytes2NodeID_InvalidData verifies that deserializing garbage
// returns an error.
func TestComponentMaster_Bytes2NodeID_InvalidData(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	_, err := m.bytes2NodeID([]byte("not valid protobuf"))
	if err == nil {
		t.Fatal("expected error for invalid protobuf data")
	}
}

// TestComponentMaster_MemberList2Bytes_Bytes2MemberList_Roundtrip verifies
// serialization roundtrip of a full member list.
func TestComponentMaster_MemberList2Bytes_Bytes2MemberList_Roundtrip(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	// Populate memberMap with test members
	m.memberMap.Store("node-1", &cproto.Member{NodeID: "node-1", NodeType: "game"})
	m.memberMap.Store("node-2", &cproto.Member{NodeID: "node-2", NodeType: "gate"})

	bytes, err := m.memberList2Bytes()
	if err != nil {
		t.Fatalf("memberList2Bytes failed: %v", err)
	}

	memberList, err := m.bytes2MemberList(bytes)
	if err != nil {
		t.Fatalf("bytes2MemberList failed: %v", err)
	}

	if len(memberList.List) != 2 {
		t.Fatalf("expected 2 members, got %d", len(memberList.List))
	}
}

// TestComponentMaster_Bytes2MemberList_InvalidData verifies deserialization error for
// invalid member list data.
func TestComponentMaster_Bytes2MemberList_InvalidData(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")

	_, err := m.bytes2MemberList([]byte("invalid"))
	if err == nil {
		t.Fatal("expected error for invalid data")
	}
}

func newEpochActionMsg(action, epoch string, data []byte) *nats.Msg {
	msg := newActionMsg(action, data)
	if epoch != "" {
		msg.Header.Set(epochHeader, epoch)
	}
	return msg
}

func newRegisterReplyMsg(t *testing.T, m *ComponentMaster, target, epoch string, list *cproto.MemberList) *nats.Msg {
	t.Helper()
	data, err := m.App().Serializer().Marshal(list)
	if err != nil {
		t.Fatalf("marshal member list: %v", err)
	}
	msg := newEpochActionMsg(actionRegisterReply, epoch, data)
	msg.Header.Set(targetHeader, target)
	return msg
}

func TestComponentMaster_EpochFirstContactRemovesStaleImmediately(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	asClient(t, m).registered.Store(false)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "stale-1", NodeType: "game"})

	removed := make([]string, 0)
	m.OnRemoveMember(func(member cfacade.IMember) {
		removed = append(removed, member.GetNodeID())
	})

	snapshot := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "client-1", NodeType: "game"},
		{NodeID: "master-1", NodeType: "master"},
	}}
	// First observed epoch is not a rollover: reconcile removes stale members immediately.
	asClient(t, m).handleMessage(newRegisterReplyMsg(t, m, "client-1", "epoch-1", snapshot))

	if _, ok := m.GetMember("stale-1"); ok {
		t.Fatal("first snapshot contact should remove stale members immediately")
	}
	if len(removed) != 1 || removed[0] != "stale-1" {
		t.Fatalf("expected immediate removal of stale-1, removed = %v", removed)
	}
	if len(asClient(t, m).pendingRemoval) != 0 {
		t.Fatalf("first contact must not schedule pending removals, got %v", asClient(t, m).pendingRemoval)
	}
	if !asClient(t, m).registered.Load() {
		t.Fatal("client should be marked registered after snapshot is applied")
	}
}

func TestComponentMaster_SameEpochRemovesStaleImmediately(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	asClient(t, m).registered.Store(false)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})

	removed := make([]string, 0)
	m.OnRemoveMember(func(member cfacade.IMember) {
		removed = append(removed, member.GetNodeID())
	})

	base := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "client-1", NodeType: "game"},
		{NodeID: "master-1", NodeType: "master"},
	}}
	asClient(t, m).handleMessage(newRegisterReplyMsg(t, m, "client-1", "epoch-1", base))

	// Another member is known locally and then absent from a same-epoch snapshot.
	m.AddMember(&cproto.Member{NodeID: "stale-2", NodeType: "game"})
	asClient(t, m).handleMessage(newRegisterReplyMsg(t, m, "client-1", "epoch-1", base))

	if _, ok := m.GetMember("stale-2"); ok {
		t.Fatal("stale member should be removed immediately when the epoch is unchanged")
	}
	if len(removed) != 1 || removed[0] != "stale-2" {
		t.Fatalf("expected immediate removal of stale-2, removed = %v", removed)
	}
	if len(asClient(t, m).pendingRemoval) != 0 {
		t.Fatalf("same-epoch reconcile must not schedule pending removals, got %v", asClient(t, m).pendingRemoval)
	}
}

func TestComponentMaster_EpochRolloverUsesGracePeriod(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	asClient(t, m).registered.Store(false)
	asClient(t, m).removalGrace = time.Minute
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})

	removed := make([]string, 0)
	m.OnRemoveMember(func(member cfacade.IMember) {
		removed = append(removed, member.GetNodeID())
	})

	// Baseline snapshot with epoch-1 establishes the current server epoch.
	base := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "client-1", NodeType: "game"},
		{NodeID: "master-1", NodeType: "master"},
		{NodeID: "client-2", NodeType: "game"},
		{NodeID: "client-3", NodeType: "game"},
		{NodeID: "client-4", NodeType: "game"},
	}}
	asClient(t, m).handleMessage(newRegisterReplyMsg(t, m, "client-1", "epoch-1", base))

	// Server restarts: new epoch with a partial snapshot missing client-2/3/4.
	partial := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "client-1", NodeType: "game"},
		{NodeID: "master-1", NodeType: "master"},
	}}
	asClient(t, m).handleMessage(newRegisterReplyMsg(t, m, "client-1", "epoch-2", partial))

	if len(removed) != 0 {
		t.Fatalf("rollover snapshot must not remove members immediately, removed = %v", removed)
	}
	for _, nodeID := range []string{"client-2", "client-3", "client-4"} {
		if _, ok := m.GetMember(nodeID); !ok {
			t.Fatalf("%s should stay during the grace period", nodeID)
		}
	}

	// client-2 re-registers (add broadcast with the new epoch) -> cancels pending removal.
	addData, err := m.member2Bytes(&cproto.Member{
		NodeID:   "client-2",
		NodeType: "game",
		Settings: map[string]string{"state": "back"},
	})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newEpochActionMsg(actionAdd, "epoch-2", addData))

	// client-4 sends an update broadcast -> also cancels pending removal.
	updateData, err := m.member2Bytes(&cproto.Member{
		NodeID:   "client-4",
		NodeType: "game",
		Settings: map[string]string{"state": "updated"},
	})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newEpochActionMsg(actionUpdate, "epoch-2", updateData))

	// Grace has not expired yet: nothing is removed.
	client := asClient(t, m)
	client.sweepPendingRemovals(time.Now().Add(client.removalGrace / 2))
	if len(removed) != 0 {
		t.Fatalf("no member should be removed before grace expiry, removed = %v", removed)
	}

	// After the grace period only client-3 (never seen again) is removed.
	client.sweepPendingRemovals(time.Now().Add(2 * client.removalGrace))
	for _, nodeID := range []string{"client-2", "client-4"} {
		if _, ok := m.GetMember(nodeID); !ok {
			t.Fatalf("%s was seen again during the grace period and must not be removed", nodeID)
		}
	}
	if _, ok := m.GetMember("client-3"); ok {
		t.Fatal("client-3 stayed absent past the grace period and should be removed")
	}
	if len(removed) != 1 || removed[0] != "client-3" {
		t.Fatalf("expected only client-3 removed after grace, removed = %v", removed)
	}
	if len(asClient(t, m).pendingRemoval) != 0 {
		t.Fatalf("pending removals should be drained after sweep, got %v", asClient(t, m).pendingRemoval)
	}
}

func TestComponentMaster_EpochHeaderOnMasterPublishOnly(t *testing.T) {
	server := newTestComponentMaster("master-1", "master-1")
	server.eventSubject = "cherry.node.discovery.master-1.event"
	server.requestSubject = "cherry.node.discovery.master-1.request"
	asServer(t, server).serverEpoch = "epoch-master-1"
	mrec := &subjectRecorder{}
	server.publisher = mrec

	asServer(t, server).sendRemove("client-1")
	if len(mrec.msgs) != 1 {
		t.Fatalf("server published %d messages, want 1", len(mrec.msgs))
	}
	if got := mrec.msgs[0].Header.Get(epochHeader); got != "epoch-master-1" {
		t.Fatalf("server message epoch = %q, want %q", got, "epoch-master-1")
	}

	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = "cherry.node.discovery.master-1.request"
	wrec := &subjectRecorder{}
	client.publisher = wrec

	asClient(t, client).sendHeartbeat2Server()
	if len(wrec.msgs) != 1 {
		t.Fatalf("client published %d messages, want 1", len(wrec.msgs))
	}
	if got := wrec.msgs[0].Header.Get(epochHeader); got != "" {
		t.Fatalf("client message must not carry the server epoch header, got %q", got)
	}
}

func newActionMsg(action string, data []byte) *nats.Msg {
	msg := &nats.Msg{Header: nats.Header{}, Data: data}
	msg.Header.Set(actionHeader, action)
	return msg
}

func TestComponentMaster_HandleMessageHeaderActions(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "gate"})

	// Client applies add action.
	addData, err := m.member2Bytes(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionAdd, addData))
	if member, ok := m.GetMember("client-2"); !ok || member.GetSettings()["state"] != "old" {
		t.Fatal("add action was not applied")
	}

	// Update action replaces the existing member.
	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionUpdate, updateData))
	if member, ok := m.GetMember("client-2"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("update action was not applied")
	}

	// Remove action removes the member.
	removeData, err := m.NodeID2Bytes("client-2")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionRemove, removeData))
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("remove action was not applied")
	}

	// Client ignores register action (only the server handles it).
	registerData, err := m.member2Bytes(&cproto.Member{NodeID: "client-3", NodeType: "game", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionRegister, registerData))
	if _, ok := m.GetMember("client-3"); ok {
		t.Fatal("client must ignore register action")
	}
}

func TestComponentMaster_HandleCheckTimeoutSerialized(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	now := time.Now().UnixMilli()
	m.AddMember(&cproto.Member{NodeID: "client-1", HeartbeatTimeout: 3000})
	asServer(t, m).lastAtMap.Store("client-1", now-10000)

	asServer(t, m).handleMessage(newActionMsg(actionCheckTimeout, nil))

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("timed out member should be removed by check_timeout action")
	}
}

func TestComponentMaster_RegisterReplyReplacesSnapshot(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	asClient(t, m).registered.Store(false)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "stale-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "old"}})

	list := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "self"}},
		{NodeID: "master-1", NodeType: "master", Settings: map[string]string{"state": "m"}},
		{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "new"}},
	}}
	data, err := m.App().Serializer().Marshal(list)
	if err != nil {
		t.Fatalf("marshal member list: %v", err)
	}

	msg := newActionMsg(actionRegisterReply, data)
	msg.Header.Set(targetHeader, "client-1")
	asClient(t, m).handleMessage(msg)

	if _, ok := m.GetMember("stale-1"); ok {
		t.Fatal("stale member not in snapshot should be removed")
	}
	if member, ok := m.GetMember("master-1"); !ok || member.GetSettings()["state"] != "m" {
		t.Fatal("snapshot member should be added")
	}
	if member, ok := m.GetMember("client-2"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("existing member should be replaced by snapshot")
	}
	if member, ok := m.GetMember("client-1"); !ok || member.GetSettings()["state"] != "" {
		t.Fatal("self member must not be replaced by snapshot")
	}
	if !asClient(t, m).registered.Load() {
		t.Fatal("client should be marked registered after snapshot is applied")
	}

	// A reply targeted at another node must be ignored.
	asClient(t, m).registered.Store(false)
	other := newActionMsg(actionRegisterReply, data)
	other.Header.Set(targetHeader, "client-9")
	asClient(t, m).handleMessage(other)
	if asClient(t, m).registered.Load() {
		t.Fatal("reply targeting another node must be ignored")
	}
}

func TestComponentMaster_UpdateAndUnregisterRequests(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}})

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionUpdateRequest, updateData))
	if member, ok := m.GetMember("client-1"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("update_request should update the server member table")
	}
	if _, ok := asServer(t, m).lastAtMap.Load("client-1"); !ok {
		t.Fatal("update_request should refresh lastAtMap on the server")
	}

	nodeData, err := m.NodeID2Bytes("client-1")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionUnregisterRequest, nodeData))
	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("unregister_request should remove the member on the server")
	}
}

type subjectRecorder struct {
	msgs []*nats.Msg
}

func (r *subjectRecorder) PublishMsg(msg *nats.Msg) error {
	r.msgs = append(r.msgs, msg)
	return nil
}

func TestComponentMaster_PublishSubjectRouting(t *testing.T) {
	const (
		eventSubject   = "cherry.node.discovery.master-1.event"
		requestSubject = "cherry.node.discovery.master-1.request"
	)

	// Client requests must go to the server-only request subject.
	client := newTestComponentMaster("client-1", "master-1")
	client.eventSubject = eventSubject
	client.requestSubject = requestSubject
	client.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})
	wrec := &subjectRecorder{}
	client.publisher = wrec

	asClient(t, client).sendHeartbeat2Server()
	asClient(t, client).sendRegister2Server()
	client.UpdateSetting("region", "eu")
	asClient(t, client).sendUnregister("client-1")

	wantClientActions := []string{actionHeartbeat, actionRegister, actionUpdateRequest, actionUnregisterRequest}
	if len(wrec.msgs) != len(wantClientActions) {
		t.Fatalf("client published %d messages, want %d", len(wrec.msgs), len(wantClientActions))
	}
	for i, msg := range wrec.msgs {
		if msg.Subject != requestSubject {
			t.Fatalf("client message %d subject = %s, want %s", i, msg.Subject, requestSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantClientActions[i] {
			t.Fatalf("client message %d action = %s, want %s", i, action, wantClientActions[i])
		}
	}

	// Server broadcasts and targeted hints must go to the event subject.
	server := newTestComponentMaster("master-1", "master-1")
	server.eventSubject = eventSubject
	server.requestSubject = requestSubject
	server.AddMember(&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}})
	mrec := &subjectRecorder{}
	server.publisher = mrec

	server.UpdateSetting("region", "eu")
	asServer(t, server).sendRemove("client-1")
	unknownBytes, err := server.NodeID2Bytes("unknown-node")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	asServer(t, server).handleMessage(newActionMsg(actionHeartbeat, unknownBytes))

	wantServerActions := []string{actionUpdate, actionRemove, actionRegisterRequired}
	if len(mrec.msgs) != len(wantServerActions) {
		t.Fatalf("server published %d messages, want %d", len(mrec.msgs), len(wantServerActions))
	}
	for i, msg := range mrec.msgs {
		if msg.Subject != eventSubject {
			t.Fatalf("server message %d subject = %s, want %s", i, msg.Subject, eventSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantServerActions[i] {
			t.Fatalf("server message %d action = %s, want %s", i, action, wantServerActions[i])
		}
	}
	if target := mrec.msgs[2].Header.Get(targetHeader); target != "unknown-node" {
		t.Fatalf("register_required target = %s, want unknown-node", target)
	}
}

func TestComponentMaster_WorkerIgnoresBroadcastsBeforeRegister(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	asClient(t, m).registered.Store(false)

	addData, err := m.member2Bytes(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionAdd, addData))
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("client must ignore add broadcasts before registration completes")
	}

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionUpdate, updateData))
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("client must ignore update broadcasts before registration completes")
	}

	removeData, err := m.NodeID2Bytes("client-2")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	asClient(t, m).handleMessage(newActionMsg(actionRemove, removeData))
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("client must ignore remove broadcasts before registration completes")
	}

	requiredMsg := newActionMsg(actionRegisterRequired, nil)
	requiredMsg.Header.Set(targetHeader, "client-1")
	asClient(t, m).handleMessage(requiredMsg)
	if asClient(t, m).registered.Load() {
		t.Fatal("register_required must not mark client registered")
	}
}

// TestComponentMaster_RegisterHardening verifies that a client cannot register
// the server's own nodeID and that an unchanged duplicate register does not
// trigger redundant member updates.
func TestComponentMaster_RegisterHardening(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	selfData, err := m.member2Bytes(&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionRegister, selfData))
	if _, ok := m.GetMember("master-1"); ok {
		t.Fatal("client register must not overwrite the server member")
	}

	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}})
	notified := 0
	m.OnUpdateMember(func(cfacade.IMember) { notified++ })

	sameData, err := m.member2Bytes(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionRegister, sameData))
	if notified != 0 {
		t.Fatalf("unchanged register should not notify updates, got %d", notified)
	}

	changedData, err := m.member2Bytes(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionRegister, changedData))
	if notified != 1 {
		t.Fatalf("changed register should notify once, got %d", notified)
	}
	if member, ok := m.GetMember("client-1"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("changed member was not applied")
	}
}

// TestComponentMaster_CheckMemberTimeout_TimeoutRemoved verifies that members
// whose heartbeat has expired are removed from the member map.
func TestComponentMaster_CheckMemberTimeout_TimeoutRemoved(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	now := time.Now().UnixMilli()

	// Member with an expired heartbeat recorded in lastAtMap
	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000, // 3 second timeout
	})
	asServer(t, m).lastAtMap.Store("client-1", now-10000) // 10 seconds ago

	asServer(t, m).checkMemberTimeout()

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("timeout member should have been removed")
	}
}

// TestComponentMaster_CheckMemberTimeout_ActiveKept verifies that members with
// recent heartbeats are NOT removed.
func TestComponentMaster_CheckMemberTimeout_ActiveKept(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	now := time.Now().UnixMilli()

	// Member with a recent heartbeat recorded in lastAtMap
	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000, // 3 second timeout
	})
	asServer(t, m).lastAtMap.Store("client-1", now)

	asServer(t, m).checkMemberTimeout()

	if _, ok := m.GetMember("client-1"); !ok {
		t.Fatal("active member should not have been removed")
	}
}

// TestComponentMaster_CheckMemberTimeout_SelfSkipped verifies that the local node
// is never removed during timeout checking, even though it has no fresh heartbeat.
func TestComponentMaster_CheckMemberTimeout_SelfSkipped(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	self := &cproto.Member{
		NodeID:           "master-1",
		HeartbeatTimeout: 3000,
	}
	m.AddMember(self)

	asServer(t, m).checkMemberTimeout()

	if _, ok := m.GetMember("master-1"); !ok {
		t.Fatal("self should never be removed by timeout check")
	}
}

// TestComponentMaster_IsNodeTimeout_UsesLastAtMap verifies that the timeout
// decision uses lastAtMap, and that a missing timestamp is treated as just seen.
func TestComponentMaster_IsNodeTimeout_UsesLastAtMap(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	now := time.Now().UnixMilli()

	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000,
	})

	if asServer(t, m).isNodeTimeout("client-1", now) {
		t.Fatal("a missing lastAtMap entry should be treated as just seen")
	}

	asServer(t, m).lastAtMap.Store("client-1", now-10000)

	if !asServer(t, m).isNodeTimeout("client-1", now) {
		t.Fatal("expected timeout from an expired lastAtMap timestamp")
	}

	asServer(t, m).lastAtMap.Store("client-1", now)

	if asServer(t, m).isNodeTimeout("client-1", now) {
		t.Fatal("a refreshed lastAtMap timestamp should prevent timeout")
	}
}

// TestComponentMaster_RemoveMember_ClearsLastAt verifies that removing a member
// also drops its heartbeat timestamp.
func TestComponentMaster_RemoveMember_ClearsLastAt(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "client-1", HeartbeatTimeout: 3000})
	asServer(t, m).lastAtMap.Store("client-1", time.Now().UnixMilli())

	asServer(t, m).RemoveMember("client-1")

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("member should have been removed")
	}
	if _, ok := asServer(t, m).lastAtMap.Load("client-1"); ok {
		t.Fatal("lastAtMap entry should have been removed")
	}
}

// TestComponentMaster_UpdateNodeLastAt_UnknownNode verifies that heartbeats for
// unknown nodes are rejected without recording a timestamp.
func TestComponentMaster_UpdateNodeLastAt_UnknownNode(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	if asServer(t, m).updateNodeLastAt("unknown") {
		t.Fatal("expected false for an unknown node")
	}
	if _, ok := asServer(t, m).lastAtMap.Load("unknown"); ok {
		t.Fatal("lastAtMap should not record an unknown node")
	}
}

// TestComponentMaster_UpdateRequest_RefreshesLastAt verifies that an accepted
// update_request replaces the member and refreshes the server's heartbeat timestamp.
func TestComponentMaster_UpdateRequest_RefreshesLastAt(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}})
	asServer(t, m).lastAtMap.Store("client-1", int64(1))

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	asServer(t, m).handleMessage(newActionMsg(actionUpdateRequest, updateData))

	member, found := m.GetMember("client-1")
	if !found || member.GetSettings()["state"] != "new" {
		t.Fatal("member update was not applied")
	}

	value, found := asServer(t, m).lastAtMap.Load("client-1")
	if !found {
		t.Fatal("lastAtMap entry missing")
	}
	if ts, ok := value.(int64); !ok || ts <= 1 {
		t.Fatalf("lastAtMap was not refreshed: %v", value)
	}
}

// TestComponentMaster_CheckMemberTimeout_TypeError verifies that a non-Member value
// in the member map is skipped gracefully (logged, not panicked).
func TestComponentMaster_CheckMemberTimeout_TypeError(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	// Store a non-Member value (this shouldn't happen in practice, but we handle it)
	m.memberMap.Store("bad-node", "not a member")

	// Should not panic
	asServer(t, m).checkMemberTimeout()
}

// TestComponentMaster_UpdateSetting_SelfMissing verifies that UpdateSetting is a
// no-op when the local member is not in the member table.
func TestComponentMaster_UpdateSetting_SelfMissing(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	m.UpdateSetting("key", "value")

	if _, ok := m.GetMember("master-1"); ok {
		t.Fatal("UpdateSetting should not create a missing self member")
	}
	if _, ok := asServer(t, m).lastAtMap.Load("master-1"); ok {
		t.Fatal("UpdateSetting should not touch lastAtMap")
	}
}

// TestComponentMaster_ApplyUpdate_IgnoresUnknown verifies that an update for an
// unknown node does not create the member.
func TestComponentMaster_ApplyUpdate_IgnoresUnknown(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")

	asClient(t, m).applyUpdate(&cproto.Member{NodeID: "ghost"})

	if _, ok := m.GetMember("ghost"); ok {
		t.Fatal("unknown member must not be added by an update")
	}
}

// TestComponentMaster_UpdateSettingNotifiesLocalListener verifies that the
// ComponentMaster override reuses ComponentDefault update semantics, including
// local OnUpdateMember listener notification.
func TestComponentMaster_UpdateSettingNotifiesLocalListener(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}})

	notified := 0
	m.OnUpdateMember(func(member cfacade.IMember) {
		notified++
		if member.GetSettings()["region"] != "eu" {
			t.Fatalf("listener received stale settings: %v", member.GetSettings())
		}
	})

	m.UpdateSetting("region", "eu")

	if notified != 1 {
		t.Fatalf("OnUpdateMember called %d times, want 1", notified)
	}
	if member, ok := m.GetMember("master-1"); !ok || member.GetSettings()["region"] != "eu" {
		t.Fatal("local member settings were not updated")
	}
}

// TestComponentMaster_UpdateSetting verifies that UpdateSetting replaces the
// local self member with an immutable copy carrying the updated setting.
func TestComponentMaster_UpdateSetting(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")
	m.AddMember(&cproto.Member{
		NodeID:   "node-1",
		Settings: make(map[string]string),
	})
	old, _ := m.GetMember("node-1")

	m.UpdateSetting("region", "us-west")

	self, found := m.GetMember("node-1")
	if !found {
		t.Fatal("local member not found")
	}
	if self.GetSettings()["region"] != "us-west" {
		t.Fatalf("expected 'us-west', got '%s'", self.GetSettings()["region"])
	}
	if self == old {
		t.Fatal("UpdateSetting should replace the stored member")
	}
	if old.GetSettings()["region"] != "" {
		t.Fatal("previously fetched member must not be mutated")
	}
}

// TestComponentMaster_UpdateSettings verifies that UpdateSettings applies
// multiple settings at once by replacing the local self member with an immutable copy.
func TestComponentMaster_UpdateSettings(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")
	m.AddMember(&cproto.Member{
		NodeID:   "node-1",
		Settings: make(map[string]string),
	})
	old, _ := m.GetMember("node-1")

	m.UpdateSettings(map[string]string{
		"region": "us-west",
		"zone":   "a",
	})

	self, found := m.GetMember("node-1")
	if !found {
		t.Fatal("local member not found")
	}
	if self.GetSettings()["region"] != "us-west" {
		t.Fatalf("region mismatch: expected 'us-west', got '%s'", self.GetSettings()["region"])
	}
	if self.GetSettings()["zone"] != "a" {
		t.Fatalf("zone mismatch: expected 'a', got '%s'", self.GetSettings()["zone"])
	}
	if self == old {
		t.Fatal("UpdateSettings should replace the stored member")
	}
	if len(old.GetSettings()) != 0 {
		t.Fatal("previously fetched member must not be mutated")
	}
}
