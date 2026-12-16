package cherryDiscovery

import (
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	cnats "github.com/cherry-game/cherry/net/nats"
	cproto "github.com/cherry-game/cherry/net/proto"
)

// newTestMaster creates a ComponentMaster with a mock app pre-configured
// for testing. The mock provides a protobuf serializer and basic node identity.
// publisher is left nil so tests that trigger publish (e.g. UpdateSetting) hit
// publishOn's nil-publisher guard instead of panicking.
func newTestMaster(nodeID, masterID string) *ComponentMaster {
	m := &ComponentMaster{
		masterID: masterID,
		connect:  cnats.NewConnect("test"),
	}
	app := &mockApp{
		nodeID:   nodeID,
		nodeType: "game",
		rpcAddr:  "127.0.0.1:10001",
		serial:   mockSerializer{},
	}
	m.Set(app)
	m.initActionHandlers()
	// Tests use this helper as a registered worker state for handler actions.
	m.registered.Store(true)
	return m
}

// TestComponentMaster_Mode verifies the nats mode name.
func TestComponentMaster_Mode(t *testing.T) {
	m := &ComponentMaster{}
	if m.Mode() != "nats" {
		t.Fatalf("expected 'nats', got '%s'", m.Mode())
	}
}

// TestComponentMaster_IsMaster verifies isMaster returns true when the app's
// NodeID matches the configured masterID.
func TestComponentMaster_IsMaster(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	if !m.isMaster() {
		t.Fatal("expected isMaster=true when NodeID == masterID")
	}
}

// TestComponentMaster_IsMaster_False verifies isMaster returns false when NodeID
// differs from masterID.
func TestComponentMaster_IsMaster_False(t *testing.T) {
	m := newTestMaster("worker-1", "master-1")
	if m.isMaster() {
		t.Fatal("expected isMaster=false when NodeID != masterID")
	}
}

// TestComponentMaster_IsClient verifies isClient returns true for worker nodes.
func TestComponentMaster_IsClient(t *testing.T) {
	m := newTestMaster("worker-1", "master-1")
	if !m.isClient() {
		t.Fatal("expected isClient=true for worker node")
	}
}

// TestComponentMaster_IsClient_False verifies isClient returns false for the master node.
func TestComponentMaster_IsClient_False(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	if m.isClient() {
		t.Fatal("expected isClient=false for master node")
	}
}

// TestComponentMaster_BuildSubject verifies buildSubject formats the base
// discovery subject with the configured prefix and masterID.
func TestComponentMaster_BuildSubject(t *testing.T) {
	m := &ComponentMaster{}
	m.prefix = "node"
	m.masterID = "master-1"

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
	if got := m.buildWildcardSubject(); got != expected+".>" {
		t.Fatalf("expected '%s.>', got '%s'", expected, got)
	}
}

