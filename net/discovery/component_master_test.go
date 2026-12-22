package cherryDiscovery

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
)

const (
	testEventSubject   = "cherry.node.discovery.master-1.event"
	testRequestSubject = "cherry.node.discovery.master-1.request"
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

// TestComponentMaster_BuildSubject verifies the event/request subject formats
// with the configured prefix and serverID.
func TestComponentMaster_BuildSubject(t *testing.T) {
	m := &ComponentMaster{}
	m.prefix = "node"
	m.serverID = "master-1"

	expected := "cherry.node.discovery.master-1"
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

// --- helpers ---

func newActionMsg(action string, data []byte) *nats.Msg {
	msg := &nats.Msg{Header: nats.Header{}, Data: data}
	msg.Header.Set(actionHeader, action)
	return msg
}

func newInstanceActionMsg(action, instanceID string, data []byte) *nats.Msg {
	msg := newActionMsg(action, data)
	if instanceID != "" {
		msg.Header.Set(instanceHeader, instanceID)
	}
	return msg
}

func newSnapshotMsg(t *testing.T, m *ComponentMaster, epoch string, revision uint64, members ...*cproto.Member) *nats.Msg {
	t.Helper()

	data, err := m.App().Serializer().Marshal(&cproto.MemberList{List: members})
	if err != nil {
		t.Fatalf("marshal member list: %v", err)
	}

	msg := newActionMsg(actionSnapshot, data)
	if epoch != "" {
		msg.Header.Set(epochHeader, epoch)
	}
	msg.Header.Set(revisionHeader, strconv.FormatUint(revision, 10))
	return msg
}

func memberBytes(t *testing.T, m *ComponentMaster, member *cproto.Member) []byte {
	t.Helper()

	data, err := m.member2Bytes(member)
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	return data
}

func nodeIDBytes(t *testing.T, m *ComponentMaster, nodeID string) []byte {
	t.Helper()

	data, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	return data
}

func newTestServer(t *testing.T) (*ComponentMaster, *componentMasterServer, *subjectRecorder) {
	t.Helper()

	m := newTestComponentMaster("master-1", "master-1")
	m.eventSubject = testEventSubject
	m.requestSubject = testRequestSubject
	m.AddMember(&cproto.Member{
		NodeID:   "master-1",
		NodeType: "master",
		Settings: map[string]string{},
	})

	server := asServer(t, m)
	server.serverEpoch = "epoch-1"
	rec := &subjectRecorder{}
	m.publisher = rec
	return m, server, rec
}

// serverProcess processes one request and flushes any pending snapshot, which
// mirrors what the server run loop does for a single-message batch.
func serverProcess(server *componentMasterServer, msg *nats.Msg) {
	server.process(msg)
	server.flushSnapshot()
}

func snapshotMembersFromMsg(t *testing.T, m *ComponentMaster, msg *nats.Msg) map[string]*cproto.Member {
	t.Helper()

	if action := msg.Header.Get(actionHeader); action != actionSnapshot {
		t.Fatalf("action = %s, want %s", action, actionSnapshot)
	}
	list, err := m.bytes2MemberList(msg.Data)
	if err != nil {
		t.Fatalf("decode snapshot failed: %v", err)
	}

	members := make(map[string]*cproto.Member, len(list.GetList()))
	for _, member := range list.GetList() {
		members[member.NodeID] = member
	}
	return members
}

type subjectRecorder struct {
	msgs []*nats.Msg
}

func (r *subjectRecorder) PublishMsg(msg *nats.Msg) error {
	r.msgs = append(r.msgs, msg)
	return nil
}

func (r *subjectRecorder) reset() {
	r.msgs = nil
}

type asyncRecorder struct {
	mu   sync.Mutex
	msgs []*nats.Msg
	ch   chan *nats.Msg
}

func newAsyncRecorder() *asyncRecorder {
	return &asyncRecorder{ch: make(chan *nats.Msg, 32)}
}

func (r *asyncRecorder) PublishMsg(msg *nats.Msg) error {
	r.mu.Lock()
	r.msgs = append(r.msgs, msg)
	r.mu.Unlock()

	select {
	case r.ch <- msg:
	default:
	}
	return nil
}

func waitNextMsg(t *testing.T, ch <-chan *nats.Msg) *nats.Msg {
	t.Helper()

	select {
	case msg := <-ch:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for published message")
		return nil
	}
}

// --- server tests ---

// TestComponentMaster_RegisterAddsMemberAndBroadcastsSnapshot verifies a new
// client registration: member stored, instance tracked, lastAt set and a full
// snapshot broadcast with epoch + incremented revision.
func TestComponentMaster_RegisterAddsMemberAndBroadcastsSnapshot(t *testing.T) {
	m, server, rec := newTestServer(t)

	added := make([]string, 0)
	m.OnAddMember(func(member cfacade.IMember) {
		added = append(added, member.GetNodeID())
	})

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, member)))

	if stored, ok := m.GetMember("client-1"); !ok || stored.GetSettings()["state"] != "old" {
		t.Fatalf("register did not add member: %+v", stored)
	}
	st := server.states["client-1"]
	if st == nil || st.instanceID != "inst-1" {
		t.Fatalf("node state = %+v, want instanceID inst-1", st)
	}
	if st.lastAt == 0 {
		t.Fatal("register did not record lastAt")
	}
	if len(added) != 1 || added[0] != "client-1" {
		t.Fatalf("OnAddMember = %v, want [client-1]", added)
	}

	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1 snapshot", len(rec.msgs))
	}
	msg := rec.msgs[0]
	if msg.Subject != testEventSubject {
		t.Fatalf("snapshot subject = %s, want %s", msg.Subject, testEventSubject)
	}
	if got := msg.Header.Get(epochHeader); got != "epoch-1" {
		t.Fatalf("snapshot epoch = %q, want %q", got, "epoch-1")
	}
	if got := msg.Header.Get(revisionHeader); got != "2" {
		t.Fatalf("snapshot revision = %q, want %q", got, "2")
	}

	members := snapshotMembersFromMsg(t, m, msg)
	if len(members) != 2 {
		t.Fatalf("snapshot members = %d, want 2", len(members))
	}
	if _, ok := members["master-1"]; !ok {
		t.Fatal("snapshot must contain the server's own member")
	}
	if member, ok := members["client-1"]; !ok || member.GetSettings()["state"] != "old" {
		t.Fatalf("snapshot missing client-1: %+v", member)
	}
}

