package cherryDiscovery

import (
	"fmt"
	"testing"
	"time"

	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
)

type publishRecorder struct {
	eventSubject    string
	total           int
	adds            int
	updates         int
	removes         int
	registerReplies int
	registerReq     int
	wrongSubjects   int
}

func (r *publishRecorder) PublishMsg(msg *nats.Msg) error {
	r.total++
	if msg.Subject != r.eventSubject {
		r.wrongSubjects++
	}

	switch msg.Header.Get(actionHeader) {
	case actionAdd:
		r.adds++
	case actionUpdate:
		r.updates++
	case actionRemove:
		r.removes++
	case actionRegisterReply:
		r.registerReplies++
	case actionRegisterRequired:
		r.registerReq++
	}
	return nil
}

func masterRegisterMsg(t *testing.T, m *ComponentMaster, member *cproto.Member) *nats.Msg {
	t.Helper()

	data, err := m.member2Bytes(member)
	if err != nil {
		t.Fatalf("member2Bytes failed: err = %v", err)
	}
	return newActionMsg(actionRegister, data)
}

func masterNodeIDMsg(t *testing.T, m *ComponentMaster, action, nodeID string) *nats.Msg {
	t.Helper()

	data, err := m.NodeID2Bytes(nodeID)
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: err = %v", err)
	}
	return newActionMsg(action, data)
}

// TestComponentMaster_Handles1000Clients simulates one server serving 1000
// discovery workers: register, heartbeat, settings update, check_timeout and
// unregister, verifying the authoritative member table stays correct.
func TestComponentMaster_Handles1000Clients(t *testing.T) {
	const clients = 1000

	m := newTestComponentMaster("master-1", "master-1")
	m.eventSubject = "cherry.node.discovery.master-1.event"
	m.requestSubject = "cherry.node.discovery.master-1.request"
	rec := &publishRecorder{eventSubject: m.eventSubject}
	m.publisher = rec

	m.AddMember(&cproto.Member{
		NodeID:           "master-1",
		NodeType:         "master",
		HeartbeatTimeout: 3000,
		Settings:         map[string]string{},
	})

	start := time.Now()
	for i := 0; i < clients; i++ {
		nodeID := fmt.Sprintf("client-%04d", i)
		asServer(t, m).handleMessage(masterRegisterMsg(t, m, &cproto.Member{
			NodeID:           nodeID,
			NodeType:         "game",
			HeartbeatTimeout: 3000,
			Settings:         map[string]string{},
		}))
	}
	registerElapsed := time.Since(start)

	if got := len(m.Map()); got != clients+1 {
		t.Fatalf("member count = %d, want %d", got, clients+1)
	}
	if rec.adds != clients {
		t.Fatalf("add broadcasts = %d, want %d", rec.adds, clients)
	}
	if rec.registerReplies != clients {
		t.Fatalf("register replies = %d, want %d", rec.registerReplies, clients)
	}

	// All 1000 clients send heartbeats; server refreshes their timestamps.
	for i := 0; i < clients; i++ {
		nodeID := fmt.Sprintf("client-%04d", i)
		asServer(t, m).handleMessage(masterNodeIDMsg(t, m, actionHeartbeat, nodeID))
	}

	// Fresh heartbeats must not be evicted by a timeout scan.
	asServer(t, m).handleMessage(newActionMsg(actionCheckTimeout, nil))
	if got := len(m.Map()); got != clients+1 {
		t.Fatalf("member count after fresh check_timeout = %d, want %d", got, clients+1)
	}

	// Unknown heartbeat asks only that node to re-register.
	asServer(t, m).handleMessage(masterNodeIDMsg(t, m, actionHeartbeat, "unknown-node"))
	if rec.registerReq != 1 {
		t.Fatalf("register_required broadcasts = %d, want 1", rec.registerReq)
	}

	// Settings update request refreshes the member and lastAtMap.
	updateData, err := m.member2Bytes(&cproto.Member{
		NodeID:           "client-0000",
		NodeType:         "game",
		HeartbeatTimeout: 3000,
		Settings:         map[string]string{"region": "eu"},
	})
	if err != nil {
		t.Fatalf("member2Bytes failed: err = %v", err)
	}
	asServer(t, m).lastAtMap.Store("client-0000", int64(1))
	asServer(t, m).handleMessage(newActionMsg(actionUpdateRequest, updateData))

	member, ok := m.GetMember("client-0000")
	if !ok || member.GetSettings()["region"] != "eu" {
		t.Fatal("update_request did not update the member")
	}
	if ts, ok := asServer(t, m).lastAtMap.Load("client-0000"); !ok {
		t.Fatal("update_request did not refresh lastAtMap")
	} else if v, ok := ts.(int64); !ok || v <= 1 {
		t.Fatalf("lastAtMap not refreshed: %v", ts)
	}
	if rec.updates != 1 {
		t.Fatalf("update broadcasts = %d, want 1", rec.updates)
	}

	// Unregister removes the member and broadcasts remove.
	asServer(t, m).handleMessage(masterNodeIDMsg(t, m, actionUnregisterRequest, "client-0001"))
	if _, ok := m.GetMember("client-0001"); ok {
		t.Fatal("unregister_request did not remove the member")
	}
	if rec.removes != 1 {
		t.Fatalf("remove broadcasts = %d, want 1", rec.removes)
	}

	// Expired heartbeat is evicted by check_timeout.
	asServer(t, m).lastAtMap.Store("client-0002", time.Now().UnixMilli()-10000)
	asServer(t, m).handleMessage(newActionMsg(actionCheckTimeout, nil))
	if _, ok := m.GetMember("client-0002"); ok {
		t.Fatal("timed out client was not evicted")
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
