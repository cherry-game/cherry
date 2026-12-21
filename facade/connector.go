// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file defines the network connector abstraction:
//   - IConnector: listen/accept connections and emit OnConnect callbacks
package cherryFacade

import "net"

// IConnector is a component that manages a network listener, accepting
// connections on a specific address and protocol. It emits each new connection
// through OnConnect callbacks, which downstream parsers use to create sessions
// and agent Actors.
//
// Listening is driven by the component lifecycle: implementations start
// accepting in OnRunning (non-blocking) and stop the listener in OnStop.
type IConnector interface {
	IComponentHandler
	OnConnect(fn OnConnectFunc) // register a callback invoked for each new connection
}

// OnConnectFunc is called when a new connection is established.
type OnConnectFunc func(conn net.Conn)