// TestComponentMaster_RegisterSameInstanceUnchangedKeepsRevision verifies that
// an identical register from the same instance still broadcasts a snapshot
// confirmation but does not bump the revision or notify updates.
func TestComponentMaster_RegisterSameInstanceUnchangedKeepsRevision(t *testing.T) {
	m, server, rec := newTestServer(t)

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "same"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, member)))
	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1", len(rec.msgs))
	}

	notified := 0
	m.OnUpdateMember(func(cfacade.IMember) { notified++ })
	rec.reset()

	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, member)))
	if notified != 0 {
		t.Fatalf("unchanged register should not notify updates, got %d", notified)
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1 snapshot confirmation", len(rec.msgs))
	}
	if got := rec.msgs[0].Header.Get(revisionHeader); got != "2" {
		t.Fatalf("unchanged register must keep revision = %q, want %q", got, "2")
	}
}

// TestComponentMaster_RegisterChangedSameInstanceUpdatesMember verifies that a
// changed register from the same instance updates the member and bumps revision.
func TestComponentMaster_RegisterChangedSameInstanceUpdatesMember(t *testing.T) {
	m, server, rec := newTestServer(t)

	oldMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, oldMember)))

	notified := 0
	m.OnUpdateMember(func(cfacade.IMember) { notified++ })
	rec.reset()

	newMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, newMember)))

	if notified != 1 {
		t.Fatalf("changed register should notify once, got %d", notified)
	}
	if member, ok := m.GetMember("client-1"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("changed member was not applied")
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(revisionHeader) != "3" {
		t.Fatalf("expected one snapshot with revision 3, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_RegisterSelfIgnored verifies that a client cannot register
// the server's own nodeID.
func TestComponentMaster_RegisterSelfIgnored(t *testing.T) {
	m, server, rec := newTestServer(t)

	selfData := memberBytes(t, m, &cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{"evil": "1"}})
	serverProcess(server, newActionMsg(actionRegister, selfData))

	member, ok := m.GetMember("master-1")
	if !ok || len(member.GetSettings()) != 0 {
		t.Fatal("client register must not overwrite the server member")
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("self register should not publish, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_RegisterReplacesDuplicateNodeID verifies that a different
// instance registering an existing nodeID kicks the old instance and replaces
// the member.
func TestComponentMaster_RegisterReplacesDuplicateNodeID(t *testing.T) {
	m, server, rec := newTestServer(t)

	oldMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-old", memberBytes(t, m, oldMember)))
	if st := server.states["client-1"]; st == nil || st.instanceID != "inst-old" {
		t.Fatalf("node state = %+v, want instanceID inst-old", st)
	}
	rec.reset()

	newMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-new", memberBytes(t, m, newMember)))

	if st := server.states["client-1"]; st == nil || st.instanceID != "inst-new" {
		t.Fatalf("node state = %+v, want instanceID inst-new", st)
	}
	member, ok := m.GetMember("client-1")
	if !ok || member.GetSettings()["state"] != "new" {
		t.Fatalf("member was not replaced by the new instance: %+v", member)
	}

	wantActions := []string{actionKick, actionSnapshot}
	if len(rec.msgs) != len(wantActions) {
		t.Fatalf("published %d messages, want %d", len(rec.msgs), len(wantActions))
	}
	for i, msg := range rec.msgs {
		if msg.Subject != testEventSubject {
			t.Fatalf("message %d subject = %s, want %s", i, msg.Subject, testEventSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantActions[i] {
			t.Fatalf("message %d action = %s, want %s", i, action, wantActions[i])
		}
	}

	kick := rec.msgs[0]
	if got := kick.Header.Get(targetHeader); got != "client-1" {
		t.Fatalf("kick target = %q, want %q", got, "client-1")
	}
	if got := kick.Header.Get(instanceHeader); got != "inst-old" {
		t.Fatalf("kick instance = %q, want %q", got, "inst-old")
	}
	if got := kick.Header.Get(epochHeader); got != "epoch-1" {
		t.Fatalf("kick epoch = %q, want %q", got, "epoch-1")
	}

	snapshot := rec.msgs[1]
	if got := snapshot.Header.Get(revisionHeader); got != "3" {
		t.Fatalf("snapshot revision = %q, want %q", got, "3")
	}
	members := snapshotMembersFromMsg(t, m, snapshot)
	if member, ok := members["client-1"]; !ok || member.GetSettings()["state"] != "new" {
		t.Fatalf("snapshot does not carry the replaced member: %+v", member)
	}
}

// TestComponentMaster_UpdateUpdatesKnownMember verifies that an update for a
// known member replaces it, refreshes lastAt and broadcasts a new snapshot.
func TestComponentMaster_UpdateUpdatesKnownMember(t *testing.T) {
	m, server, rec := newTestServer(t)

	initial := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, initial)))
	server.states["client-1"].lastAt = 1
	rec.reset()

	updated := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}}
	serverProcess(server, newInstanceActionMsg(actionUpdate, "inst-1", memberBytes(t, m, updated)))

	member, ok := m.GetMember("client-1")
	if !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("update did not update the member")
	}
	if st := server.states["client-1"]; st == nil || st.lastAt <= 1 {
		t.Fatalf("node state lastAt not refreshed: %+v", st)
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(revisionHeader) != "3" {
		t.Fatalf("expected one snapshot with revision 3, got %d messages", len(rec.msgs))
	}
	members := snapshotMembersFromMsg(t, m, rec.msgs[0])
	if member, ok := members["client-1"]; !ok || member.GetSettings()["state"] != "new" {
		t.Fatalf("snapshot does not carry the update: %+v", member)
	}
}

// TestComponentMaster_UpdateUnknownIgnored verifies that an update for an
// unknown node does not create the member or publish a snapshot.
func TestComponentMaster_UpdateUnknownIgnored(t *testing.T) {
	m, server, rec := newTestServer(t)

	ghost := &cproto.Member{NodeID: "ghost", NodeType: "game", Settings: map[string]string{}}
	serverProcess(server, newInstanceActionMsg(actionUpdate, "inst-1", memberBytes(t, m, ghost)))

	if _, ok := m.GetMember("ghost"); ok {
		t.Fatal("unknown member must not be added by an update")
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("unknown update should not publish, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_UpdateRejectsStaleInstance verifies stale instance updates
// are ignored and re-kick the stale instance.
func TestComponentMaster_UpdateRejectsStaleInstance(t *testing.T) {
	m, server, rec := newTestServer(t)

	newMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-new", memberBytes(t, m, newMember)))
	rec.reset()

	staleMember := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "stale"}}
	serverProcess(server, newInstanceActionMsg(actionUpdate, "inst-old", memberBytes(t, m, staleMember)))

	member, ok := m.GetMember("client-1")
	if !ok || member.GetSettings()["state"] != "new" {
		t.Fatalf("stale update must be ignored, got %+v", member)
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1 kick", len(rec.msgs))
	}
	if action := rec.msgs[0].Header.Get(actionHeader); action != actionKick {
		t.Fatalf("action = %s, want %s", action, actionKick)
	}
	if got := rec.msgs[0].Header.Get(instanceHeader); got != "inst-old" {
		t.Fatalf("kick instance = %q, want %q", got, "inst-old")
	}
}

// TestComponentMaster_UnregisterRemovesMember verifies unregister removes the
// member, clears lastAt/instance and broadcasts a snapshot without it.
func TestComponentMaster_UnregisterRemovesMember(t *testing.T) {
	m, server, rec := newTestServer(t)

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, member)))
	rec.reset()

	serverProcess(server, newInstanceActionMsg(actionUnregister, "inst-1", nodeIDBytes(t, m, "client-1")))

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("unregister did not remove the member")
	}
	if st, ok := server.states["client-1"]; ok {
		t.Fatalf("unregister did not clear node state: %+v", st)
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(revisionHeader) != "3" {
		t.Fatalf("expected one snapshot with revision 3, got %d messages", len(rec.msgs))
	}
	members := snapshotMembersFromMsg(t, m, rec.msgs[0])
	if _, ok := members["client-1"]; ok {
		t.Fatal("snapshot still contains the unregistered member")
	}
}

