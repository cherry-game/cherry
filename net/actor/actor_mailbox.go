package cherryActor

import (
	"reflect"
	"time"

	cerror "github.com/cherry-game/cherry/error"
	creflect "github.com/cherry-game/cherry/extend/reflect"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
)

type mailbox struct {
	queue                                   // queue
	name      string                        // mailbox name
	funcMap   map[string]*creflect.FuncInfo // registered handlers
	thisActor *Actor                        // owning Actor
}

func newMailbox(name string, actor *Actor) mailbox {
	return mailbox{
		queue:     newQueue(),
		name:      name,
		funcMap:   make(map[string]*creflect.FuncInfo),
		thisActor: actor,
	}
}

func (p *mailbox) Register(funcName string, fn interface{}) {
	if funcName == "" {
		clog.Errorf("[%s] Func name is empty.", fn)
		return
	}

	funcInfo, err := creflect.GetFuncInfo(fn)
	if err != nil {
		clog.Errorf("funcName = %s, err = %v", funcName, err)
		return
	}

	if _, found := p.funcMap[funcName]; found {
		clog.Errorf("funcName = %s, already exists.", funcName)
		return
	}

	p.funcMap[funcName] = &funcInfo
}

func (p *mailbox) Unregister(funcName string) {
	delete(p.funcMap, funcName)
}

func (p *mailbox) GetFuncInfo(funcName string) (*creflect.FuncInfo, bool) {
	funcInfo, found := p.funcMap[funcName]
	return funcInfo, found
}

// warnArrivalTimeout warns when a message reached the Actor later than allowed.
func (p *mailbox) warnArrivalTimeout(m *cfacade.Message) {
	actor := p.thisActor

	arrivalElapsed := actor.lastAt.Load() - m.BuildTime
	if arrivalElapsed > actor.system.arrivalTimeOut {
		clog.Warnf("[%s] message arrived in %dms (limit=%dms) source=%s, target=%s, func=%s",
			p.name,
			arrivalElapsed,
			actor.system.arrivalTimeOut,
			m.Source,
			m.Target,
			m.FuncName,
		)
	}
}

// warnExecutionTimeout warns when handling a message exceeded the execution timeout.
func (p *mailbox) warnExecutionTimeout(m *cfacade.Message) {
	actor := p.thisActor

	executionElapsed := time.Now().UnixMilli() - actor.lastAt.Load()
	if executionElapsed > actor.system.executionTimeout {
		clog.Warnf("[%s] message executed in %dms (limit=%dms) source=%s, target=%s, func=%s",
			p.name,
			executionElapsed,
			actor.system.executionTimeout,
			m.Source,
			m.Target,
			m.FuncName,
		)
	}
}

// invokePanicError wraps a recovered panic so callers can inspect it with
// errors.As(*ActorInvokePanicError).
func invokePanicError(rev any) error {
	return &cerror.ActorInvokePanicError{Value: rev}
}

func (p *mailbox) Pop() *cfacade.Message {
	v := p.queue.Pop()
	if v == nil {
		return nil
	}

	msg, ok := v.(*cfacade.Message)
	if !ok {
		clog.Warnf("Convert to *Message fail. v = %+v", v)
		return nil
	}

	return msg
}

func (p *mailbox) Push(m *cfacade.Message) {
	if m != nil {
		p.queue.Push(m)
	}
}

func (p *mailbox) onStop() {
	p.funcMap = nil
}

// encodeArgs unmarshals m.Args into the handler's index-th parameter.
// All failures return *ActorInvokeEncodeArgsError.
func (p *mailbox) encodeArgs(fi *creflect.FuncInfo, index int, m *cfacade.Message) error {
	if index >= len(fi.InArgs) {
		return &cerror.ActorInvokeEncodeArgsError{
			FuncName: m.FuncName,
			Err: cerror.Errorf("index out of bounds. [index = %d, len = %d]",
				index,
				len(fi.InArgs),
			),
		}
	}

	argBytes, ok := m.Args.([]byte)
	if !ok {
		return &cerror.ActorInvokeEncodeArgsError{
			FuncName: m.FuncName,
			Err: cerror.Errorf("args is not []byte. [source = %s, target = %s -> %s, funcType = %v]",
				m.Source,
				m.Target,
				m.FuncName,
				fi.InArgs,
			),
		}
	}

	argValue := reflect.New(fi.InArgs[index].Elem()).Interface()
	if err := p.thisActor.App().Serializer().Unmarshal(argBytes, argValue); err != nil {
		return &cerror.ActorInvokeEncodeArgsError{
			FuncName: m.FuncName,
			Err:      err,
		}
	}

	m.Args = argValue

	return nil
}
