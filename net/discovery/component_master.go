package cherryDiscovery

import (
	"time"

	clog "github.com/cherry-game/cherry/logger"
)

// ComponentMaster implements NATS-based server/client discovery: one server node
// (configured by master_node_id) is the single membership writer, all other
// nodes are clients. It embeds componentMasterBase for shared configuration,
// publishing and member helpers. Depending on its role, it delegates to either
// a componentMasterServer (state and handlers in component_master_server.go) or a
// componentMasterClient (state and handlers in component_master_client.go).
//
// Protocol overview:
//  1. Start the single server node first.
//  2. Subjects under cherry.<prefix>.discovery.<serverID>:
//     - .event: subscribed by all nodes; carries server broadcasts, register_reply
//     snapshots and register_required hints.
//     - .request: subscribed by the server only; carries client requests
//     (register/update_request/unregister_request/heartbeat) and the server
//     internal check_timeout. Clients never see each other's requests.
//     The server subscribes only to .request, so every client request and the
//     internal check_timeout are handled by one subscription callback in order;
//     the server never receives its own .event broadcasts.
//  3. Clients send register / update_request / unregister_request / heartbeat
//     requests to the server. The server is the single writer for membership: it
//     applies changes and broadcasts add / update / remove, and sends targeted
//     register_reply (full member snapshot) / register_required messages on the
//     event subject using the target_node_id header.
//  4. Clients periodically send heartbeats on the request subject; the server
//     publishes a check_timeout action there to evict timed-out members and
//     broadcasts remove on the event subject.
//  5. Clients send an unregister_request on shutdown.
//  6. The server tags every published message with a server_epoch header. When a
//     client observes a new epoch (server restart), the next snapshot reconcile
//     defers removing snapshot-absent members for a grace period (3x heartbeat
//     interval) so re-registering nodes are not removed.
//
// The local node's member lives in memberMap under app.NodeID(); there is no
// separate copy. ctx/cancel control the lifecycle of background goroutines
// (ticker, heartbeat check).
type ComponentMaster struct {
	componentMasterBase
	server *componentMasterServer // server role, non-nil only on the server node
	client *componentMasterClient // client role, non-nil only on client nodes
}

// Init sets up the discovery component: loads local member info, runs the
// shared initialization sequence (subjects, context, heartbeat interval), then
// creates the role (server or client) and runs its init (role state, action
// handlers and subscription). Background loops are started later by OnRunning.
func (m *ComponentMaster) Init() {
	m.loadThisMember()
	m.componentMasterBase.init()

	isServer := m.isServer()
	if isServer {
		m.server = &componentMasterServer{componentMasterBase: &m.componentMasterBase}
		m.server.init()
	} else {
		m.client = &componentMasterClient{componentMasterBase: &m.componentMasterBase}
		m.client.init()
	}

	clog.Infof("[init] Discovery = %s is init. [isServer = %v, nodeID = %s]", m.Mode(), isServer, m.App().NodeID())
}

// OnRunning starts the discovery background loops once the application is
// running: the server starts timeout checking, clients start heartbeat/register.
func (m *ComponentMaster) OnRunning() {
	if m.server != nil {
		m.server.start()
		return
	}
	if m.client != nil {
		m.client.start()
	}
}

// OnStop performs a graceful shutdown: background loops are cancelled first,
// then clients send an unregister request before the NATS connection closes.
func (m *ComponentMaster) OnStop() {
	if m.cancel != nil {
		m.cancel()
	}

	if m.client != nil {
		m.client.onStop()
	}

	if m.connect != nil {
		// Publish is async: flush pending messages (e.g. unregister_request)
		// to the NATS server before closing the connection. A timeout just
		// means we stop waiting and close anyway.
		_ = m.connect.FlushTimeout(time.Second)
		m.connect.Close()
	}
}

// UpdateSetting updates a single setting on this member (including local
// listeners) and notifies the server (client) or broadcasts the change (server).
func (m *ComponentMaster) UpdateSetting(key, value string) {
	m.ComponentDefault.UpdateSetting(key, value)
	m.sendUpdateMember()
}

// UpdateSettings updates multiple settings on this member (including local
// listeners) and notifies the server (client) or broadcasts the change (server).
func (m *ComponentMaster) UpdateSettings(setting map[string]string) {
	m.ComponentDefault.UpdateSettings(setting)
	m.sendUpdateMember()
}

// sendUpdateMember notifies the cluster of a local settings change via the
// active role.
func (m *ComponentMaster) sendUpdateMember() {
	member := m.selfMember()
	if m.server != nil {
		m.server.sendUpdateMember(member)
		return
	}
	if m.client != nil {
		m.client.sendUpdateMember(member)
	}
}
