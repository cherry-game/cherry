package cherryDiscovery

import (
	"sync"
	"testing"

	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
)

// TestComponentDefault_GetMember_ReturnsStoredMember verifies the lock-free
// read contract: GetMember returns the stored immutable member without copying.
func TestComponentDefault_GetMember_ReturnsStoredMember(t *testing.T) {
	d := &ComponentDefault{}
	stored := &cproto.Member{
		NodeID:   "node-1",
		NodeType: "game",
		Settings: map[string]string{"key": "value"},
	}
	d.AddMember(stored)

	member, ok := d.GetMember("node-1")
	if !ok {
		t.Fatal("member not found")
	}
	if member != stored {
		t.Fatal("GetMember should return the stored immutable member without copying")
	}
}

// TestComponentDefault_UpdateMember_ReplacesStored verifies that
// UpdateMember replaces the stored member instead of keeping the old pointer.
func TestComponentDefault_UpdateMember_ReplacesStored(t *testing.T) {
	d := &ComponentDefault{}
	d.AddMember(&cproto.Member{NodeID: "node-1", NodeType: "game", Settings: map[string]string{"state": "old"}})
	if !d.UpdateMember(&cproto.Member{NodeID: "node-1", NodeType: "game", Settings: map[string]string{"state": "new"}}) {
		t.Fatal("existing member should be updated")
	}

	member, ok := d.GetMember("node-1")
	if !ok {
		t.Fatal("member not found")
	}
	if member.GetSettings()["state"] != "new" {
		t.Fatalf("expected replaced state 'new', got '%s'", member.GetSettings()["state"])
	}
}

// TestComponentDefault_ListenerRegistrationConcurrentWithAdd verifies that
// registering listeners concurrently with member broadcasts is race-free.
func TestComponentDefault_ListenerRegistrationConcurrentWithAdd(t *testing.T) {
	d := &ComponentDefault{}

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			d.OnAddMember(func(cfacade.IMember) {})
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			d.AddMember(newTestMember("node-1", "game"))
		}
	}()

	wg.Wait()
}