// TestComponentMaster_UnregisterRejectsStaleInstance verifies a stale instance
// cannot remove the current member.
func TestComponentMaster_UnregisterRejectsStaleInstance(t *testing.T) {
	m, server, rec := newTestServer(t)

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-new", memberBytes(t, m, member)))
	rec.reset()

	serverProcess(server, newInstanceActionMsg(actionUnregister, "inst-old", nodeIDBytes(t, m, "client-1")))
	if _, ok := m.GetMember("client-1"); !ok {
		t.Fatal("stale unregister must not remove the current member")
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(actionHeader) != actionKick {
		t.Fatalf("expected one kick message, got %d", len(rec.msgs))
	}

	rec.reset()
	serverProcess(server, newInstanceActionMsg(actionUnregister, "inst-new", nodeIDBytes(t, m, "client-1")))
	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("current instance unregister should remove the member")
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(actionHeader) != actionSnapshot {
		t.Fatalf("expected one snapshot broadcast, got %d", len(rec.msgs))
	}
}

// TestComponentMaster_HeartbeatRefreshesLastAt verifies a current instance
// heartbeat refreshes lastAt without publishing.
func TestComponentMaster_HeartbeatRefreshesLastAt(t *testing.T) {
	m, server, rec := newTestServer(t)

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-1", memberBytes(t, m, member)))
	server.states["client-1"].lastAt = 1
	rec.reset()

	serverProcess(server, newInstanceActionMsg(actionHeartbeat, "inst-1", nodeIDBytes(t, m, "client-1")))

	if st := server.states["client-1"]; st == nil || st.lastAt <= 1 {
		t.Fatalf("node state lastAt not refreshed: %+v", st)
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("heartbeat should not publish, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_HeartbeatUnknownIgnored verifies heartbeats for unknown
// nodes are ignored without publishing or recording a timestamp.
func TestComponentMaster_HeartbeatUnknownIgnored(t *testing.T) {
	m, server, rec := newTestServer(t)

	serverProcess(server, newInstanceActionMsg(actionHeartbeat, "inst-1", nodeIDBytes(t, m, "unknown")))

	if st := server.states["unknown"]; st != nil {
		t.Fatal("node state should not record an unknown node")
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("unknown heartbeat should not publish, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_HeartbeatRejectsStaleInstance verifies stale instance
// heartbeats do not refresh lastAt and trigger a kick.
func TestComponentMaster_HeartbeatRejectsStaleInstance(t *testing.T) {
	m, server, rec := newTestServer(t)

	member := &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}}
	serverProcess(server, newInstanceActionMsg(actionRegister, "inst-new", memberBytes(t, m, member)))
	oldLastAt := time.Now().Add(-time.Minute).UnixMilli()
	server.states["client-1"].lastAt = oldLastAt
	rec.reset()

	serverProcess(server, newInstanceActionMsg(actionHeartbeat, "inst-old", nodeIDBytes(t, m, "client-1")))

	if st := server.states["client-1"]; st == nil || st.lastAt != oldLastAt {
		t.Fatalf("stale heartbeat must not refresh lastAt, got %+v", st)
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1 kick", len(rec.msgs))
	}
	if action := rec.msgs[0].Header.Get(actionHeader); action != actionKick {
		t.Fatalf("action = %s, want %s", action, actionKick)
	}
	if got := rec.msgs[0].Header.Get(instanceHeader); got != "inst-old" {
		t.Fatalf("kick instance = %q, want %q", got, "inst-old")
	}

	rec.reset()
	serverProcess(server, newInstanceActionMsg(actionHeartbeat, "inst-new", nodeIDBytes(t, m, "client-1")))
	if len(rec.msgs) != 0 {
		t.Fatalf("current instance heartbeat should not publish, got %d messages", len(rec.msgs))
	}
	if st := server.states["client-1"]; st == nil || st.lastAt == oldLastAt {
		t.Fatal("current instance heartbeat should refresh lastAt")
	}
}

// TestComponentMaster_UpdateSetting_SelfMissing verifies that UpdateSetting is a
// no-op when the local member is not in the member table.
func TestComponentMaster_UpdateSetting_SelfMissing(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")

	m.UpdateSetting("key", "value")

	if _, ok := m.GetMember("master-1"); ok {
		t.Fatal("UpdateSetting should not create a missing self member")
	}
	if st := asServer(t, m).states["master-1"]; st != nil {
		t.Fatal("UpdateSetting should not touch node state")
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

// TestComponentMaster_CheckMemberTimeout_TimeoutRemoved verifies that members
// whose heartbeat has expired are removed from the member map and broadcast.
func TestComponentMaster_CheckMemberTimeout_TimeoutRemoved(t *testing.T) {
	m, server, rec := newTestServer(t)

	now := time.Now().UnixMilli()
	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000,
	})
	server.states["client-1"] = &nodeState{lastAt: now - 10000}

	server.checkMemberTimeout()
	server.flushSnapshot()

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("timeout member should have been removed")
	}
	if len(rec.msgs) != 1 || rec.msgs[0].Header.Get(actionHeader) != actionSnapshot {
		t.Fatalf("expected one snapshot broadcast after timeout, got %d messages", len(rec.msgs))
	}
	members := snapshotMembersFromMsg(t, m, rec.msgs[0])
	if _, ok := members["client-1"]; ok {
		t.Fatal("snapshot still contains the timed out member")
	}
}

// TestComponentMaster_CheckMemberTimeout_ActiveKept verifies that members with
// recent heartbeats are NOT removed.
func TestComponentMaster_CheckMemberTimeout_ActiveKept(t *testing.T) {
	m, server, _ := newTestServer(t)

	now := time.Now().UnixMilli()
	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000,
	})
	server.states["client-1"] = &nodeState{lastAt: now}

	server.checkMemberTimeout()

	if _, ok := m.GetMember("client-1"); !ok {
		t.Fatal("active member should not have been removed")
	}
}

// TestComponentMaster_CheckMemberTimeout_SelfSkipped verifies that the local node
// is never removed during timeout checking, even though it has no fresh heartbeat.
func TestComponentMaster_CheckMemberTimeout_SelfSkipped(t *testing.T) {
	m, server, _ := newTestServer(t)

	server.checkMemberTimeout()

	if _, ok := m.GetMember("master-1"); !ok {
		t.Fatal("self should never be removed by timeout check")
	}
}

// TestComponentMaster_CheckMemberTimeout_UsesLastAt verifies that the timeout
// decision uses the node state timestamp, and that a missing timestamp is
// treated as just seen.
func TestComponentMaster_CheckMemberTimeout_UsesLastAt(t *testing.T) {
	m, server, _ := newTestServer(t)
	now := time.Now().UnixMilli()

	m.AddMember(&cproto.Member{
		NodeID:           "client-1",
		HeartbeatTimeout: 3000,
	})

	// A missing timestamp is recorded as now and the member is kept.
	server.checkMemberTimeout()
	if _, ok := m.GetMember("client-1"); !ok {
		t.Fatal("a missing timestamp should be treated as just seen")
	}
	if st := server.states["client-1"]; st == nil || st.lastAt == 0 {
		t.Fatal("missing timestamp should be initialized")
	}

	server.states["client-1"].lastAt = now - 10000
	server.checkMemberTimeout()
	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("expected timeout from an expired timestamp")
	}
}

// TestComponentMaster_RemoveMember_ClearsState verifies that removing a member
// also drops its heartbeat timestamp and instance ID.
func TestComponentMaster_RemoveMember_ClearsState(t *testing.T) {
	m, server, _ := newTestServer(t)
	m.AddMember(&cproto.Member{NodeID: "client-1", HeartbeatTimeout: 3000})
	server.states["client-1"] = &nodeState{lastAt: time.Now().UnixMilli(), instanceID: "inst-1"}

	server.RemoveMember("client-1")

	if _, ok := m.GetMember("client-1"); ok {
		t.Fatal("member should have been removed")
	}
	if st, ok := server.states["client-1"]; ok {
		t.Fatalf("node state entry should have been removed: %+v", st)
	}
}

// TestComponentMaster_UpdateRequest_RefreshesLastAt verifies that an accepted
// update replaces the member and refreshes the server's heartbeat timestamp.
func TestComponentMaster_UpdateRequest_RefreshesLastAt(t *testing.T) {
	m, server, _ := newTestServer(t)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "old"}})
	server.states["client-1"] = &nodeState{lastAt: 1}

	updateData := memberBytes(t, m, &cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "new"}})
	serverProcess(server, newActionMsg(actionUpdate, updateData))

	member, found := m.GetMember("client-1")
	if !found || member.GetSettings()["state"] != "new" {
		t.Fatal("member update was not applied")
	}

	if st := server.states["client-1"]; st == nil || st.lastAt <= 1 {
		t.Fatalf("node state lastAt was not refreshed: %+v", st)
	}
}

