package cherryDiscovery

import (
	"sync/atomic"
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
//     - .event: subscribed by all clients; carries server snapshot and kick
//     broadcasts.
//     - .request: subscribed by the server only; carries client requests
//     (register / heartbeat / update / unregister). Clients never see each
//     other's requests.
//  3. Clients send register / heartbeat / update / unregister requests to the
//     server. The server owns all membership state in a single run loop: the
//     NATS subscription callback only feeds an internal inbox channel, and the
//     run loop also runs a local timeout ticker. Member changes are batched and
//     broadcast as a full snapshot (MemberList) carrying the server_epoch and a
//     monotonically increasing revision header (starting at 1 per server epoch).
//  4. A snapshot broadcast is issued on every membership change and whenever a
//     register request is processed (so the registering client gets a snapshot
//     confirmation). Clients replace their local table from the authoritative
//     snapshot: members are upserted and members absent from the snapshot are
//     removed (except self).
//  5. On graceful server shutdown the server broadcasts a server_offline notice:
//     clients mark themselves unregistered (heartbeats stop) and retry register
//     until a server answers with a snapshot again.
//  6. Server restart handling: the server generates a fresh server_epoch at
//     init. When a client observes a new epoch it keeps old members during a
//     grace period (3x heartbeat interval) and prunes those still absent from
//     the latest snapshot after the deadline, avoiding false OnRemoveMember
//     notifications while peers re-register. Snapshots with an older or equal
//     revision in the same epoch are skipped.
//  7. Client instance identity: clients tag every request with a unique
//     instance_id header. If a different instance registers an existing nodeID,
//     the server kicks the old instance (targeted kick on the event subject
//     carrying target_node_id + old instance_id), replaces the member and
//     ignores stale heartbeat/update/unregister requests from the old instance.
//     The kicked client stops its ticker, ignores further server messages and
//     sends no more requests (it does not shut the application down); it clears
//     its local member table and closes the discovery and cluster NATS
//     connections so it can no longer exchange cross-node messages. On stop it
//     skips unregister.
//
// The local node's member lives in memberMap under app.NodeID(); there is no
// separate copy. ctx/cancel control the lifecycle of background goroutines
// (server run loop, client ticker).
type ComponentMaster struct {
	componentMasterBase
	server   *componentMasterServer // server role, non-nil only on the server node
	client   *componentMasterClient // client role, non-nil only on client nodes
	stopping atomic.Bool            // set on OnStop so connection teardown emits no events
}

// Init sets up the discovery component: loads local member info, runs the
// shared initialization sequence (subjects, context, heartbeat interval), then
// creates the role (server or client), installs its NATS connection hooks and
// connects before running the role init (role state and subscription).
// Background loops are started later by OnRunning.
func (m *ComponentMaster) Init() {
	m.loadThisMember()
	m.componentMasterBase.init()

	isServer := m.isServer()
	if isServer {
		m.server = &componentMasterServer{componentMasterBase: &m.componentMasterBase}
	} else {
		m.client = &componentMasterClient{componentMasterBase: &m.componentMasterBase}
	}

	m.installConnectHooks()
	m.connect.Connect()

	if m.server != nil {
		m.server.init()
	} else {
		m.client.init()
	}

	clog.Infof("Init discovery = %s is ok. [isServer = %v, nodeID = %s]", m.Mode(), isServer, m.App().NodeID())
}

// installConnectHooks wires NATS connection state callbacks to the generic
// discovery connection events. It must run before connect.Connect.
func (m *ComponentMaster) installConnectHooks() {
	m.connect.OnDisconnect(func(err error) {
		m.handleNatsDisconnect()
	})
	m.connect.OnReconnect(func() {
		m.handleNatsReconnect()
	})
	m.connect.OnClosed(func() {
		m.handleNatsDisconnect()
	})
}

// handleNatsDisconnect maps a NATS connection loss to the discovery service
// becoming unavailable. Server: NATS is the discovery transport, report
// disconnected. Client: registered implies NATS was reachable, clear registered
// (reporting disconnected when connected) so the ticker re-registers after
// reconnect.
func (m *ComponentMaster) handleNatsDisconnect() {
	if m.stopping.Load() {
		return
	}

	if m.client != nil {
		m.client.setRegistered(false)
		return
	}

	m.NotifyDisconnected()
}

// handleNatsReconnect maps a NATS reconnect to the discovery service becoming
// available again. Server: report connected immediately. Client: wait for the
// re-registration snapshot, whose setRegistered reports connected.
func (m *ComponentMaster) handleNatsReconnect() {
	if m.stopping.Load() {
		return
	}

	if m.client != nil {
		return
	}

	m.NotifyConnected()
}

// OnRunning starts the discovery background loops once the application is
// running: the server starts its single run loop, clients start the
// register/heartbeat ticker.
func (m *ComponentMaster) OnRunning() {
	if m.server != nil {
		if m.connect != nil && m.connect.Conn != nil && m.connect.IsConnected() {
			m.NotifyConnected()
		}
		m.server.start()
		return
	}
	if m.client != nil {
		m.client.start()
	}
}

// OnStop performs a graceful shutdown: background loops are cancelled first,
// then clients (unless kicked) send an unregister request before the NATS
// connection closes. Connection teardown here emits no discovery events.
func (m *ComponentMaster) OnStop() {
	m.stopping.Store(true)

	if m.cancel != nil {
		m.cancel()
	}

	if m.server != nil {
		m.server.onStop()
	}
	if m.client != nil {
		m.client.stop()
	}

	if m.connect != nil {
		// Publish is async: flush pending messages (e.g. unregister) to the
		// NATS server before closing the connection. A timeout just means we
		// stop waiting and close anyway.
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
	if m.server != nil {
		m.server.wakeBroadcast()
		return
	}
	if m.client != nil {
		m.client.sendUpdateMember(m.selfMember())
	}
}
