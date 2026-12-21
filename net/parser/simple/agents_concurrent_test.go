package simple

import (
	"fmt"
	"sync"
	"testing"

	cfacade "github.com/cherry-game/cherry/facade"
)

// A stale Unbind must never delete a uid mapping that a concurrent Bind has
// already installed for a newer sid.
func TestUnbindAndBindConcurrentSameUID(t *testing.T) {
	for i := 0; i < 200; i++ {
		uid := cfacade.UID(100000 + i)
		oldSID := cfacade.SID(fmt.Sprintf("race-old-%d", i))
		newSID := cfacade.SID(fmt.Sprintf("race-new-%d", i))

		BindSID(newTestAgent(string(oldSID)))
		BindSID(newTestAgent(string(newSID)))
		if _, err := Bind(oldSID, uid); err != nil {
			t.Fatalf("initial bind failed: %v", err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			Unbind(oldSID)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _ = Bind(newSID, uid)
		}()

		close(start)
		wg.Wait()

		got, found := GetAgentWithUID(uid)
		if !found || got.SID() != newSID {
			gotSID := cfacade.SID("")
			if found {
				gotSID = got.SID()
			}
			t.Fatalf("round %d: uid mapping lost after concurrent unbind/bind, found=%v sid=%s", i, found, gotSID)
		}
		Unbind(newSID)
	}
}

// Two concurrent Bind calls for the same uid must serialize: exactly one sees
// the previous owner and the uid ends up bound to the later sid.
func TestBindConcurrentDuplicateLogin(t *testing.T) {
	for i := 0; i < 200; i++ {
		uid := cfacade.UID(200000 + i)
		sidA := cfacade.SID(fmt.Sprintf("dup-a-%d", i))
		sidB := cfacade.SID(fmt.Sprintf("dup-b-%d", i))
		BindSID(newTestAgent(string(sidA)))
		BindSID(newTestAgent(string(sidB)))

		var results [2]*Agent
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			results[0], _ = Bind(sidA, uid)
		}()
		go func() {
			defer wg.Done()
			<-start
			results[1], _ = Bind(sidB, uid)
		}()

		close(start)
		wg.Wait()

		if (results[0] == nil) == (results[1] == nil) {
			t.Fatalf("round %d: expected exactly one bind to observe the previous owner, got %v / %v",
				i, results[0], results[1])
		}

		// The bind that observed an old agent is the later one and owns the uid.
		winner := sidB
		if results[0] != nil {
			winner = sidA
		}

		got, found := GetAgentWithUID(uid)
		if !found || got.SID() != winner {
			gotSID := cfacade.SID("")
			if found {
				gotSID = got.SID()
			}
			t.Fatalf("round %d: uid owner = %s (found=%v), want %s", i, gotSID, found, winner)
		}
		Unbind(sidA)
		Unbind(sidB)
	}
}