// TestComponentMaster_CheckMemberTimeout_TypeError verifies that a non-Member value
// in the member map is skipped gracefully (logged, not panicked).
func TestComponentMaster_CheckMemberTimeout_TypeError(t *testing.T) {
	m, server, _ := newTestServer(t)

	m.memberMap.Store("bad-node", "not a member")

	server.checkMemberTimeout()
}

// TestComponentMaster_BatchRegisterBroadcastsSingleSnapshot verifies inbox
// draining batches multiple requests into one snapshot broadcast with a single
// revision increment.
func TestComponentMaster_BatchRegisterBroadcastsSingleSnapshot(t *testing.T) {
	m, server, rec := newTestServer(t)

	for i := 1; i <= 3; i++ {
		member := &cproto.Member{
			NodeID:   "client-" + strconv.Itoa(i),
			NodeType: "game",
			Settings: map[string]string{},
		}
		server.inbox <- newInstanceActionMsg(actionRegister, "inst-"+strconv.Itoa(i), memberBytes(t, m, member))
	}

	server.drainInbox()
	server.flushSnapshot()

	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1 batched snapshot", len(rec.msgs))
	}
	if got := rec.msgs[0].Header.Get(revisionHeader); got != "2" {
		t.Fatalf("snapshot revision = %q, want %q", got, "2")
	}
	members := snapshotMembersFromMsg(t, m, rec.msgs[0])
	if len(members) != 4 {
		t.Fatalf("snapshot members = %d, want 4", len(members))
	}
}

