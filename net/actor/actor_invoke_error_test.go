package cherryActor

import (
	"errors"
	"testing"

	cerror "github.com/cherry-game/cherry/error"
)

func TestInvokePanicErrorKind(t *testing.T) {
	err := cerror.NewActorInvokePanicError("boom")

	var panicErr *cerror.ActorInvokePanicError
	if !errors.As(err, &panicErr) {
		t.Fatalf("errors.As(*ActorInvokePanicError) = false, err = %v", err)
	}

	if panicErr.Value != "boom" {
		t.Fatalf("panic value = %v, want boom", panicErr.Value)
	}
}

func TestInvokeFuncNotFoundErrorKind(t *testing.T) {
	err := cerror.ActorInvokeFuncNotFound

	if !errors.Is(err, cerror.ActorInvokeFuncNotFound) {
		t.Fatalf("errors.Is(ActorInvokeFuncNotFound) = false, err = %v", err)
	}
}

func TestInvokeEncodeArgsErrorKind(t *testing.T) {
	cause := errors.New("decode failed")
	err := cerror.NewActorInvokeEncodeArgsError("doSomething", cause)

	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(cause) = false, err = %v", err)
	}

	var encodeErr *cerror.ActorInvokeEncodeArgsError
	if !errors.As(err, &encodeErr) {
		t.Fatalf("errors.As(*ActorInvokeEncodeArgsError) = false, err = %v", err)
	}

	if encodeErr.FuncName != "doSomething" || encodeErr.Err != cause {
		t.Fatalf("encode err = %+v", encodeErr)
	}
}

func TestInvokeAppNilErrorKind(t *testing.T) {
	err := cerror.NewActorInvokeAppNilError("actor-1", "fn")

	var appErr *cerror.ActorInvokeAppNilError
	if !errors.As(err, &appErr) {
		t.Fatalf("errors.As(*ActorInvokeAppNilError) = false, err = %v", err)
	}
	if appErr.ActorID != "actor-1" || appErr.FuncName != "fn" {
		t.Fatalf("unexpected error fields: %+v", appErr)
	}
}
