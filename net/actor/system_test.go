package cherryActor

import (
	"fmt"
	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
	cproto "github.com/cherry-game/cherry/net/proto"
	cserializer "github.com/cherry-game/cherry/net/serializer"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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

// clusterNilTestApp provides a fixed node ID and a nil Cluster, mimicking
// standalone mode where no cluster component is registered.
type clusterNilTestApp struct {
	cfacade.IApplication
}

func (*clusterNilTestApp) NodeID() string            { return "node1" }
func (*clusterNilTestApp) Cluster() cfacade.ICluster { return nil }

// Cross-node Call must fail with ActorPublishRemoteError instead of panicking
// when Cluster is nil.
func TestCallCrossNodeNilCluster(t *testing.T) {
	system := NewSystem()
	system.SetApp(&clusterNilTestApp{})

	if code := system.Call("node1.actorA", "node2.actorB", "fn", nil); code != ccode.ActorPublishRemoteError {
		t.Fatalf("Call code = %d, want %d", code, ccode.ActorPublishRemoteError)
	}
}

// Cross-node CallWait must fail with RPCRemoteExecuteError instead of panicking
// when Cluster is nil.
func TestCallWaitCrossNodeNilCluster(t *testing.T) {
	system := NewSystem()
	system.SetApp(&clusterNilTestApp{})

	if code := system.CallWait("node1.actorA", "node2.actorB", "fn", nil, nil); code != ccode.RPCRemoteExecuteError {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.RPCRemoteExecuteError)
	}
}

// CallType must fail with ActorPublishRemoteError instead of panicking when
// Cluster is nil.
func TestCallTypeNilCluster(t *testing.T) {
	system := NewSystem()
	system.SetApp(&clusterNilTestApp{})

	if code := system.CallType("game", "actorB", "fn", nil); code != ccode.ActorPublishRemoteError {
		t.Fatalf("CallType code = %d, want %d", code, ccode.ActorPublishRemoteError)
	}
}

var invalidTargetPaths = []string{"", "invalid", "a.b.c.d"}

