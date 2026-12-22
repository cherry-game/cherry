package cherryDiscovery

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
)

type publishRecorder struct {
	eventSubject  string
	total         int
	snapshots     int
	kicks         int
	wrongSubjects int
	lastRevision  uint64
}

func (r *publishRecorder) PublishMsg(msg *nats.Msg) error {
	r.total++
	if msg.Subject != r.eventSubject {
		r.wrongSubjects++
	}

	switch msg.Header.Get(actionHeader) {
	case actionSnapshot:
		r.snapshots++
		if rev, err := strconv.ParseUint(msg.Header.Get(revisionHeader), 10, 64); err == nil {
			r.lastRevision = rev
		}
	case actionKick:
		r.kicks++
	}
	return nil
}

func masterRegisterMsg(t *testing.T, m *ComponentMaster, member *cproto.Member) *nats.Msg {
	t.Helper()

	data, err := m.member2Bytes(member)
	if err != nil {
		t.Fatalf("member2Bytes failed: err = %v", err)
	}
	return newInstanceActionMsg(actionRegister, "inst-"+member.NodeID, data)
}

func masterNodeIDMsg(t *testing.T, m *ComponentMaster, action, nodeID string) *nats.Msg {
	t.Helper()

	data, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: err = %v", err)
	}
	return newInstanceActionMsg(action, "inst-"+nodeID, data)
}

// TestComponentMaster_Handles1000Clients simulates one server serving 1000
// discovery clients: batched register, heartbeat, settings update, timeout and
// unregister, verifying the authoritative member table and snapshot revisions.
func TestComponentMaster_Handles1000Clients(t *testing.T) {
	const clients = 1000

	m := newTestComponentMaster("master-1", "master-1")
	m.eventSubject = testEventSubject
	m.requestSubject = testRequestSubject
	rec := &publishRecorder{eventSubject: m.eventSubject}
	m.publisher = rec

	m.AddMember(&cproto.Member{
		NodeID:           "master-1",
		NodeType:         "master",
		HeartbeatTimeout: 3000,
		Settings:         map[string]string{},
	})
	server := asServer(t, m)
	server.serverEpoch = "epoch-bench"

	start := time.Now()
	for i := 0; i < clients; i++ {
		nodeID := fmt.Sprintf("client-%04d", i)
		server.process(masterRegisterMsg(t, m, &cproto.Member{
			NodeID:           nodeID,
			NodeType:         "game",
			HeartbeatTimeout: 3000,
			Settings:         map[string]string{},
		}))
	}
	server.flushSnapshot()
	registerElapsed := time.Since(start)

	if got := len(m.Map()); got != clients+1 {
		t.Fatalf("member count = %d, want %d", got, clients+1)
	}
	if rec.snapshots != 1 {
		t.Fatalf("snapshot broadcasts = %d, want 1 batched snapshot", rec.snapshots)
	}
	if rec.lastRevision != 2 {
		t.Fatalf("snapshot revision = %d, want 2", rec.lastRevision)
	}

	// All 1000 clients send heartbeats; server refreshes their timestamps.
	for i := 0; i < clients; i++ {
		nodeID := fmt.Sprintf("client-%04d", i)
		server.process(masterNodeIDMsg(t, m, actionHeartbeat, nodeID))
	}
	server.flushSnapshot()

	// Fresh heartbeats must not be evicted by a timeout scan.
	server.checkMemberTimeout()
	server.flushSnapshot()
	if got := len(m.Map()); got != clients+1 {
		t.Fatalf("member count after fresh timeout scan = %d, want %d", got, clients+1)
	}
	if rec.snapshots != 1 {
		t.Fatalf("heartbeats and fresh timeout scan must not broadcast, snapshots = %d", rec.snapshots)
	}

	// Unknown heartbeat is ignored without publishing.
	server.process(masterNodeIDMsg(t, m, actionHeartbeat, "unknown-node"))
	server.flushSnapshot()
	if rec.snapshots != 1 {
		t.Fatalf("unknown heartbeat must not broadcast, snapshots = %d", rec.snapshots)
	}

	// Settings update refreshes the member and node state lastAt.
	updateData, err := m.member2Bytes(&cproto.Member{
		NodeID:           "client-0000",
		NodeType:         "game",
		HeartbeatTimeout: 3000,
		Settings:         map[string]string{"region": "eu"},
	})
	if err != nil {
		t.Fatalf("member2Bytes failed: err = %v", err)
	}
	server.states["client-0000"].lastAt = 1
	server.process(newInstanceActionMsg(actionUpdate, "inst-client-0000", updateData))
	server.flushSnapshot()

	member, ok := m.GetMember("client-0000")
	if !ok || member.GetSettings()["region"] != "eu" {
		t.Fatal("update did not update the member")
	}
	if st := server.states["client-0000"]; st == nil || st.lastAt <= 1 {
		t.Fatalf("node state lastAt not refreshed: %+v", st)
	}
	if rec.snapshots != 2 || rec.lastRevision != 3 {
		t.Fatalf("update snapshots = %d, revision = %d, want 2/3", rec.snapshots, rec.lastRevision)
	}

	// Unregister removes the member and broadcasts a snapshot.
	server.process(masterNodeIDMsg(t, m, actionUnregister, "client-0001"))
	server.flushSnapshot()
	if _, ok := m.GetMember("client-0001"); ok {
		t.Fatal("unregister did not remove the member")
	}
	if rec.snapshots != 3 || rec.lastRevision != 4 {
		t.Fatalf("unregister snapshots = %d, revision = %d, want 3/4", rec.snapshots, rec.lastRevision)
	}

	// Expired heartbeat is evicted by the timeout scan.
	server.states["client-0002"].lastAt = time.Now().UnixMilli() - 10000
	server.checkMemberTimeout()
	server.flushSnapshot()
	if _, ok := m.GetMember("client-0002"); ok {
		t.Fatal("timed out client was not evicted")
	}
	if rec.snapshots != 4 || rec.lastRevision != 5 {
		t.Fatalf("timeout snapshots = %d, revision = %d, want 4/5", rec.snapshots, rec.lastRevision)
	}

	wantMembers := clients + 1 - 2 // remove client-0001 and timeout client-0002
	if got := len(m.Map()); got != wantMembers {
		t.Fatalf("final member count = %d, want %d", got, wantMembers)
	}
	if rec.wrongSubjects != 0 {
		t.Fatalf("server published %d messages on non-event subjects", rec.wrongSubjects)
	}

	t.Logf("1000 clients: register elapsed = %v, total publishes = %d", registerElapsed, rec.total)
}