// TestComponentMaster_Member2Bytes_Bytes2Member_Roundtrip verifies that serializing
// a member and deserializing it back preserves all fields.
func TestComponentMaster_Member2Bytes_Bytes2Member_Roundtrip(t *testing.T) {
	m := newTestMaster("node-1", "master-1")

	original := &cproto.Member{
		NodeID:   "node-1",
		NodeType: "game",
		Address:  "127.0.0.1:10001",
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
	if restored.Address != original.Address {
		t.Fatalf("Address mismatch: expected %s, got %s", original.Address, restored.Address)
	}
	if restored.Settings["key"] != "value" {
		t.Fatalf("Settings mismatch: expected 'value', got '%s'", restored.Settings["key"])
	}
}

// TestComponentMaster_Bytes2Member_InvalidData verifies that deserializing garbage
// data returns an error.
func TestComponentMaster_Bytes2Member_InvalidData(t *testing.T) {
	m := newTestMaster("node-1", "master-1")

	_, err := m.bytes2Member([]byte("not valid protobuf"))
	if err == nil {
		t.Fatal("expected error for invalid protobuf data")
	}
}

// TestComponentMaster_Bytes2Member_EmptyIdentity verifies that a member payload
// without nodeID/nodeType is rejected.
func TestComponentMaster_Bytes2Member_EmptyIdentity(t *testing.T) {
	m := newTestMaster("node-1", "master-1")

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
	m := newTestMaster("node-1", "master-1")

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
	m := newTestMaster("node-1", "master-1")

	_, err := m.bytes2NodeID([]byte("not valid protobuf"))
	if err == nil {
		t.Fatal("expected error for invalid protobuf data")
	}
}

// TestComponentMaster_MemberList2Bytes_Bytes2MemberList_Roundtrip verifies
// serialization roundtrip of a full member list.
func TestComponentMaster_MemberList2Bytes_Bytes2MemberList_Roundtrip(t *testing.T) {
	m := newTestMaster("node-1", "master-1")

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
	m := newTestMaster("node-1", "master-1")

	_, err := m.bytes2MemberList([]byte("invalid"))
	if err == nil {
		t.Fatal("expected error for invalid data")
	}
}

// TestComponentMaster_CheckMemberTimeout_TimeoutRemoved verifies that members
// whose heartbeat has expired are removed from the member map.
func TestComponentMaster_CheckMemberTimeout_TimeoutRemoved(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	now := time.Now().UnixMilli()

	// Member with an expired heartbeat recorded in lastAtMap
	m.AddMember(&cproto.Member{
		NodeID:           "worker-1",
		HeartbeatTimeout: 3000, // 3 second timeout
	})
	m.lastAtMap.Store("worker-1", now-10000) // 10 seconds ago

	m.checkMemberTimeout()

	if _, ok := m.GetMember("worker-1"); ok {
		t.Fatal("timeout member should have been removed")
	}
}

// TestComponentMaster_CheckMemberTimeout_ActiveKept verifies that members with
// recent heartbeats are NOT removed.
func TestComponentMaster_CheckMemberTimeout_ActiveKept(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	now := time.Now().UnixMilli()

	// Member with a recent heartbeat recorded in lastAtMap
	m.AddMember(&cproto.Member{
		NodeID:           "worker-1",
		HeartbeatTimeout: 3000, // 3 second timeout
	})
	m.lastAtMap.Store("worker-1", now)

	m.checkMemberTimeout()

	if _, ok := m.GetMember("worker-1"); !ok {
		t.Fatal("active member should not have been removed")
	}
}

// TestComponentMaster_CheckMemberTimeout_SelfSkipped verifies that the local node
// is never removed during timeout checking, even though it has no fresh heartbeat.
func TestComponentMaster_CheckMemberTimeout_SelfSkipped(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	self := &cproto.Member{
		NodeID:           "master-1",
		HeartbeatTimeout: 3000,
	}
	m.AddMember(self)

	m.checkMemberTimeout()

	if _, ok := m.GetMember("master-1"); !ok {
		t.Fatal("self should never be removed by timeout check")
	}
}

// TestComponentMaster_IsNodeTimeout_UsesLastAtMap verifies that the timeout
// decision uses lastAtMap, and that a missing timestamp is treated as just seen.
func TestComponentMaster_IsNodeTimeout_UsesLastAtMap(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	now := time.Now().UnixMilli()

	m.AddMember(&cproto.Member{
		NodeID:           "worker-1",
		HeartbeatTimeout: 3000,
	})

	if m.isNodeTimeout("worker-1", now) {
		t.Fatal("a missing lastAtMap entry should be treated as just seen")
	}

	m.lastAtMap.Store("worker-1", now-10000)

	if !m.isNodeTimeout("worker-1", now) {
		t.Fatal("expected timeout from an expired lastAtMap timestamp")
	}

	m.lastAtMap.Store("worker-1", now)

	if m.isNodeTimeout("worker-1", now) {
		t.Fatal("a refreshed lastAtMap timestamp should prevent timeout")
	}
}

// TestComponentMaster_RemoveMember_ClearsLastAt verifies that removing a member
// also drops its heartbeat timestamp.
func TestComponentMaster_RemoveMember_ClearsLastAt(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "worker-1", HeartbeatTimeout: 3000})
	m.lastAtMap.Store("worker-1", time.Now().UnixMilli())

	m.RemoveMember("worker-1")

	if _, ok := m.GetMember("worker-1"); ok {
		t.Fatal("member should have been removed")
	}
	if _, ok := m.lastAtMap.Load("worker-1"); ok {
		t.Fatal("lastAtMap entry should have been removed")
	}
}

