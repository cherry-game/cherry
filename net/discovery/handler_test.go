package cherryDiscovery

import (
	"testing"
	"time"

	cproto "github.com/cherry-game/cherry/net/proto"
	"github.com/nats-io/nats.go"
)

func newActionMsg(action string, data []byte) *nats.Msg {
	msg := &nats.Msg{Header: nats.Header{}, Data: data}
	msg.Header.Set(actionHeader, action)
	return msg
}

func TestComponentMaster_HandleMessageHeaderActions(t *testing.T) {
	m := newTestMaster("worker-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "gate"})

	// Worker applies add action.
	addData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionAdd, addData))
	if member, ok := m.GetMember("worker-2"); !ok || member.GetSettings()["state"] != "old" {
		t.Fatal("add action was not applied")
	}

	// Update action replaces the existing member.
	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionUpdate, updateData))
	if member, ok := m.GetMember("worker-2"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("update action was not applied")
	}

	// Remove action removes the member.
	removeData, err := m.NodeID2Bytes("worker-2")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRemove, removeData))
	if _, ok := m.GetMember("worker-2"); ok {
		t.Fatal("remove action was not applied")
	}

	// Worker ignores register action (only the master handles it).
	registerData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-3", NodeType: "game", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRegister, registerData))
	if _, ok := m.GetMember("worker-3"); ok {
		t.Fatal("worker must ignore register action")
	}
}

func TestComponentMaster_HandleCheckTimeoutSerialized(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	now := time.Now().UnixMilli()
	m.AddMember(&cproto.Member{NodeID: "worker-1", HeartbeatTimeout: 3000})
	m.lastAtMap.Store("worker-1", now-10000)

	m.handleMessage(newActionMsg(actionCheckTimeout, nil))

	if _, ok := m.GetMember("worker-1"); ok {
		t.Fatal("timed out member should be removed by check_timeout action")
	}
}

func TestComponentMaster_RegisterReplyReplacesSnapshot(t *testing.T) {
	m := newTestMaster("worker-1", "master-1")
	m.registered.Store(false)
	m.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "stale-1", NodeType: "game"})
	m.AddMember(&cproto.Member{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "old"}})

	list := &cproto.MemberList{List: []*cproto.Member{
		{NodeID: "worker-1", NodeType: "game", Settings: map[string]string{"state": "self"}},
		{NodeID: "master-1", NodeType: "master", Settings: map[string]string{"state": "m"}},
		{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "new"}},
	}}
	data, err := m.App().Serializer().Marshal(list)
	if err != nil {
		t.Fatalf("marshal member list: %v", err)
	}

	msg := newActionMsg(actionRegisterReply, data)
	msg.Header.Set(targetHeader, "worker-1")
	m.handleMessage(msg)

	if _, ok := m.GetMember("stale-1"); ok {
		t.Fatal("stale member not in snapshot should be removed")
	}
	if member, ok := m.GetMember("master-1"); !ok || member.GetSettings()["state"] != "m" {
		t.Fatal("snapshot member should be added")
	}
	if member, ok := m.GetMember("worker-2"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("existing member should be replaced by snapshot")
	}
	if member, ok := m.GetMember("worker-1"); !ok || member.GetSettings()["state"] != "" {
		t.Fatal("self member must not be replaced by snapshot")
	}
	if !m.registered.Load() {
		t.Fatal("worker should be marked registered after snapshot is applied")
	}

	// A reply targeted at another node must be ignored.
	m.registered.Store(false)
	other := newActionMsg(actionRegisterReply, data)
	other.Header.Set(targetHeader, "worker-9")
	m.handleMessage(other)
	if m.registered.Load() {
		t.Fatal("reply targeting another node must be ignored")
	}
}

