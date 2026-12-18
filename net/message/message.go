package cherryMessage

import (
	"time"

	cproto "github.com/cherry-game/cherry/net/proto"
)

// Message is the in-process message carrier for the Actor system.
// For cross-process transfer, the cluster component encodes/decodes it via
// cfacade.IMessageCodec.
//
// Lifetime is managed by the Go garbage collector. Callers only create a
// message and post it; there is no pooling and no explicit release step.
//
// Field groups:
//
//	Common: BuildTime, Source, Target, FuncName, Args
//	Local (client->Actor, set by parser): Session
//	Remote (Actor->Actor, set by System.Call/CallWait/CallType): ReqID, Reply, ChanResult
type Message struct {
	// --- Common fields ---
	BuildTime int64       // message build time(ms)
	Source    string      // source actor path
	Target    string      // target actor path (node.actor or node.actor.child)
	FuncName  string      // target function name
	Args      interface{} // payload: same-node=decoded object, cross-node=[]byte (pending decode)

	// --- Local only (client->Actor, set by parser) ---
	Session *cproto.Session // client session

	// --- Remote only (Actor->Actor, set by System.Call/CallWait/CallType) ---
	ReqID      string           // NATS request ID (cross-node request-reply)
	Reply      string           // NATS reply subject (non-empty if from cross-node)
	ChanResult chan interface{} // same-node CallWait reply channel (buffered 1)

	targetPath *ActorPath // lazily cached on first TargetPath() call
}

// GetMessage returns a new Message with BuildTime set to now.
// The returned message is a plain heap object freed by the GC.
func GetMessage() *Message {
	return &Message{BuildTime: time.Now().UnixMilli()}
}

// Clone creates a shallow copy for child Actor forwarding.
// Session, Args and ChanResult are intentionally shared.
func (p *Message) Clone() *Message {
	clone := GetMessage()
	clone.BuildTime = p.BuildTime
	clone.Source = p.Source
	clone.Target = p.Target
	clone.FuncName = p.FuncName
	clone.Args = p.Args       // shared (same-node=object, cross-node=read-only []byte)
	clone.Session = p.Session // shared (Session must persist across forwarding)
	clone.ReqID = p.ReqID
	clone.Reply = p.Reply
	clone.ChanResult = p.ChanResult // shared (CallWait sync channel)
	return clone
}

// TargetPath lazily parses the Target field into an ActorPath and caches the
// result on the Message. It returns nil when Target is not a valid
// "node.actor" or "node.actor.child" path.
//
// The cache is a plain field, not synchronized: after the message is posted it
// has a single consumer (the target Actor), so do not call TargetPath
// concurrently from multiple goroutines.
func (p *Message) TargetPath() *ActorPath {
	if p.targetPath == nil {
		p.targetPath, _ = ToActorPath(p.Target)
	}
	return p.targetPath
}
