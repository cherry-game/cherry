package cherryActor

import (
	"reflect"

	cerror "github.com/cherry-game/cherry/error"
	creflect "github.com/cherry-game/cherry/extend/reflect"
	cfacade "github.com/cherry-game/cherry/facade"
)

// localMailBox handles messages from game clients.
type localMailBox struct {
	mailbox
}

func newLocalMailBox(actor *Actor) *localMailBox {
	return &localMailBox{mailbox: newMailbox(LocalName, actor)}
}

func (p *localMailBox) invoke(m *cfacade.Message) {
	p.warnArrivalTimeout(m)

	defer func() {
		p.warnExecutionTimeout(m)

		if rev := recover(); rev != nil {
			p.thisActor.handler.OnLocalInvokeError(m, cerror.NewActorInvokePanicError(rev))
		}
	}()

	funcInfo, found := p.GetFuncInfo(m.FuncName)
	if !found {
		p.thisActor.handler.OnLocalInvokeError(m, cerror.ActorInvokeFuncNotFound)
		return
	}

	if err := p.call(funcInfo, m); err != nil {
		p.thisActor.handler.OnLocalInvokeError(m, err)
	}
}

// call decodes client args and invokes the handler with (session, args).
func (p *localMailBox) call(fi *creflect.FuncInfo, m *cfacade.Message) error {
	if p.thisActor.App() == nil {
		return cerror.NewActorInvokeAppNilError(p.thisActor.ActorID(), m.FuncName)
	}

	if err := p.encodeArgs(fi, 1, m); err != nil {
		return err
	}

	values := make([]reflect.Value, 2)
	values[0] = reflect.ValueOf(m.Session) // session
	values[1] = reflect.ValueOf(m.Args)    // args
	fi.Value.Call(values)

	return nil
}
