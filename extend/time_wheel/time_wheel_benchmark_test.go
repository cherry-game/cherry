package cherryTimeWheel

import (
	"runtime"
	"testing"
	"time"
)

// bucketNum mirrors Go map's B computation (load factor 6.5 = 13/2) and returns the bucket count.
func bucketNum(hint int) uint64 {
	if hint <= 8 {
		return 1
	}
	// loadFactorNum=13, loadFactorDen=2: hint <= (bucketShift(B)*13)/2
	b := uint64(1) // 2^B
	for uint64(hint) > (b*13)/2 {
		b <<= 1
	}
	return b
}

// TestWithTimerHint_MapPrealloc measures nodeMap pre-allocation memory for different hints.
// Mirrors the master node's WithTimerHint(1<<21) scenario.
func TestWithTimerHint_MapPrealloc(t *testing.T) {
	for _, hint := range []int{0, 1 << 10, 1 << 16, 1 << 20, 1 << 21} {
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)

		tw := NewTimeWheelWithHint(10*time.Millisecond, hint)
		_ = tw

		var after runtime.MemStats
		runtime.ReadMemStats(&after) // read immediately without GC

		delta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		t.Logf("hint=%-8d nodeMap HeapAlloc delta=%d KB (~%d MB), Buckets=%d",
			hint, delta>>10, delta>>20, bucketNum(hint))
	}
}

// TestRecurringTimer_MemStable simulates timer_actor load:
// 1000 recurring timers (50ms-1049ms delays) running for a long time while
// sampling HeapAlloc and ActiveCount. A node-level leak would show as a
// steadily growing ActiveCount and a linearly climbing HeapAlloc.
func TestRecurringTimer_MemStable(t *testing.T) {
	if testing.Short() {
		t.Skip("skip long-run mem probe in -short mode")
	}

	tw := NewTimeWheelWithHint(10*time.Millisecond, 1<<21)
	tw.Start()
	defer tw.Stop()

	for i := range 1000 {
		delay := time.Duration(50+i%1000) * time.Millisecond
		tw.AddTimer(delay, func() {}, false)
	}

	samples := 6
	interval := 30 * time.Second
	var prev runtime.MemStats

	for i := range samples {
		time.Sleep(interval)
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)

		t.Logf("elapsed=%dm active=%d HeapAlloc=%dMB Sys=%dMB",
			(i+1)*int(interval/time.Minute), tw.ActiveCount(),
			m.HeapAlloc>>20, m.Sys>>20)

		if i > 0 {
			d := int64(m.HeapAlloc) - int64(prev.HeapAlloc)
			if d > 0 {
				t.Logf("  -> HeapAlloc grew +%d KB in %v", d>>10, interval)
			}
		}
		if got := tw.ActiveCount(); got != 1000 {
			t.Fatalf("ActiveCount = %d, want 1000 (leak!)", got)
		}
		prev = m
	}
}

// TestOnceTimer_MemReleased verifies memory is released after a large batch of
// one-shot timers has fired:
// ActiveCount drops to zero (no leftover nodeMap entries); after the handles
// are released, GC should reclaim the empty nodes and HeapAlloc should not grow.
// Regression: reset used to keep the list pointers, so a completed node still
// held by a handle kept its whole batch alive via stale next/prev pointers.
func TestOnceTimer_MemReleased(t *testing.T) {
	if testing.Short() {
		t.Skip("skip long-run mem probe in -short mode")
	}

	tw := NewTimeWheelWithHint(10*time.Millisecond, 1<<21)
	tw.Start()
	defer tw.Stop()

	const n = 20000
	handles := make([]*Timer, 0, n)
	for i := range n {
		delay := time.Duration(50+i%1000) * time.Millisecond
		handles = append(handles, tw.AddTimer(delay, func() {}, true))
	}

	// Wait until every timer has fired (firing resets the node and decrements
	// ActiveCount; there is no need to wait for removeCmd).
	deadline := time.Now().Add(60 * time.Second)
	for tw.ActiveCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("ActiveCount = %d after expiry, want 0", tw.ActiveCount())
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Baseline while the handles still hold the empty nodes.
	runtime.GC()
	var held runtime.MemStats
	runtime.ReadMemStats(&held)

	// Release the handles so the empty nodes lose their references, then GC again.
	for i := range handles {
		handles[i] = nil
	}
	runtime.GC()
	var released runtime.MemStats
	runtime.ReadMemStats(&released)

	t.Logf("HeapAlloc: held=%dKB released=%dKB delta=%dKB",
		held.HeapAlloc>>10, released.HeapAlloc>>10,
		int64(released.HeapAlloc-held.HeapAlloc)>>10)

	if released.HeapAlloc > held.HeapAlloc+1<<20 {
		t.Fatalf("HeapAlloc grew after releasing handles: held=%dMB released=%dMB",
			held.HeapAlloc>>20, released.HeapAlloc>>20)
	}
}
