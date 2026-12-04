package cherryActor

import (
	"errors"
	"testing"

	cerror "github.com/cherry-game/cherry/error"
)

func TestInvokePanicErrorKind(t *testing.T) {
	err := invokePanicError("boom")

	var panicErr *cerror.ActorInvokePanicError
	if !errors.As(err, &panicErr) {
		t.Fatalf("errors.As(*ActorInvokePanicError) = false, err = %v", err)
	}

	if panicErr.Value != "boom" {
		t.Fatalf("panic value = %v, want boom", panicErr.Value)
	}
}

func TestInvokeFuncNotFoundErrorKind(t *testing.T) {
	err := &cerror.ActorInvokeFuncNotFoundError{FuncName: "missing"}

	var notFound *cerror.ActorInvokeFuncNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("errors.As(*ActorInvokeFuncNotFoundError) = false, err = %v", err)
	}

	if notFound.FuncName != "missing" {
		t.Fatalf("func name = %s, want missing", notFound.FuncName)
	}
}

func TestInvokeEncodeArgsErrorKind(t *testing.T) {
	cause := errors.New("decode failed")
	err := &cerror.ActorInvokeEncodeArgsError{FuncName: "doSomething", Err: cause}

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
	err := cerror.ActorInvokeAppNil

	if !errors.Is(err, cerror.ActorInvokeAppNil) {
		t.Fatalf("errors.Is(ActorInvokeAppNil) = false, err = %v", err)
	}
}