func TestComponentMaster_UpdateAndUnregisterRequests(t *testing.T) {
	m := newTestMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "game", Settings: map[string]string{"state": "old"}})

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-1", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionUpdateRequest, updateData))
	if member, ok := m.GetMember("worker-1"); !ok || member.GetSettings()["state"] != "new" {
		t.Fatal("update_request should update the master member table")
	}
	if _, ok := m.lastAtMap.Load("worker-1"); !ok {
		t.Fatal("update_request should refresh lastAtMap on the master")
	}

	nodeData, err := m.NodeID2Bytes("worker-1")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionUnregisterRequest, nodeData))
	if _, ok := m.GetMember("worker-1"); ok {
		t.Fatal("unregister_request should remove the member on the master")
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

	// Worker requests must go to the master-only request subject.
	worker := newTestMaster("worker-1", "master-1")
	worker.eventSubject = eventSubject
	worker.requestSubject = requestSubject
	worker.AddMember(&cproto.Member{NodeID: "worker-1", NodeType: "game", Settings: map[string]string{}})
	wrec := &subjectRecorder{}
	worker.publisher = wrec

	worker.sendHeartbeat2Master()
	worker.sendRegister2Master()
	worker.UpdateSetting("region", "eu")
	worker.sendUnregister("worker-1")

	wantWorkerActions := []string{actionHeartbeat, actionRegister, actionUpdateRequest, actionUnregisterRequest}
	if len(wrec.msgs) != len(wantWorkerActions) {
		t.Fatalf("worker published %d messages, want %d", len(wrec.msgs), len(wantWorkerActions))
	}
	for i, msg := range wrec.msgs {
		if msg.Subject != requestSubject {
			t.Fatalf("worker message %d subject = %s, want %s", i, msg.Subject, requestSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantWorkerActions[i] {
			t.Fatalf("worker message %d action = %s, want %s", i, action, wantWorkerActions[i])
		}
	}

	// Master broadcasts and targeted hints must go to the event subject.
	master := newTestMaster("master-1", "master-1")
	master.eventSubject = eventSubject
	master.requestSubject = requestSubject
	master.AddMember(&cproto.Member{NodeID: "master-1", NodeType: "master", Settings: map[string]string{}})
	mrec := &subjectRecorder{}
	master.publisher = mrec

	master.UpdateSetting("region", "eu")
	master.sendRemove("worker-1")
	unknownBytes, err := master.NodeID2Bytes("unknown-node")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	master.handleMessage(newActionMsg(actionHeartbeat, unknownBytes))

	wantMasterActions := []string{actionUpdate, actionRemove, actionRegisterRequired}
	if len(mrec.msgs) != len(wantMasterActions) {
		t.Fatalf("master published %d messages, want %d", len(mrec.msgs), len(wantMasterActions))
	}
	for i, msg := range mrec.msgs {
		if msg.Subject != eventSubject {
			t.Fatalf("master message %d subject = %s, want %s", i, msg.Subject, eventSubject)
		}
		if action := msg.Header.Get(actionHeader); action != wantMasterActions[i] {
			t.Fatalf("master message %d action = %s, want %s", i, action, wantMasterActions[i])
		}
	}
	if target := mrec.msgs[2].Header.Get(targetHeader); target != "unknown-node" {
		t.Fatalf("register_required target = %s, want unknown-node", target)
	}
}

func TestComponentMaster_WorkerIgnoresBroadcastsBeforeRegister(t *testing.T) {
	m := newTestMaster("worker-1", "master-1")
	m.registered.Store(false)

	addData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionAdd, addData))
	if _, ok := m.GetMember("worker-2"); ok {
		t.Fatal("worker must ignore add broadcasts before registration completes")
	}

	updateData, err := m.member2Bytes(&cproto.Member{NodeID: "worker-2", NodeType: "game", Settings: map[string]string{"state": "new"}})
	if err != nil {
		t.Fatalf("member2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionUpdate, updateData))
	if _, ok := m.GetMember("worker-2"); ok {
		t.Fatal("worker must ignore update broadcasts before registration completes")
	}

	removeData, err := m.NodeID2Bytes("worker-2")
	if err != nil {
		t.Fatalf("NodeID2Bytes failed: %v", err)
	}
	m.handleMessage(newActionMsg(actionRemove, removeData))
	if _, ok := m.GetMember("worker-2"); ok {
		t.Fatal("worker must ignore remove broadcasts before registration completes")
	}

	requiredMsg := newActionMsg(actionRegisterRequired, nil)
	requiredMsg.Header.Set(targetHeader, "worker-1")
	m.handleMessage(requiredMsg)
	if m.registered.Load() {
		t.Fatal("register_required must not mark worker registered")
	}
}