// TestComponentMaster_RunLoopInitialSnapshotAndWake verifies the run loop
// broadcasts an initial snapshot with the server epoch, processes inbox
// requests into snapshots and reacts to local UpdateSetting wake signals.
func TestComponentMaster_RunLoopInitialSnapshotAndWake(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.eventSubject = testEventSubject
	m.requestSubject = testRequestSubject
	m.AddMember(&cproto.Member{
		NodeID:   "master-1",
		NodeType: "master",
		Settings: map[string]string{},
	})

	server := asServer(t, m)
	server.serverEpoch = "epoch-1"
	rec := newAsyncRecorder()
	m.publisher = rec

	server.ctx, server.cancel = context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		server.run()
		close(done)
	}()
	defer func() {
		server.cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("server run loop did not exit on cancel")
		}
	}()

	// Initial snapshot with the new epoch.
	initial := waitNextMsg(t, rec.ch)
	if action := initial.Header.Get(actionHeader); action != actionSnapshot {
		t.Fatalf("initial action = %s, want %s", action, actionSnapshot)
	}
	if got := initial.Header.Get(epochHeader); got != "epoch-1" {
		t.Fatalf("initial epoch = %q, want %q", got, "epoch-1")
	}
	if got := initial.Header.Get(revisionHeader); got != "1" {
		t.Fatalf("initial revision = %q, want %q", got, "1")
	}
	initialMembers := snapshotMembersFromMsg(t, m, initial)
	if _, ok := initialMembers["master-1"]; !ok {
		t.Fatal("initial snapshot must contain the server member")
	}

	// Inbox requests are batched into one snapshot.
	for i := 1; i <= 2; i++ {
		member := &cproto.Member{
			NodeID:   "client-" + strconv.Itoa(i),
			NodeType: "game",
			Settings: map[string]string{},
		}
		server.inbox <- newInstanceActionMsg(actionRegister, "inst-"+strconv.Itoa(i), memberBytes(t, m, member))
	}

	registered := waitNextMsg(t, rec.ch)
	if action := registered.Header.Get(actionHeader); action != actionSnapshot {
		t.Fatalf("register action = %s, want %s", action, actionSnapshot)
	}
	if got := registered.Header.Get(revisionHeader); got != "2" {
		t.Fatalf("register revision = %q, want %q", got, "2")
	}
	registeredMembers := snapshotMembersFromMsg(t, m, registered)
	for _, nodeID := range []string{"client-1", "client-2"} {
		if _, ok := registeredMembers[nodeID]; !ok {
			t.Fatalf("snapshot missing %s", nodeID)
		}
	}

	// Local UpdateSetting wakes the loop and broadcasts the updated table.
	m.UpdateSetting("region", "eu")

	updated := waitNextMsg(t, rec.ch)
	if action := updated.Header.Get(actionHeader); action != actionSnapshot {
		t.Fatalf("update action = %s, want %s", action, actionSnapshot)
	}
	if got := updated.Header.Get(revisionHeader); got != "3" {
		t.Fatalf("update revision = %q, want %q", got, "3")
	}
	updatedMembers := snapshotMembersFromMsg(t, m, updated)
	if self, ok := updatedMembers["master-1"]; !ok || self.GetSettings()["region"] != "eu" {
		t.Fatalf("updated snapshot self member = %+v, want region=eu", self)
	}
}

