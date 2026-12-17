package cherryTimeWheel

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Starting timers after Stop must not block and must not arm the timer.
func TestStartAfterStop(t *testing.T) {
	tw := NewTimeWheel(10 * time.Millisecond)
	tw.Start()
	tw.Stop()

	var fired atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)

		timer := tw.NewTimer(20*time.Millisecond, func() { fired.Add(1) }, true)
		timer.Start()
		if timer.Scheduled() {
			t.Errorf("Scheduled() = true after Stop")
		}
		if timer.IsRunning() {
			t.Errorf("IsRunning() = true after Stop")
		}

		added := tw.AddTimer(20*time.Millisecond, func() { fired.Add(1) }, false)
		if added == nil || added.Scheduled() {
			t.Errorf("AddTimer after Stop should return an unscheduled timer")
		}

		// Recurring timer with SetNext must also be inert after Stop.
		nextTimer := tw.NewTimer(20*time.Millisecond, func() { fired.Add(1) }, false)
		nextTimer.SetNext(func() time.Duration { return time.Second })
		nextTimer.Start()
		if nextTimer.Scheduled() {
			t.Errorf("SetNext timer Scheduled() = true after Stop")
		}

		if st := tw.AddScheduleTimer(&EverySchedule{Interval: 20 * time.Millisecond}, func() { fired.Add(1) }); st != nil {
			t.Errorf("AddScheduleTimer after Stop = %v, want nil", st)
		}

		tw.RemoveTimer(timer.ID())
		tw.RemoveTimer(0)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timer submission after Stop blocked")
	}

	time.Sleep(100 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatalf("callback fired %d times after Stop", fired.Load())
	}
}

// Concurrent submits racing with Stop must return without blocking or panicking.
func TestConcurrentSubmitAndStop(t *testing.T) {
	tw := NewTimeWheel(5 * time.Millisecond)
	tw.Start()

	var wg sync.WaitGroup
	stopDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		tw.Stop()
		close(stopDone)
	}()

	const workers = 16
	const iters = 300
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				timer := tw.AddTimer(time.Hour, func() {}, false)
				if timer != nil && timer.ID()%2 == 0 {
					timer.Stop()
				}
				tw.RemoveTimer(timer.ID())

				tm := tw.NewTimer(50*time.Millisecond, func() {}, true)
				tm.Start()
				tm.Stop()
			}
		}()
	}

	finished := make(chan struct{})
	go func() {
		wg.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent submit and Stop blocked")
	}

	// Wheel must be terminal after Stop.
	select {
	case <-stopDone:
	default:
		t.Fatal("Stop did not complete")
	}
	tm := tw.NewTimer(time.Millisecond, func() {}, true)
	tm.Start()
	if tm.Scheduled() {
		t.Fatal("scheduled after Stop")
	}
}
