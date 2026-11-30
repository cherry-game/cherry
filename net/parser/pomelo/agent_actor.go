package pomelo

import (
	ccode "github.com/cherry-game/cherry/code"
	cproto "github.com/cherry-game/cherry/net/proto"
)

// AgentActor is the per-connection actor: it holds one Agent and handles
// single-player response/push/kick. Its actor id is the connection sid, so its
// path is "{nodeID}.{sid}" and messages reach it directly.
// Business can embed it and add its own handlers (e.g. login/setSession),
// or inject a custom subclass via Gate.SetNewAgentFunc.
type AgentActor struct {
	ActorBase
	agent *Agent
}

// NewAgentActor creates a generic per-connection actor.
func NewAgentActor(agent *Agent) *AgentActor {
	return &AgentActor{agent: agent}
}

// AliasID returns the actor id (the connection sid).
func (p *AgentActor) AliasID() string {
	if p.agent == nil {
		return ""
	}
	return string(p.agent.SID())
}

// Agent returns the connection object held by this actor.
func (p *AgentActor) Agent() *Agent {
	return p.agent
}

// OnInit registers the single-player downlink handlers: response / push / kick.
func (p *AgentActor) OnInit() {
	p.Remote().Register(ResponseFuncName, p.response)
	p.Remote().Register(PushFuncName, p.push)
	p.Remote().Register(KickFuncName, p.kick)
}

func (p *AgentActor) response(rsp *cproto.PomeloResponse) {
	if ccode.IsOK(rsp.Code) {
		p.agent.ResponseMID(rsp.Mid, rsp.Data, false)
	} else {
		p.agent.ResponseMID(rsp.Mid, &cproto.Response{Code: rsp.Code}, true)
	}
}

func (p *AgentActor) push(rsp *cproto.PomeloPush) {
	p.agent.Push(rsp.Route, rsp.Data)
}

func (p *AgentActor) kick(rsp *cproto.PomeloKick) {
	p.agent.Kick(rsp.Reason, rsp.Close)
}