// TestComponentMaster_UpdateNodeLastAt_UnknownNode verifies that heartbeats for
// unknown nodes are rejected without recording a timestamp.
func TestComponentMaster_UpdateNodeLastAt_UnknownNode(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	if m.updateNodeLastAt("unknown") {
		t.Fatal("expected false for an unknown node")
	}
	if _, ok := m.lastAtMap.Load("unknown"); ok {
		t.Fatal("lastAtMap should not record an unknown node")
	}
}

// TestComponentMaster_UpdateSetting_SelfMissing verifies that UpdateSetting is a
// no-op when the local member is not in the member table.
func TestComponentMaster_UpdateSetting_SelfMissing(t *testing.T) {
	m := newTestMaster("node-1", "master-1")

	m.UpdateSetting("key", "value")

	if _, ok := m.GetMember("node-1"); ok {
		t.Fatal("UpdateSetting should not create a missing self member")
	}
	if _, ok := m.lastAtMap.Load("node-1"); ok {
		t.Fatal("UpdateSetting should not touch lastAtMap")
	}
}

// TestComponentMaster_UpdateRequest_RefreshesLastAt verifies that an accepted
// update_request replaces the member and refreshes the master's heartbeat timestamp.
func TestComponentMaster_UpdateRequest_RefreshesLastAt(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "game", Address: "old"})
	m.lastAtMap.Store("worker-1", int64(1))

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-1", NodeType: "game", Address: "new"})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionUpdateRequest, updateData))

	member, found := m.GetMember("worker-1")
	if !found || member.GetAddress() != "new" {
		t.Fatal("member update was not applied")
	}

	value, found := m.lastAtMap.Load("worker-1")
	if !found {
		t.Fatal("lastAtMap entry missing")
	}
	if ts, ok := value.(int64); !ok || ts <= 1 {
		t.Fatalf("lastAtMap was not refreshed: %v", value)
	}
}

// TestComponentMaster_ApplyUpdate_IgnoresUnknown verifies that an update for an
// unknown node neither creates the member nor refreshes lastAtMap.
func TestComponentMaster_ApplyUpdate_IgnoresUnknown(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	m.applyUpdate(&cproto.Member{NodeID: "ghost"})

	if _, ok := m.GetMember("ghost"); ok {
		t.Fatal("unknown member must not be added by an update")
	}
	if _, ok := m.lastAtMap.Load("ghost"); ok {
		t.Fatal("unknown member must not refresh lastAtMap")
	}
}

// TestComponentMaster_CheckMemberTimeout_TypeError verifies that a non-Member value
// in the member map is skipped gracefully (logged, not panicked).
func TestComponentMaster_CheckMemberTimeout_TypeError(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	// Store a non-Member value (this shouldn't happen in practice, but we handle it)
	m.memberMap.Store("bad-node", "not a member")

	// Should not panic
	m.checkMemberTimeout()
}

// TestComponentMaster_RegisterHardening verifies that a worker cannot register
// the master's own nodeID and that an unchanged duplicate register does not
// trigger redundant member updates.
func TestComponentMaster_RegisterHardening(t *testing.T) {
	m := newTestMaster("master-1", "master-1")

	selfData, err := m.member2Bytes(&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRegister, selfData))
	if _, ok := m.GetMember("master-1"); ok {
		t.Fatal("worker register must not overwrite the master member")
	}

	m.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "game", Address: "old", Settings: map[string]string{}})
	notified := 0
	m.OnUpdateMember(func(cfacade.IMember) { notified++ })

	sameData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-1", NodeType: "game", Address: "old", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRegister, sameData))
	if notified != 0 {
		t.Fatalf("unchanged register should not notify updates, got %d", notified)
	}

	changedData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-1", NodeType: "game", Address: "new", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRegister, changedData))
	if notified != 1 {
		t.Fatalf("changed register should notify once, got %d", notified)
	}
	if member, ok := m.GetMember("worker-1"); !ok || member.GetAddress() != "new" {
		t.Fatal("changed member was not applied")
	}
}

// TestComponentMaster_UpdateSettingNotifiesLocalListener verifies that the
// ComponentMaster override reuses ComponentDefault update semantics, including
// local OnUpdateMember listener notification.
func TestComponentMaster_UpdateSettingNotifiesLocalListener(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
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
	m := newTestMaster("node-1", "master-1")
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
	m := newTestMaster("node-1", "master-1")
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
