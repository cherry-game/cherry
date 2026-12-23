// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file defines the cluster-related abstractions:
//   - IDiscovery: node discovery service (member lookup and change notification)
//   - ICluster: cross-node messaging (publish and request/response)
package cherryFacade

import (
	"time"
)

type (
	// IDiscoveryComponent combines the component lifecycle with discovery capabilities.
	// Register implementations via cherryDiscovery.Register() to make them available
	// to the application builder.
	IDiscoveryComponent interface {
		IComponentHandler
		IDiscovery
	}

	// IDiscovery is the discovery service interface used by business-level code.
	// It provides read access to cluster member information, the ability to update
	// the current node's settings and sync them to other nodes, and notification
	// callbacks for membership and connection state changes.
	//
	// Custom backends can implement this interface directly, or embed ComponentDefault
	// from net/discovery to reuse the member storage and listener notification logic.
	IDiscovery interface {
		Mode() string                                                 // discovery mode name (e.g. "default", "nats", "etcd")
		Map() map[string]IMember                                      // snapshot of all known members keyed by nodeID
		ListByType(nodeType string, filterNodeID ...string) []IMember // members of a given node type, excluding filterNodeID
		Random(nodeType string) (IMember, bool)                       // random member of the given node type; nil, false if none exist
		GetMember(nodeID string) (member IMember, found bool)         // lookup a member by nodeID; nil, false if not found
		UpdateSetting(key, value string)                              // update a single setting on THIS node and sync to other nodes
		UpdateSettings(settings map[string]string)                    // update multiple settings on THIS node and sync to other nodes
		OnAddMember(listener MemberListener)                          // register callback invoked after a member is added
		OnUpdateMember(listener MemberListener)                       // register callback invoked after a member is updated
		OnRemoveMember(listener MemberListener)                       // register callback invoked after a member is removed
		OnConnect(listener ConnectListener)                           // register callback invoked on the first successful connection
		OnDisconnect(listener DisconnectListener)                     // register callback invoked when the discovery service becomes unavailable
		OnReconnect(listener ReconnectListener)                       // register callback invoked when the discovery service recovers after a disconnect
	}

	// IMember represents a cluster member visible to business code.
	// Implementations may carry additional internal fields (e.g. heartbeat timestamp,
	// timeout configuration) that are not exposed through this interface.
	IMember interface {
		GetNodeID() string              // unique node identifier
		GetNodeType() string            // node type (e.g. "game", "gate", "map")
		GetSettings() map[string]string // arbitrary key-value metadata for this node
	}

	// MemberListener is called after a member is added, updated, or removed
	// from the local table. The listener receives the affected member as its argument.
	MemberListener func(member IMember)

	// ConnectListener is called when the discovery service first becomes available.
	ConnectListener func(app IApplication)
	// DisconnectListener is called when a connected discovery service becomes unavailable.
	DisconnectListener func(app IApplication)
	// ReconnectListener is called when the discovery service recovers after a disconnect.
	ReconnectListener func(app IApplication)
)

type (
	// IClusterComponent combines the component lifecycle with cluster messaging capabilities.
	IClusterComponent interface {
		IComponentHandler
		ICluster
	}

	// ICluster provides cross-node messaging for the Cherry Actor system.
	//
	// "Local" operations target actors within the same application process,
	// avoiding serialization overhead. "Remote" operations serialize the message
	// and route it through the cluster transport (NATS or similar).
	//
	// ICluster is the infrastructure/NATS wrapper: every method returns error.
	// Actor interface methods map these errors to cherryCode status codes.
	//
	// Publish methods are fire-and-forget. RequestRemote sends a message and
	// waits for a response, returning the raw payload and an error.
	ICluster interface {
		Mode() string // cluster transport mode (e.g. "nats")

		// PublishLocal delivers a message to an actor on the local node.
		// The message is NOT serialized — it is passed in-process.
		PublishLocal(nodeID string, msg *Message) error

		// PublishRemote delivers a message to an actor on a remote node.
		// The message is serialized and sent over the cluster transport.
		PublishRemote(nodeID string, msg *Message) error

		// PublishRemoteType delivers a message to a random actor of the given node type.
		// Useful for load-balanced fan-out across a pool of workers.
		PublishRemoteType(nodeType string, msg *Message) error

		// RequestRemote sends a message to a remote actor and blocks until a response
		// is received or the optional timeout expires. Returns the response payload
		// and error. If no timeout is specified, a default is used.
		RequestRemote(nodeID string, msg *Message, timeout ...time.Duration) ([]byte, error)

		// RequestSync sends a request to a raw subject and blocks until a
		// response is received or the optional timeout expires. A fresh reqID is
		// generated and attached as a header; the reply is matched to this
		// in-flight request through the connection's dedicated reply subject, so a
		// late-arriving response after the timeout is discarded. Unlike
		// RequestRemote, the subject is used as-is without a discovery lookup —
		// for cross-node RPC against a well-known subject.
		RequestSync(subject string, data []byte, timeout ...time.Duration) ([]byte, error)

		// RequestReply publishes a message carrying a reqID header to a raw subject.
		// It is the low-level wrapper used to send a cross-node response back to
		// the requester: replySubject is the reply subject attached by the
		// requester, and the reqID header lets the requester match the reply to
		// the in-flight request.
		RequestReply(reqID, replySubject string, data []byte) error

		// RawPublish publishes data to a raw subject (fire-and-forget, no response).
		// Unlike PublishRemote/PublishRemoteType, the subject is used as-is without a
		// discovery lookup — for integration with external services that subscribe to
		// a well-known subject.
		RawPublish(subject string, data []byte) error

		// RawRequest sends a request to a raw subject and blocks until a response is
		// received or the optional timeout expires. Unlike RequestRemote, the subject
		// is used as-is without a discovery lookup — for integration with external
		// services that subscribe to a well-known subject.
		RawRequest(subject string, data []byte, timeout ...time.Duration) ([]byte, error)
	}
)
