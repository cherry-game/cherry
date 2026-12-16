package cherryError

import (
	"fmt"
)

// actor
var (
	ActorPathError            = Error("Actor path is invalid")
	ActorForbiddenToCallSelf  = Error("SendActorID cannot be equal to TargetActorID")
	ActorForbiddenCreateChild = Error("Forbidden create child actor")
	ActorIDIsNil              = Error("ActorID is nil.")
	ActorSystemStopped        = Error("Actor system is stopped")
	ActorCallTargetIsNil      = Error("Call target path is nil")
	ActorCallFuncNameEmpty    = Error("Call funcName is empty")
	ActorInvokeAppNil         = Error("Invoke application is nil")
)

// ActorInvokeFuncNotFoundError reports a missing local/remote handler (or a
// missing event). Match it with errors.As(*ActorInvokeFuncNotFoundError).
type ActorInvokeFuncNotFoundError struct {
	FuncName string // function name, or event name for OnEventInvokeError
}

func (e *ActorInvokeFuncNotFoundError) Error() string {
	return fmt.Sprintf("actor function not found: %s", e.FuncName)
}

// ActorInvokeEncodeArgsError reports a message argument decode failure.
// The underlying decode error is reachable through errors.Is/errors.As.
type ActorInvokeEncodeArgsError struct {
	FuncName string
	Err      error // underlying decode error, may be nil
}

func (e *ActorInvokeEncodeArgsError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("actor invoke args encode failed: func=%s, err=%v", e.FuncName, e.Err)
	}

	return fmt.Sprintf("actor invoke args encode failed: func=%s", e.FuncName)
}

func (e *ActorInvokeEncodeArgsError) Unwrap() error {
	return e.Err
}

// ActorInvokePanicError carries the recovered panic value.
// Match it with errors.As(*ActorInvokePanicError).
type ActorInvokePanicError struct {
	Value any
}

func (e *ActorInvokePanicError) Error() string {
	return fmt.Sprintf("actor invoke panic: %v", e.Value)
}
