// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file defines session and user identity type aliases.
package cherryFacade

type (
	SID = string // session id: unique per connection and immutable for the Agent's lifetime
	UID = int64  // user unique id
)
