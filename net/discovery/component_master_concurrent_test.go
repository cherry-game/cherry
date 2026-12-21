package cherryDiscovery

import (
	"sync"
	"testing"

	cproto "github.com/cherry-game/cherry/net/proto"
)

// TestComponentMaster_UpdateSettingConcurrentWithSerialize verifies that
// replacing thisMember while serializing the member list is race-free.
func TestComponentMaster_UpdateSettingConcurrentWithSerialize(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")
	self := &cproto.Member{
		NodeID:   "node-1",
		NodeType: "game",
		Settings: make(map[string]string),
	}
	m.AddMember(self)

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			m.UpdateSetting("key", "value")
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_, _ = m.memberList2Bytes()
		}
	}()

	wg.Wait()
}

// TestComponentMaster_UpdateSettingConcurrentWithMemberSerialize verifies that
// replacing the self member while serializing the captured snapshot is race-free.
func TestComponentMaster_UpdateSettingConcurrentWithMemberSerialize(t *testing.T) {
	m := newTestComponentMaster("node-1", "master-1")
	m.AddMember(&cproto.Member{
		NodeID:   "node-1",
		NodeType: "game",
		Settings: make(map[string]string),
	})

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			m.UpdateSetting("key", "value")
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			if member := m.selfMember(); member != nil {
				_, _ = m.member2Bytes(member)
			}
		}
	}()

	wg.Wait()
}

// TestComponentMaster_HeartbeatConcurrentWithMemberList verifies that updating
// a member's heartbeat timestamp in lastAtMap while serializing the member list
// is race-free.
func TestComponentMaster_HeartbeatConcurrentWithMemberList(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	m.AddMember(&cproto.Member{NodeID: "client-1", HeartbeatTimeout: 3000})

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			asServer(t, m).updateNodeLastAt("client-1")
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_, _ = m.memberList2Bytes()
		}
	}()

	wg.Wait()
}
