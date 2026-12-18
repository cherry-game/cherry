package cherryMessage

import (
	"strings"

	cconst "github.com/cherry-game/cherry/const"
	cerr "github.com/cherry-game/cherry/error"
	cstring "github.com/cherry-game/cherry/extend/string"
)

// ActorPath is the parsed {NodeID, ActorID, ChildID} triplet used to address
// Actors and child Actors.
type ActorPath struct {
	NodeID  string
	ActorID string
	ChildID string
}

// IsChild returns true if this path targets a child Actor.
func (p *ActorPath) IsChild() bool {
	return p.ChildID != ""
}

// IsParent returns true if this path targets a parent (non-child) Actor.
func (p *ActorPath) IsParent() bool {
	return p.ChildID == ""
}

// String reconstructs the dotted path notation: "nodeID.actorID" or "nodeID.actorID.childID".
func (p *ActorPath) String() string {
	return NewChildPath(p.NodeID, p.ActorID, p.ChildID)
}

// NewActorPath creates an ActorPath from individual components.
// Pass empty string for childID when targeting a parent Actor.
func NewActorPath(nodeID, actorID, childID string) *ActorPath {
	return &ActorPath{
		NodeID:  nodeID,
		ActorID: actorID,
		ChildID: childID,
	}
}

// NewChildPath builds a dotted path string. If childID is empty,
// it returns "nodeID.actorID"; otherwise "nodeID.actorID.childID".
func NewChildPath(nodeID, actorID, childID interface{}) string {
	if childID == "" {
		return NewPath(nodeID, actorID)
	}
	return cstring.ToString(nodeID) + cconst.DOT + cstring.ToString(actorID) + cconst.DOT + cstring.ToString(childID)
}

// NewPath builds a two-segment dotted path "nodeID.actorID".
func NewPath(nodeID, actorID interface{}) string {
	return cstring.ToString(nodeID) + cconst.DOT + cstring.ToString(actorID)
}

// ToActorPath parses a dotted path string into an ActorPath.
// Accepts "node.actor" (2-segment) or "node.actor.child" (3-segment) formats.
func ToActorPath(path string) (*ActorPath, error) {
	if path == "" {
		return nil, cerr.NewActorPathError(path)
	}

	p := strings.Split(path, cconst.DOT)
	pLen := len(p)

	if pLen == 2 {
		return NewActorPath(p[0], p[1], ""), nil
	}

	if pLen == 3 {
		return NewActorPath(p[0], p[1], p[2]), nil
	}

	return nil, cerr.NewActorPathError(path)
}
