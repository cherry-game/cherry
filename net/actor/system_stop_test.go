package cherryActor

import (
	"fmt"
	"sync"
	"testing"
	"time"

	ccode "github.com/cherry-game/cherry/code"
)

type stopTestHandler struct {
	Base
}

func (*stopTestHandler) AliasID() string { return "stop_test" }

func TestCreateActorAfterStopFails(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	s.Stop()

	if _, errCode := s.CreateActor("late_actor", &stopTestHandler{}); errCode != ccode.ActorSystemStopped {
		t.Fatalf("CreateActor after Stop errCode = %d, want %d", errCode, ccode.ActorSystemStopped)
	}
}

func TestCreateActorConcurrentWithStop(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})

	const (
		workers   = 16
		perWorker = 50
	)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				id := fmt.Sprintf("stop_race_%d_%d", w, i)
				_, errCode := s.CreateActor(id, &stopTestHandler{})
				if ccode.IsFail(errCode) && errCode != ccode.ActorSystemStopped {
					t.Errorf("CreateActor(%s) errCode = %d", id, errCode)
				}
			}
		}(w)
	}

	time.Sleep(time.Millisecond)
	s.Stop()
	wg.Wait()
	s.Stop()
}