// System.PostLocal/PostRemote must reject messages with an invalid TargetPath
// before resolving the Actor, returning false without panicking.
func TestPostInvalidTargetRejected(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	for _, target := range invalidTargetPaths {
		localMsg := cfacade.GetMessage()
		localMsg.Source = "callwait_test.driver"
		localMsg.Target = target
		localMsg.FuncName = "ping"
		if code := s.PostLocal(localMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("PostLocal with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "ping"
		if code := s.PostRemote(remoteMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("PostRemote with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}
	}
}

type invalidTargetTestHandler struct {
	Base
	ready     chan struct{}
	gotLocal  chan struct{}
	gotRemote chan struct{}
}

func (*invalidTargetTestHandler) AliasID() string { return "invalid_target_test" }

func (p *invalidTargetTestHandler) OnInit() {
	p.Local().Register("local_ping", p.localPing)
	p.Remote().Register("remote_ping", p.remotePing)
	close(p.ready)
}

func (p *invalidTargetTestHandler) localPing(_ *cproto.Session, _ *string) {
	close(p.gotLocal)
}

func (p *invalidTargetTestHandler) remotePing() {
	close(p.gotRemote)
}

// Actor.PostLocal/PostRemote must reject invalid TargetPath messages before
// pushing them into a mailbox, so the Actor loop never panics on a nil
// TargetPath and keeps processing valid messages afterwards.
func TestActorPostInvalidTargetRejectedLoopSurvives(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{serializer: cserializer.NewJSON()})
	defer s.Stop()

	handler := &invalidTargetTestHandler{
		ready:     make(chan struct{}),
		gotLocal:  make(chan struct{}),
		gotRemote: make(chan struct{}),
	}

	ia, errCode := s.CreateActor("invalid_target_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}
	actor := ia.(*Actor)

	waitClosed(t, handler.ready, "actor OnInit")

	for _, target := range invalidTargetPaths {
		localMsg := cfacade.GetMessage()
		localMsg.Source = "callwait_test.driver"
		localMsg.Target = target
		localMsg.FuncName = "local_ping"
		localMsg.Args = []byte(`""`)
		localMsg.Session = &cproto.Session{}
		if code := actor.PostLocal(localMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("Actor.PostLocal with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}

		remoteMsg := cfacade.GetMessage()
		remoteMsg.Source = "callwait_test.driver"
		remoteMsg.Target = target
		remoteMsg.FuncName = "remote_ping"
		if code := actor.PostRemote(remoteMsg); code != ccode.ActorPathIsNil {
			t.Fatalf("Actor.PostRemote with invalid target %q code = %d, want %d", target, code, ccode.ActorPathIsNil)
		}
	}

	// The Actor loop must still be alive and process valid messages.
	validLocal := cfacade.GetMessage()
	validLocal.Source = "callwait_test.driver"
	validLocal.Target = "callwait_test.invalid_target_test"
	validLocal.FuncName = "local_ping"
	validLocal.Args = []byte(`""`)
	validLocal.Session = &cproto.Session{}
	if code := actor.PostLocal(validLocal); ccode.IsFail(code) {
		t.Fatalf("Actor.PostLocal with valid target code = %d, want OK", code)
	}

	validRemote := cfacade.GetMessage()
	validRemote.Source = "callwait_test.driver"
	validRemote.Target = "callwait_test.invalid_target_test"
	validRemote.FuncName = "remote_ping"
	if code := actor.PostRemote(validRemote); ccode.IsFail(code) {
		t.Fatalf("Actor.PostRemote with valid target code = %d, want OK", code)
	}

	waitClosed(t, handler.gotLocal, "local handler")
	waitClosed(t, handler.gotRemote, "remote handler")
}

func newPostTestSystem(t *testing.T) *System {
	t.Helper()

	s := NewSystem()
	s.Start(&callWaitTestApp{})

	return s
}

func TestPostLocalUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.missing"
	m.FuncName = "ping"

	if code := s.PostLocal(m); code != ccode.ActorNotFound {
		t.Fatalf("PostLocal code = %d, want %d", code, ccode.ActorNotFound)
	}
}

func TestPostRemoteUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	m := cfacade.GetMessage()
	m.Source = "callwait_test.driver"
	m.Target = "callwait_test.missing"
	m.FuncName = "ping"

	if code := s.PostRemote(m); code != ccode.ActorNotFound {
		t.Fatalf("PostRemote code = %d, want %d", code, ccode.ActorNotFound)
	}
}

// initPostTestHandler blocks in OnInit so the Actor stays in InitState until
// the test releases it, then registers local/remote handlers.
type initPostTestHandler struct {
	Base
	started     chan struct{}
	release     chan struct{}
	gotLocal    chan struct{}
	gotRemote   chan struct{}
	gotCall     chan struct{}
	gotCallWait chan struct{}
}

func (*initPostTestHandler) AliasID() string { return "init_post_test" }

func (p *initPostTestHandler) OnInit() {
	close(p.started)
	<-p.release

	p.Local().Register("local_ping", p.localPing)
	p.Remote().Register("remote_ping", p.remotePing)
	p.Remote().Register("call_ping", p.callPing)
	p.Remote().Register("callwait_ping", p.callWaitPing)
}

func (p *initPostTestHandler) localPing(_ *cproto.Session, _ *string) { close(p.gotLocal) }
func (p *initPostTestHandler) remotePing()                            { close(p.gotRemote) }
func (p *initPostTestHandler) callPing()                              { close(p.gotCall) }
func (p *initPostTestHandler) callWaitPing() int32 {
	close(p.gotCallWait)
	return ccode.OK
}

func newInitPostTestHandler() *initPostTestHandler {
	return &initPostTestHandler{
		started:     make(chan struct{}),
		release:     make(chan struct{}),
		gotLocal:    make(chan struct{}),
		gotRemote:   make(chan struct{}),
		gotCall:     make(chan struct{}),
		gotCallWait: make(chan struct{}),
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A message posted to an Actor still in InitState must be accepted and queued,
// then handled after OnInit returns.
func TestPostToInitStateActorQueuedAndProcessed(t *testing.T) {
	s := NewSystem()
	s.Start(&callWaitTestApp{serializer: cserializer.NewJSON()})

	handler := newInitPostTestHandler()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(handler.release) }) }
	defer func() {
		release()
		s.Stop()
	}()

	ia, errCode := s.CreateActor("init_post_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}

	<-handler.started // OnInit is blocked, so the actor is still InitState.
	if state := ia.(*Actor).State(); state != InitState {
		t.Fatalf("state = %d, want InitState", state)
	}

	localMsg := cfacade.GetMessage()
	localMsg.Source = "callwait_test.driver"
	localMsg.Target = "callwait_test.init_post_test"
	localMsg.FuncName = "local_ping"
	localMsg.Args = []byte(`""`)
	localMsg.Session = &cproto.Session{}
	if code := s.PostLocal(localMsg); ccode.IsFail(code) {
		t.Fatalf("PostLocal to an InitState actor code = %d, want OK", code)
	}

	remoteMsg := cfacade.GetMessage()
	remoteMsg.Source = "callwait_test.driver"
	remoteMsg.Target = "callwait_test.init_post_test"
	remoteMsg.FuncName = "remote_ping"
	if code := s.PostRemote(remoteMsg); ccode.IsFail(code) {
		t.Fatalf("PostRemote to an InitState actor code = %d, want OK", code)
	}

	select {
	case <-handler.gotLocal:
		t.Fatal("local message must not reach the handler before OnInit completes")
	default:
	}
	select {
	case <-handler.gotRemote:
		t.Fatal("remote message must not reach the handler before OnInit completes")
	default:
	}

	release()

	waitClosed(t, handler.gotLocal, "local handler")
	waitClosed(t, handler.gotRemote, "remote handler")
}

// System.Call and System.CallWait must reach an Actor still in InitState; the
// reply arrives once OnInit completes.
func TestCallAndCallWaitToInitStateActor(t *testing.T) {
	s := newPostTestSystem(t)

	handler := newInitPostTestHandler()
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(handler.release) }) }
	defer func() {
		release()
		s.Stop()
	}()

	ia, errCode := s.CreateActor("init_call_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}
	actor := ia.(*Actor)

	<-handler.started
	if actor.State() != InitState {
		t.Fatalf("state = %d, want InitState", actor.State())
	}

	if code := s.Call("callwait_test.driver", "callwait_test.init_call_test", "call_ping", nil); code != ccode.OK {
		t.Fatalf("Call code = %d, want %d", code, ccode.OK)
	}

	resultCh := make(chan int32, 1)
	go func() {
		resultCh <- s.CallWait("callwait_test.driver", "callwait_test.init_call_test", "callwait_ping", nil, nil)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for actor.remoteMail.Count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("queued remote count = %d, want at least 2", actor.remoteMail.Count())
		}
		time.Sleep(time.Millisecond)
	}

	// CallWait must still be waiting because the message loop has not started.
	select {
	case code := <-resultCh:
		t.Fatalf("CallWait returned %d before OnInit completed", code)
	default:
	}

	release()

	waitClosed(t, handler.gotCall, "Call handler")
	waitClosed(t, handler.gotCallWait, "CallWait handler")

	select {
	case code := <-resultCh:
		if code != ccode.OK {
			t.Fatalf("CallWait code = %d, want %d", code, ccode.OK)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CallWait did not reply after OnInit completed")
	}
}

// A StopState Actor must reject messages and fail synchronous calls fast.
func TestPostToStopStateActorRejected(t *testing.T) {
	s := newPostTestSystem(t)

	handler := newInitPostTestHandler()
	defer func() {
		close(handler.release)
		s.Stop()
	}()

	ia, errCode := s.CreateActor("stop_post_test", handler)
	if ccode.IsFail(errCode) {
		t.Fatalf("create actor: errCode = %d", errCode)
	}
	actor := ia.(*Actor)

	<-handler.started
	actor.setState(StopState)

	localMsg := cfacade.GetMessage()
	localMsg.Source = "callwait_test.driver"
	localMsg.Target = "callwait_test.stop_post_test"
	localMsg.FuncName = "local_ping"
	if code := s.PostLocal(localMsg); code != ccode.ActorStopped {
		t.Fatalf("PostLocal code = %d, want %d", code, ccode.ActorStopped)
	}

	remoteMsg := cfacade.GetMessage()
	remoteMsg.Source = "callwait_test.driver"
	remoteMsg.Target = "callwait_test.stop_post_test"
	remoteMsg.FuncName = "remote_ping"
	if code := s.PostRemote(remoteMsg); code != ccode.ActorStopped {
		t.Fatalf("PostRemote code = %d, want %d", code, ccode.ActorStopped)
	}

	start := time.Now()
	if code := s.CallWait("callwait_test.driver", "callwait_test.stop_post_test", "callwait_ping", nil, nil); code != ccode.ActorStopped {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.ActorStopped)
	}
	if elapsed := time.Since(start); elapsed >= s.callTimeout {
		t.Fatalf("CallWait to a StopState actor should fail fast, took %v", elapsed)
	}
}

func TestCallWaitUnknownActor(t *testing.T) {
	s := newPostTestSystem(t)
	defer s.Stop()

	code := s.CallWait("callwait_test.driver", "callwait_test.missing", "ping", nil, nil)
	if code != ccode.ActorNotFound {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.ActorNotFound)
	}
}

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