// --- client tests ---

// TestComponentMaster_SnapshotAppliesMembersAndPrunes verifies a snapshot upserts
// its members, prunes absent members and leaves self untouched.
func TestComponentMaster_SnapshotAppliesMembersAndPrunes(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "self"}})
	m.AddMember(&cproto.Member{NodeID: "stale-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "old"}})

	var added, updated, removed []string
	m.OnAddMember(func(member cfacade.IMember) { added = append(added, member.GetNodeID()) })
	m.OnUpdateMember(func(member cfacade.IMember) { updated = append(updated, member.GetNodeID()) })
	m.OnRemoveMember(func(member cfacade.IMember) { removed = append(removed, member.GetNodeID()) })

	msg := newSnapshotMsg(t, m, "epoch-1", 1,
		&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{"state": "snapshot"}},
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{"state": "m"}},
		&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "new"}},
	)
	c.handleMessage(msg)

	if _, ok := m.GetMember("stale-1"); ok {
		t.Fatal("stale member not in snapshot should be removed")
	}
	if len(removed) != 1 || removed[0] != "stale-1" {
		t.Fatalf("removed = %v, want [stale-1]", removed)
	}
	if member, ok := m.GetMember("master-1"); !ok || member.GetSettings()["state"] != "m" {
		t.Fatal("snapshot member should be added")
	}
	if len(added) != 1 || added[0] != "master-1" {
		t.Fatalf("added = %v, want [master-1]", added)
	}
	if member, ok := m.GetMember("client-2"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("existing member should be replaced by snapshot")
	}
	if len(updated) != 1 || updated[0] != "client-2" {
		t.Fatalf("updated = %v, want [client-2]", updated)
	}
	if member, ok := m.GetMember("client-1"); !ok || member.GetSettings()["state"] != "self" {
		t.Fatal("self member must not be replaced by snapshot")
	}
	if !c.registered.Load() {
		t.Fatal("client should be marked registered when snapshot contains self")
	}
	if c.lastRevision != 1 {
		t.Fatalf("lastRevision = %d, want 1", c.lastRevision)
	}
}

// TestComponentMaster_SnapshotSkipsOlderRevision verifies snapshots with an
// older or equal revision in the same epoch are ignored.
func TestComponentMaster_SnapshotSkipsOlderRevision(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})

	newer := newSnapshotMsg(t, m, "epoch-1", 2,
		&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}},
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}},
		&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "new"}},
	)
	c.handleMessage(newer)

	older := newSnapshotMsg(t, m, "epoch-1", 1,
		&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}},
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}},
	)
	c.handleMessage(older)

	member, ok := m.GetMember("client-2")
	if !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("older revision snapshot must not modify members")
	}
	if !c.registered.Load() {
		t.Fatal("client should stay registered")
	}

	// A newer revision is applied and prunes the absent member.
	next := newSnapshotMsg(t, m, "epoch-1", 3,
		&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}},
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}},
	)
	c.handleMessage(next)
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("newer snapshot should prune absent client-2")
	}
}

// TestComponentMaster_SnapshotWithoutSelfNotRegistered verifies the registered
// flag reflects whether the snapshot contains this node's member.
func TestComponentMaster_SnapshotWithoutSelfNotRegistered(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)

	c.handleMessage(newSnapshotMsg(t, m, "epoch-1", 1,
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}},
	))
	if c.registered.Load() {
		t.Fatal("client must not be registered when snapshot lacks its own member")
	}

	c.handleMessage(newSnapshotMsg(t, m, "epoch-1", 2,
		&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}},
		&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}},
	))
	if !c.registered.Load() {
		t.Fatal("client should be registered when snapshot contains its own member")
	}
}

// TestComponentMaster_SnapshotFirstEpochContactRemovesImmediately verifies the
// first observed epoch is normal behavior (no grace period).
func TestComponentMaster_SnapshotFirstEpochContactRemovesImmediately(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "stale-1", NodeType: "game"})

	removed := make([]string, 0)
	m.OnRemoveMember(func(member cfacade.IMember) {
		removed = append(removed, member.GetNodeID())
	})

	c.handleMessage(newSnapshotMsg(t, m, "epoch-1", 1,
		&cproto.Member{NodeID: "client-1", NodeType: "game"},
		&cproto.Member{NodeID: "master-1", NodeType: "master"},
	))

	if _, ok := m.GetMember("stale-1"); ok {
		t.Fatal("first snapshot contact should remove stale members immediately")
	}
	if len(removed) != 1 || removed[0] != "stale-1" {
		t.Fatalf("removed = %v, want [stale-1]", removed)
	}
	if !c.graceDeadline.IsZero() || c.graceSnapshot != nil {
		t.Fatal("first epoch contact must not start a grace period")
	}
	if !c.registered.Load() {
		t.Fatal("client should be marked registered after snapshot is applied")
	}
}

