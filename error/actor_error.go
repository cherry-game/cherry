package cherryError

import (
	"fmt"
)

// ActorPathError reports an invalid actor path string.
type ActorPathError struct {
	Path string
}

func (e *ActorPathError) Error() string {
	return fmt.Sprintf("Actor path is invalid. [path = %s]", e.Path)
}

// ActorCallTargetIsNilError reports an empty call target path.
type ActorCallTargetIsNilError struct {
	Source string
	Target string
}

func (e *ActorCallTargetIsNilError) Error() string {
	return fmt.Sprintf("Call target path is nil. [source = %s, target = %s]", e.Source, e.Target)
}

// ActorCallFuncNameEmptyError reports an empty call function name.
type ActorCallFuncNameEmptyError struct {
	Source   string
	Target   string
	FuncName string
}

func (e *ActorCallFuncNameEmptyError) Error() string {
	return fmt.Sprintf("Call funcName is empty. [source = %s, target = %s, funcName = %s]", e.Source, e.Target, e.FuncName)
}

// ActorInvokeAppNilError reports that an actor handler was invoked while its
// owning Application is nil.
type ActorInvokeAppNilError struct {
	ActorID  string
	FuncName string
}

func (e *ActorInvokeAppNilError) Error() string {
	return fmt.Sprintf("Invoke application is nil. [actorID = %s, funcName = %s]", e.ActorID, e.FuncName)
}

// ActorInvokeEncodeArgsError reports a message argument decode failure.
// Depending on the failure kind, either Err (serializer decode error,
// reachable through errors.Is/errors.As), Index/Length (argument index out of
// bounds) or Source/Target/ArgsType (Args is not []byte) carries the context.
type ActorInvokeEncodeArgsError struct {
	FuncName string
	Index    int    // out-of-bounds argument index
	Length   int    // number of handler input arguments
	Source   string // message source path (Args type mismatch)
	Target   string // message target path (Args type mismatch)
	ArgsType string // handler input argument types (Args type mismatch)
	Err      error  // underlying decode error, may be nil
}

func (e *ActorInvokeEncodeArgsError) Error() string {
	switch {
	case e.Err != nil:
		return fmt.Sprintf("Actor invoke args encode failed: func=%s, err=%v", e.FuncName, e.Err)
	case e.ArgsType != "":
		return fmt.Sprintf("Actor invoke args is not []byte. [func=%s, source=%s, target=%s, argType=%s]",
			e.FuncName, e.Source, e.Target, e.ArgsType)
	default:
		return fmt.Sprintf("Actor invoke args index out of bounds. [func=%s, index=%d, len=%d]",
			e.FuncName, e.Index, e.Length)
	}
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
	return fmt.Sprintf("Actor invoke panic: %v", e.Value)
}

// NewActorInvokePanicError wraps a recovered panic value in
// ActorInvokePanicError so callers can inspect it with errors.As.
func NewActorInvokePanicError(value any) error {
	return &ActorInvokePanicError{Value: value}
}

// NewActorPathError creates an ActorPathError.
func NewActorPathError(path string) error {
	return &ActorPathError{Path: path}
}

// NewActorCallTargetIsNilError creates an ActorCallTargetIsNilError.
func NewActorCallTargetIsNilError(source, target string) error {
	return &ActorCallTargetIsNilError{Source: source, Target: target}
}

// NewActorCallFuncNameEmptyError creates an ActorCallFuncNameEmptyError.
func NewActorCallFuncNameEmptyError(source, target, funcName string) error {
	return &ActorCallFuncNameEmptyError{Source: source, Target: target, FuncName: funcName}
}

// NewActorInvokeAppNilError creates an ActorInvokeAppNilError.
func NewActorInvokeAppNilError(actorID, funcName string) error {
	return &ActorInvokeAppNilError{ActorID: actorID, FuncName: funcName}
}

// NewActorInvokeEncodeArgsError creates an ActorInvokeEncodeArgsError wrapping
// an underlying decode error (reachable through Unwrap).
func NewActorInvokeEncodeArgsError(funcName string, err error) error {
	return &ActorInvokeEncodeArgsError{FuncName: funcName, Err: err}
}

// NewActorInvokeEncodeArgsIndexError creates an ActorInvokeEncodeArgsError for
// an out-of-bounds argument index.
func NewActorInvokeEncodeArgsIndexError(funcName string, index, length int) error {
	return &ActorInvokeEncodeArgsError{FuncName: funcName, Index: index, Length: length}
}

// NewActorInvokeEncodeArgsTypeError creates an ActorInvokeEncodeArgsError for
// a message Args value that is not []byte.
func NewActorInvokeEncodeArgsTypeError(funcName, source, target string, argsType any) error {
	return &ActorInvokeEncodeArgsError{
		FuncName: funcName,
		Source:   source,
		Target:   target,
		ArgsType: fmt.Sprintf("%v", argsType),
	}
}
