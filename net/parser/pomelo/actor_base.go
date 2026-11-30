package pomelo

import (
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cactor "github.com/cherry-game/cherry/net/actor"
	cproto "github.com/cherry-game/cherry/net/proto"
)

const (
	ResponseFuncName = "response" // remote function name for response
	PushFuncName     = "push"     // remote function name for push
	KickFuncName     = "kick"     // remote function name for kick
)

// ActorBase provides convenience methods for actors to respond, push, kick.
// Target path uses session.AgentPath (the exact agent actor path).
type ActorBase struct {
	cactor.Base
}

// Response sends a response payload back to the client for the given session.
func (p *ActorBase) Response(session *cproto.Session, v any) {
	Response(p, session.AgentPath, session.GetMID(), v)
}

// ResponseCode sends a status-code response back to the client for the given session.
func (p *ActorBase) ResponseCode(session *cproto.Session, statusCode int32) {
	ResponseCode(p, session.AgentPath, session.GetMID(), statusCode)
}

// Push sends a push message to the client identified by the session's agent.
func (p *ActorBase) Push(session *cproto.Session, route string, v any) {
	Push(p, session.AgentPath, route, v)
}

// Kick sends a kick message to the client identified by the session's agent.
func (p *ActorBase) Kick(session *cproto.Session, reason any, closed bool) {
	Kick(p, session.AgentPath, reason, closed)
}

// Response serializes the payload and sends it to targetPath (the agent actor path).
func Response(iActor cfacade.IActor, agentPath string, mid uint32, v any) {
	data, err := iActor.App().Serializer().Marshal(v)
	if err != nil {
		clog.Warnf("[Response] Marshal error. agentPath = %s, v = %+v", agentPath, v)
		return
	}

	rsp := &cproto.PomeloResponse{
		Mid:  mid,
		Data: data,
	}

	iActor.Call(agentPath, ResponseFuncName, rsp)
}

// ResponseCode sends a status-code response to targetPath.
func ResponseCode(iActor cfacade.IActor, agentPath string, mid uint32, statusCode int32) {
	rsp := &cproto.PomeloResponse{
		Mid:  mid,
		Code: statusCode,
	}

	iActor.Call(agentPath, ResponseFuncName, rsp)
}

// Push serializes the payload and pushes it to targetPath.
func Push(iActor cfacade.IActor, agentPath, route string, v any) {
	if route == "" {
		clog.Warnf("[Push] route value error. agentPath = %s, route = %s", agentPath, route)
		return
	}

	data, err := iActor.App().Serializer().Marshal(v)
	if err != nil {
		clog.Warnf("[Push] Marshal error. agentPath = %s, route = %s, v = %+v", agentPath, route, v)
		return
	}

	rsp := &cproto.PomeloPush{
		Route: route,
		Data:  data,
	}

	iActor.Call(agentPath, PushFuncName, rsp)
}

// Kick serializes the reason and kicks the connection at targetPath.
func Kick(iActor cfacade.IActor, agentPath string, reason any, closed bool) {
	data, err := iActor.App().Serializer().Marshal(reason)
	if err != nil {
		clog.Warnf("[Kick] Marshal error. agentPath = %s, reason = %+v", agentPath, reason)
		return
	}

	rsp := &cproto.PomeloKick{
		Reason: data,
		Close:  closed,
	}

	iActor.Call(agentPath, KickFuncName, rsp)
}