// TestComponentMaster_SnapshotEpochChangeUsesGracePeriod verifies that a server
// epoch change keeps absent members during the grace period and prunes them
// against the latest snapshot once the deadline passes.
func TestComponentMaster_SnapshotEpochChangeUsesGracePeriod(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)
	c.heartbeatInterval = time.Minute
	m.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game"})

	removed := make([]string, 0)
	m.OnRemoveMember(func(member cfacade.IMember) {
		removed = append(removed, member.GetNodeID())
	})

	// Baseline snapshot with epoch-1.
	c.handleMessage(newSnapshotMsg(t, m, "epoch-1", 1,
		&cproto.Member{NodeID: "client-1", NodeType: "game"},
		&cproto.Member{NodeID: "master-1", NodeType: "master"},
		&cproto.Member{NodeID: "client-2", NodeType: "game"},
		&cproto.Member{NodeID: "client-3", NodeType: "game"},
		&cproto.Member{NodeID: "client-4", NodeType: "game"},
	))
	if len(removed) != 0 {
		t.Fatalf("baseline snapshot must not remove members, removed = %v", removed)
	}

	// Server restarts: new epoch with a partial snapshot missing client-2/3/4.
	c.handleMessage(newSnapshotMsg(t, m, "epoch-2", 0,
		&cproto.Member{NodeID: "client-1", NodeType: "game"},
		&cproto.Member{NodeID: "master-1", NodeType: "master"},
	))
	if len(removed) != 0 {
		t.Fatalf("rollover snapshot must not remove members immediately, removed = %v", removed)
	}
	if c.graceDeadline.IsZero() {
		t.Fatal("rollover must start the grace period")
	}
	for _, nodeID := range []string{"client-2", "client-3", "client-4"} {
		if _, ok := m.GetMember(nodeID); !ok {
			t.Fatalf("%s should stay during the grace period", nodeID)
		}
	}

	// client-2 re-registers during grace: the latest snapshot records it.
	c.handleMessage(newSnapshotMsg(t, m, "epoch-2", 1,
		&cproto.Member{NodeID: "client-1", NodeType: "game"},
		&cproto.Member{NodeID: "master-1", NodeType: "master"},
		&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{"state": "back"}},
	))
	if member, ok := m.GetMember("client-2"); !ok || member.GetSettings()["state"] != "back" {
		t.Fatal("client-2 should be updated during grace")
	}

	// Grace has not expired yet: nothing is removed.
	c.expireGrace(time.Now())
	if len(removed) != 0 {
		t.Fatalf("no member should be removed before grace expiry, removed = %v", removed)
	}

	// After the deadline only members absent from the latest snapshot are pruned.
	c.expireGrace(time.Now().Add(4 * time.Minute))
	for _, nodeID := range []string{"client-2"} {
		if _, ok := m.GetMember(nodeID); !ok {
			t.Fatalf("%s was in the latest snapshot and must not be removed", nodeID)
		}
	}
	for _, nodeID := range []string{"client-3", "client-4"} {
		if _, ok := m.GetMember(nodeID); ok {
			t.Fatalf("%s stayed absent past grace and should be removed", nodeID)
		}
	}
	if len(removed) != 2 {
		t.Fatalf("removed = %v, want client-3 and client-4", removed)
	}
	if !c.graceDeadline.IsZero() || c.graceSnapshot != nil {
		t.Fatal("grace state should be cleared after expiry")
	}

	// After grace expiry, same-epoch snapshots prune absent members immediately.
	c.handleMessage(newSnapshotMsg(t, m, "epoch-2", 2,
		&cproto.Member{NodeID: "client-1", NodeType: "game"},
		&cproto.Member{NodeID: "master-1", NodeType: "master"},
	))
	if _, ok := m.GetMember("client-2"); ok {
		t.Fatal("client-2 should be removed immediately after grace expired")
	}
}

// TestComponentMaster_ClientKickStopsDiscovery verifies kick targeting: only a
// matching target node and instance marks the client kicked (without shutting
// down the application), and the kicked client stops talking to the server.
func TestComponentMaster_ClientKickStopsDiscovery(t *testing.T) {
	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = testRequestSubject
	rec := &subjectRecorder{}
	client.publisher = rec
	c := asClient(t, client)
	c.instanceID = "inst-old"
	app := client.App().(*mockApp)

	// Kick addressed to another node is ignored.
	msg := newActionMsg(actionKick, nil)
	msg.Header.Set(targetHeader, "client-2")
	msg.Header.Set(instanceHeader, "inst-old")
	c.handleMessage(msg)
	if c.kicked.Load() {
		t.Fatal("kick for another node must be ignored")
	}

	// Kick for another instance of the same node is ignored.
	msg = newActionMsg(actionKick, nil)
	msg.Header.Set(targetHeader, "client-1")
	msg.Header.Set(instanceHeader, "inst-new")
	c.handleMessage(msg)
	if c.kicked.Load() {
		t.Fatal("kick for another instance must be ignored")
	}

	// Matching kick marks this instance kicked without shutting the app down.
	client.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})
	client.AddMember(&cproto.Member{NodeID: "client-2", NodeType: "game", Settings: map[string]string{}})
	cluster := &mockCluster{}
	app.cluster = cluster
	msg = newActionMsg(actionKick, nil)
	msg.Header.Set(targetHeader, "client-1")
	msg.Header.Set(instanceHeader, "inst-old")
	c.handleMessage(msg)
	if !c.kicked.Load() {
		t.Fatal("matching kick should mark client kicked")
	}
	if app.shutdowns.Load() != 0 {
		t.Fatalf("matching kick must not shutdown the app, shutdowns = %d", app.shutdowns.Load())
	}
	if len(client.Map()) != 0 {
		t.Fatalf("kicked client must clear its member table, got %d members", len(client.Map()))
	}
	if cluster.closeCalls.Load() != 1 {
		t.Fatalf("kicked client must close the cluster once, got %d", cluster.closeCalls.Load())
	}

	// A kicked client ignores further messages and publishes nothing.
	c.sendHeartbeat2Server()
	c.sendRegister2Server()
	client.UpdateSetting("region", "eu")
	if len(rec.msgs) != 0 {
		t.Fatalf("kicked client must not publish, got %d messages", len(rec.msgs))
	}
	if cluster.closeCalls.Load() != 1 {
		t.Fatalf("cluster must stay closed, got %d close calls", cluster.closeCalls.Load())
	}
}

