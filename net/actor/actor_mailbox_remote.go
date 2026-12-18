package cherryActor

import (
	"reflect"

	"google.golang.org/protobuf/proto"

	ccode "github.com/cherry-game/cherry/code"
	cerror "github.com/cherry-game/cherry/error"
	creflect "github.com/cherry-game/cherry/extend/reflect"
	cutils "github.com/cherry-game/cherry/extend/utils"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
)

// remoteMailBox handles messages from other Actors.
type remoteMailBox struct {
	mailbox
}

func newRemoteMailBox(actor *Actor) *remoteMailBox {
	return &remoteMailBox{mailbox: newMailbox(RemoteName, actor)}
}

func (p *remoteMailBox) invoke(m *cfacade.Message) {
	p.warnArrivalTimeout(m)

	defer func() {
		p.warnExecutionTimeout(m)

		if rev := recover(); rev != nil {
			p.thisActor.handler.OnRemoteInvokeError(m, cerror.NewActorInvokePanicError(rev))
		}
	}()

	funcInfo, found := p.GetFuncInfo(m.FuncName)
	if !found {
		// Reply first so a synchronous caller fails fast instead of waiting for
		// the call timeout; the error callback below may do arbitrary work.
		p.replyFuncNotFound(m)
		p.thisActor.handler.OnRemoteInvokeError(m, cerror.ActorInvokeFuncNotFound)
		return
	}

	if err := p.call(funcInfo, m); err != nil {
		p.thisActor.handler.OnRemoteInvokeError(m, err)
	}
}

// call decodes remote args, invokes the handler and sends the reply when needed.
func (p *remoteMailBox) call(fi *creflect.FuncInfo, m *cfacade.Message) (err error) {
	if p.thisActor.App() == nil {
		return cerror.NewActorInvokeAppNilError(p.thisActor.ActorID(), m.FuncName)
	}

	// Cross-node Args arrive as []byte; same-node messages already hold a Go object.
	if _, ok := m.Args.([]byte); ok && fi.InArgsLen > 0 {
		if err = p.encodeArgs(fi, 0, m); err != nil {
			p.replyResponseCode(m, ccode.RPCRemoteExecuteError)
			return err
		}
	}

	values := make([]reflect.Value, fi.InArgsLen)
	if fi.InArgsLen > 0 {
		values[0] = reflect.ValueOf(m.Args) // args
	}

	// Reply != "" identifies a cross-node request-reply: send the response
	// back via NATS.
	// Same-node messages have Reply == "" and use ChanResult or fire-and-forget.
	if m.Reply != "" {
		cutils.Try(func() {
			rets := fi.Value.Call(values)
			p.replyResponse(m, p.retValue(rets))
		}, func(errString string) {
			p.replyResponseCode(m, ccode.RPCRemoteExecuteError)
			err = cerror.NewActorInvokePanicError(errString)
		})
		return err
	}

	cutils.Try(func() {
		if m.ChanResult == nil {
			fi.Value.Call(values)
		} else {
			rets := fi.Value.Call(values)
			m.ChanResult <- p.retValue(rets)
		}
	}, func(errString string) {
		if m.ChanResult != nil {
			m.ChanResult <- nil
		}

		err = cerror.NewActorInvokePanicError(errString)
	})

	return err
}

func (p *remoteMailBox) retValue(rets []reflect.Value) *cproto.Response {
	app := p.thisActor.App()

	rsp := &cproto.Response{
		Code: ccode.OK,
	}

	retsLen := len(rets)
	switch retsLen {
	case 1:
		if val := rets[0].Interface(); val != nil {
			if c, ok := val.(int32); ok {
				rsp.Code = c
			}
		}
	case 2:
		if !rets[0].IsNil() {
			data, err := app.Serializer().Marshal(rets[0].Interface())
			if err != nil {
				rsp.Code = ccode.RPCRemoteExecuteError
				clog.Warn(err)
			} else {
				rsp.Data = data
			}
		}

		if val := rets[1].Interface(); val != nil {
			if c, ok := val.(int32); ok {
				rsp.Code = c
			}
		}
	}

	return rsp
}

func (p *remoteMailBox) replyResponseCode(m *cfacade.Message, errCode int32) {
	p.replyResponse(m, &cproto.Response{Code: errCode})
}

// replyFuncNotFound fails a synchronous request immediately when the target
// handler is missing, instead of letting the caller wait for the call timeout.
// Fire-and-forget messages (no Reply, no ChanResult) only report through
// OnRemoteInvokeError.
func (p *remoteMailBox) replyFuncNotFound(m *cfacade.Message) {
	p.replyResponseCode(m, ccode.RPCRemoteExecuteError)
}

// replyResponse routes a response back to the caller. Cross-node request-reply
// messages carry a NATS reply subject (Reply != "") and are sent through the
// cluster; same-node CallWait messages have Reply == "" and a local ChanResult
// channel. Fire-and-forget messages have neither and are ignored. The message
// itself is GC-managed and is not touched here.
func (p *remoteMailBox) replyResponse(m *cfacade.Message, rsp *cproto.Response) {
	if m.Reply != "" {
		app := p.thisActor.App()
		if app == nil || app.Cluster() == nil {
			clog.Warnf("Cluster is nil, drop reply. [source = %s, target = %s, reqID = %s]",
				m.Source, m.Target, m.ReqID)
			return
		}

		replyData, err := proto.Marshal(rsp)
		if err != nil {
			clog.Warnf("Source = %s, Target = %s,  err := %v", m.Source, m.Target, err)
			return
		}

		if err = app.Cluster().RequestReply(m.ReqID, m.Reply, replyData); err != nil {
			clog.Warn(err)
		}
		return
	}

	if m.ChanResult != nil {
		select {
		case m.ChanResult <- rsp:
		default:
			// The caller already abandoned the call; nothing to deliver.
		}
	}
}
