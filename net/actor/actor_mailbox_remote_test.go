package cherryActor

import (
	"testing"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cproto "github.com/cherry-game/cherry/net/proto"
	cserializer "github.com/cherry-game/cherry/net/serializer"
)

type replyTestHandler struct {
	Base
	called chan struct{}
}

func (p *replyTestHandler) OnInit() {
	p.Remote().Register("fn", p.fn)
}

func (p *replyTestHandler) fn(_ *cproto.Response) int32 {
	close(p.called)
	return ccode.OK
}

// A same-node CallWait whose args fail to decode must receive the error through
// ChanResult immediately instead of waiting for the full call timeout.
func TestCallWaitSameNodeEncodeArgsFailsFast(t *testing.T) {
	system := NewSystem(WithCallTimeout(5 * time.Second))
	system.Start(&callWaitTestApp{serializer: cserializer.NewProtobuf()})
	defer system.Stop()

	handler := &replyTestHandler{called: make(chan struct{})}
	if _, errCode := system.CreateActor("receiver", handler); ccode.IsFail(errCode) {
		t.Fatalf("create receiver: errCode = %d", errCode)
	}

	deadline := time.Now().Add(5 * time.Second)
	for handler.State() != WorkerState {
		if time.Now().After(deadline) {
			t.Fatal("receiver is not in WorkerState")
		}
		time.Sleep(time.Millisecond)
	}

	// Invalid protobuf bytes force encodeArgs to fail.
	start := time.Now()
	code := system.CallWait("callwait_test.driver", "callwait_test.receiver", "fn", []byte{0xff, 0xff, 0xff}, nil)
	elapsed := time.Since(start)

	if code != ccode.RPCRemoteExecuteError {
		t.Fatalf("code = %d, want %d (ActorCallTimeout = %d)", code, ccode.RPCRemoteExecuteError, ccode.ActorCallTimeout)
	}
	if elapsed >= time.Second {
		t.Fatalf("CallWait should fail fast, took %v (timeout = %v)", elapsed, system.callTimeout)
	}

	select {
	case <-handler.called:
		t.Fatal("handler must not run when arg decoding fails")
	default:
	}
}