// TestComponentMaster_ServerOfflineNotice verifies graceful server shutdown
// broadcasts server_offline with the server epoch and clients mark themselves
// unregistered, ignoring notices from a stale epoch.
func TestComponentMaster_ServerOfflineNotice(t *testing.T) {
	_, server, rec := newTestServer(t)
	server.onStop()
	if len(rec.msgs) != 1 {
		t.Fatalf("published %d messages, want 1", len(rec.msgs))
	}
	if got := rec.msgs[0].Header.Get(actionHeader); got != actionServerOffline {
		t.Fatalf("action = %q, want %q", got, actionServerOffline)
	}
	if got := rec.msgs[0].Header.Get(epochHeader); got != "epoch-1" {
		t.Fatalf("epoch = %q, want %q", got, "epoch-1")
	}

	client := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, client)
	c.registered.Store(true)
	c.observedEpoch = "epoch-1"

	stale := newActionMsg(actionServerOffline, nil)
	stale.Header.Set(epochHeader, "epoch-old")
	c.handleMessage(stale)
	if !c.registered.Load() {
		t.Fatal("stale server_offline must be ignored")
	}

	offline := newActionMsg(actionServerOffline, nil)
	offline.Header.Set(epochHeader, "epoch-1")
	c.handleMessage(offline)
	if c.registered.Load() {
		t.Fatal("server_offline should mark client unregistered")
	}
}

// TestComponentMaster_ClientPublishCarriesInstanceID verifies all client
// requests go to the request subject carrying the instance_id header.
func TestComponentMaster_ClientPublishCarriesInstanceID(t *testing.T) {
	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = testRequestSubject
	client.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})
	c := asClient(t, client)
	c.instanceID = "inst-1"
	rec := &subjectRecorder{}
	client.publisher = rec

	c.sendHeartbeat2Server()
	c.sendRegister2Server()
	client.UpdateSetting("region", "eu")
	c.sendUnregister("client-1")

	wantActions := []string{actionHeartbeat, actionRegister, actionUpdate, actionUnregister}
	if len(rec.msgs) != len(wantActions) {
		t.Fatalf("client published %d messages, want %d", len(rec.msgs), len(wantActions))
	}
	for i, msg := range rec.msgs {
		if msg.Subject != testRequestSubject {
			t.Fatalf("client message %d subject = %s, want %s", i, msg.Subject, testRequestSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantActions[i] {
			t.Fatalf("client message %d action = %s, want %s", i, action, wantActions[i])
		}
		if got := msg.Header.Get(instanceHeader); got != "inst-1" {
			t.Fatalf("client message %d instance_id = %q, want %q", i, got, "inst-1")
		}
		if got := msg.Header.Get(epochHeader); got != "" {
			t.Fatalf("client message %d must not carry server_epoch, got %q", i, got)
		}
	}
}

// TestComponentMaster_ClientKickedOnStopSkipsUnregister verifies a kicked client
// does not publish an unregister request on stop.
func TestComponentMaster_ClientKickedOnStopSkipsUnregister(t *testing.T) {
	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = testRequestSubject
	rec := &subjectRecorder{}
	client.publisher = rec

	c := asClient(t, client)
	c.kicked.Store(true)
	c.stop()
	if len(rec.msgs) != 0 {
		t.Fatalf("kicked client must not publish on stop, got %d messages", len(rec.msgs))
	}

	c.kicked.Store(false)
	c.stop()
	if len(rec.msgs) != 1 {
		t.Fatalf("normal stop should publish unregister, got %d messages", len(rec.msgs))
	}
	if action := rec.msgs[0].Header.Get(actionHeader); action != actionUnregister {
		t.Fatalf("action = %s, want %s", action, actionUnregister)
	}
}

// TestComponentMaster_ClientTickerExitsWhenKicked verifies a kicked client
// ticker exits immediately without publishing.
func TestComponentMaster_ClientTickerExitsWhenKicked(t *testing.T) {
	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = testRequestSubject
	client.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})
	rec := &subjectRecorder{}
	client.publisher = rec

	c := asClient(t, client)
	c.heartbeatInterval = 10 * time.Millisecond
	c.ctx, c.cancel = context.WithCancel(context.Background())
	defer c.cancel()
	c.kicked.Store(true)

	done := make(chan struct{})
	go func() {
		c.clientTicker()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("clientTicker should exit when kicked")
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("kicked clientTicker must not publish, got %d messages", len(rec.msgs))
	}
}

// TestComponentMaster_ClientTickerRegisterThenHeartbeat verifies the ticker
// registers while not registered and switches to heartbeats once registered.
func TestComponentMaster_ClientTickerRegisterThenHeartbeat(t *testing.T) {
	client := newTestComponentMaster("client-1", "master-1")
	client.requestSubject = testRequestSubject
	client.AddMember(&cproto.Member{NodeID: "client-1", NodeType: "game", Settings: map[string]string{}})
	client.publisher = newAsyncRecorder()
	rec := client.publisher.(*asyncRecorder)

	c := asClient(t, client)
	c.heartbeatInterval = 10 * time.Millisecond
	c.ctx, c.cancel = context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		c.clientTicker()
		close(done)
	}()

	first := waitNextMsg(t, rec.ch)
	if action := first.Header.Get(actionHeader); action != actionRegister {
		t.Fatalf("first action = %s, want %s", action, actionRegister)
	}

	c.registered.Store(true)
	next := waitNextMsg(t, rec.ch)
	if action := next.Header.Get(actionHeader); action != actionHeartbeat {
		t.Fatalf("next action = %s, want %s", action, actionHeartbeat)
	}

	c.cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("clientTicker should exit on cancel")
	}
}
