package cherryActor

import (
	"sync/atomic"
	"testing"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
	cserializer "github.com/cherry-game/cherry/net/serializer"
)

// Regression: same-node CallWait must use the locally saved reply channel
// instead of re-reading Message.ChanResult on every select.
//
// Historical background (pooling + refcount era): the receiver cleared
// ChanResult and returned the message to the pool after handling it. If the
// caller re-read that field it could select on a nil channel and time out, or
// even pick up another request's channel. Message is GC-managed now, but the
// rule "caller uses the local chanResult" still holds.
//
// Two assertions:
//  1. 20000 same-node CallWait calls all return OK, no timeouts;
//  2. must be run with `go test -race` to ensure there is no data race.
func TestCallWaitLocalSameNodeNoRace(t *testing.T) {
	const iters = 20000

	system := NewSystem()
	system.Start(&callWaitTestApp{})
	defer system.Stop()

	receiver := &callWaitTestReceiver{}
	sender := &callWaitTestSender{iters: iters, done: make(chan struct{})}

	if _, errCode := system.CreateActor("receiver", receiver); ccode.IsFail(errCode) {
		t.Fatalf("create receiver: errCode = %d", errCode)
	}
	if _, errCode := system.CreateActor("sender", sender); ccode.IsFail(errCode) {
		t.Fatalf("create sender: errCode = %d", errCode)
	}

	waitWorker := func(name string, state func() State) {
		for i := 0; i < 5000; i++ {
			if state() == WorkerState {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("actor %s is not in WorkerState", name)
	}
	waitWorker("receiver", receiver.State)
	waitWorker("sender", sender.State)

	system.Call("callwait_test.driver", "callwait_test.sender", "run", nil)

	// After the fix this test takes tens of milliseconds. With a race each
	// failure waits a full callTimeout(3s), so leave enough headroom to get
	// the exact failure reason.
	timeout := time.After(60 * time.Second)
	select {
	case <-sender.done:
	case <-timeout:
		t.Fatalf("CallWait did not finish in time (completed receiver calls: %d)", receiver.count.Load())
	}

	if failed := sender.failed.Load(); failed != 0 {
		t.Fatalf("CallWait failed %d/%d times, last code = %d (ActorCallTimeout = %d); "+
			"receiver completed %d calls, so the replies were produced but read from a recycled Message",
			failed, iters, sender.lastCode.Load(), ccode.ActorCallTimeout, receiver.count.Load())
	}
	if got := receiver.count.Load(); got != iters {
		t.Fatalf("receiver completed %d calls, want %d", got, iters)
	}
}

// TestCallWaitSameNodeUnknownFuncFailsFast verifies that a missing remote
// handler fails the caller immediately instead of letting it wait for the
// full call timeout.
func TestCallWaitSameNodeUnknownFuncFailsFast(t *testing.T) {
	system := NewSystem()
	system.Start(&callWaitTestApp{})
	defer system.Stop()

	receiver := &callWaitTestReceiver{}
	if _, errCode := system.CreateActor("receiver", receiver); ccode.IsFail(errCode) {
		t.Fatalf("create receiver: errCode = %d", errCode)
	}

	for i := 0; i < 5000; i++ {
		if receiver.State() == WorkerState {
			break
		}
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	code := system.CallWait("callwait_test.driver", "callwait_test.receiver", "no_such_func", nil, nil)
	if code != ccode.RPCRemoteExecuteError {
		t.Fatalf("code = %d, want %d (ActorCallTimeout = %d)", code, ccode.RPCRemoteExecuteError, ccode.ActorCallTimeout)
	}

	if elapsed := time.Since(start); elapsed >= system.callTimeout {
		t.Fatalf("CallWait should fail fast, took %v (timeout = %v)", elapsed, system.callTimeout)
	}
}

// TestCallWaitChildToParentRejected verifies a child Actor cannot synchronously
// call its parent: that would leave both sides waiting on each other until the
// call timeout, so it is rejected immediately.
func TestCallWaitChildToParentRejected(t *testing.T) {
	system := NewSystem()
	system.Start(&callWaitTestApp{})
	defer system.Stop()

	start := time.Now()
	code := system.CallWait("callwait_test.parent.c1", "callwait_test.parent", "ping", nil, nil)
	if code != ccode.ActorChildCallParent {
		t.Fatalf("code = %d, want %d", code, ccode.ActorChildCallParent)
	}

	if elapsed := time.Since(start); elapsed >= system.callTimeout {
		t.Fatalf("child->parent call should be rejected immediately, took %v", elapsed)
	}
}

// TestCallWaitEmptyReplyData verifies a status-only reply (no payload) succeeds
// and leaves the caller's reply object untouched. JSON is used because it
// rejects empty input, which previously turned this case into an error.
func TestCallWaitEmptyReplyData(t *testing.T) {
	system := NewSystem()
	system.Start(&callWaitTestApp{serializer: cserializer.NewJSON()})
	defer system.Stop()

	receiver := &callWaitTestReceiver{}
	if _, errCode := system.CreateActor("receiver", receiver); ccode.IsFail(errCode) {
		t.Fatalf("create receiver: errCode = %d", errCode)
	}

	for i := 0; i < 5000; i++ {
		if receiver.State() == WorkerState {
			break
		}
		time.Sleep(time.Millisecond)
	}

	var reply struct{ Value int32 }
	code := system.CallWait("callwait_test.driver", "callwait_test.receiver", "ping", nil, &reply)
	if code != ccode.OK {
		t.Fatalf("code = %d, want %d", code, ccode.OK)
	}
	if reply.Value != 0 {
		t.Fatalf("reply should stay untouched, got %+v", reply)
	}
}

// TestCallWaitSameNodeTimeout verifies the CallWait timer fires and returns
// ActorCallTimeout when the handler does not reply in time.
func TestCallWaitSameNodeTimeout(t *testing.T) {
	system := NewSystem()
	system.callTimeout = 20 * time.Millisecond
	system.Start(&callWaitTestApp{})
	defer system.Stop()

	receiver := &callWaitTestSlowReceiver{}
	if _, errCode := system.CreateActor("receiver", receiver); ccode.IsFail(errCode) {
		t.Fatalf("create receiver: errCode = %d", errCode)
	}

	for i := 0; i < 5000; i++ {
		if receiver.State() == WorkerState {
			break
		}
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	code := system.CallWait("callwait_test.driver", "callwait_test.receiver", "slow", nil, nil)
	if code != ccode.ActorCallTimeout {
		t.Fatalf("code = %d, want %d", code, ccode.ActorCallTimeout)
	}

	elapsed := time.Since(start)
	if elapsed < system.callTimeout || elapsed >= time.Second {
		t.Fatalf("CallWait timeout took %v, want around %v", elapsed, system.callTimeout)
	}
}

type callWaitTestSlowReceiver struct {
	Base
}

func (p *callWaitTestSlowReceiver) OnInit() {
	p.Remote().Register("slow", p.slow)
}

func (p *callWaitTestSlowReceiver) slow() int32 {
	time.Sleep(100 * time.Millisecond)
	return ccode.OK
}

type callWaitTestApp struct {
	cfacade.IApplication
	serializer cfacade.ISerializer
}

func (*callWaitTestApp) NodeID() string { return "callwait_test" }

func (p *callWaitTestApp) Serializer() cfacade.ISerializer {
	return p.serializer
}

type callWaitTestReceiver struct {
	Base
	count atomic.Int64
}

func (p *callWaitTestReceiver) OnInit() {
	p.Remote().Register("ping", p.ping)
}

func (p *callWaitTestReceiver) ping() int32 {
	p.count.Add(1)
	return ccode.OK
}

type callWaitTestSender struct {
	Base
	iters    int
	failed   atomic.Int64
	lastCode atomic.Int32
	done     chan struct{}
}

func (p *callWaitTestSender) OnInit() {
	p.Remote().Register("run", p.run)
}

func (p *callWaitTestSender) run() {
	defer close(p.done)
	for i := 0; i < p.iters; i++ {
		if code := p.CallWait("callwait_test.receiver", "ping", nil, nil); code != ccode.OK {
			p.failed.Add(1)
			p.lastCode.Store(code)
		}
	}
}
