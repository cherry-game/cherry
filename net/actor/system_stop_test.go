package cherryActor

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	cerror "github.com/cherry-game/cherry/error"
)

type stopTestHandler struct {
	Base
}

func (*stopTestHandler) AliasID() string { return "stop_test" }

func TestCreateActorAfterStopFails(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{})
	s.Stop()

	if _, err := s.CreateActor("late_actor", &stopTestHandler{}); !errors.Is(err, cerror.ActorSystemStopped) {
		t.Fatalf("CreateActor after Stop err = %v, want ActorSystemStopped", err)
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
				_, err := s.CreateActor(id, &stopTestHandler{})
				if err != nil && !errors.Is(err, cerror.ActorSystemStopped) {
					t.Errorf("CreateActor(%s) err = %v", id, err)
				}
			}
		}(w)
	}

	time.Sleep(time.Millisecond)
	s.Stop()
	wg.Wait()
	s.Stop()
}
