// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file re-exports the message/path types from net/message so facade interfaces can
// reference *Message. Cross-process encoding lives in net/message/codec.
package cherryFacade

import (
	cmessage "github.com/cherry-game/cherry/net/message"
)

type (
	// Message is the in-process message carrier; the concrete type lives in message.
	Message = cmessage.Message

	// ActorPath is the parsed {NodeID, ActorID, ChildID} triplet.
	ActorPath = cmessage.ActorPath

	// IMessageCodec encodes and decodes Message for cross-process transfer.
	// Implementations live in net/message/codec.
	IMessageCodec interface {
		Name() string
		Marshal(msg *Message) ([]byte, error)
		Unmarshal(data []byte, msg *Message) error
	}
)

// GetMessage returns a new Message with BuildTime set to now.
func GetMessage() *Message {
	return cmessage.GetMessage()
}

// NewActorPath creates an ActorPath from individual components.
// Pass empty string for childID when targeting a parent Actor.
func NewActorPath(nodeID, actorID, childID string) *ActorPath {
	return cmessage.NewActorPath(nodeID, actorID, childID)
}

// NewChildPath builds a dotted path string. If childID is empty,
// it returns "nodeID.actorID"; otherwise "nodeID.actorID.childID".
func NewChildPath(nodeID, actorID, childID interface{}) string {
	return cmessage.NewChildPath(nodeID, actorID, childID)
}

// NewPath builds a two-segment dotted path "nodeID.actorID".
func NewPath(nodeID, actorID interface{}) string {
	return cmessage.NewPath(nodeID, actorID)
}

// ToActorPath parses a dotted path string into an ActorPath.
// Accepts "node.actor" (2-segment) or "node.actor.child" (3-segment) formats.
func ToActorPath(path string) (*ActorPath, error) {
	return cmessage.ToActorPath(path)
}
