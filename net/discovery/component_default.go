package cherryDiscovery

import (
	"math/rand"
	"sync"

	cerr "github.com/cherry-game/cherry/error"
	cslice "github.com/cherry-game/cherry/extend/slice"
	cutils "github.com/cherry-game/cherry/extend/utils"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	cproto "github.com/cherry-game/cherry/net/proto"
	cprofile "github.com/cherry-game/cherry/profile"
)

// Config keys used to parse node information from the profile file.
const (
	ConfigKeyNode     = "node"
	ConfigKeyNodeID   = "node_id"
	ConfigKeySettings = "__settings__"
)

// ComponentDefault is a file-based discovery implementation for development/testing.
// It reads node information directly from the profile configuration file (profile.json->node).
//
// Concurrency model:
//   - Stored members are immutable once published. Every update creates a new
//     member copy and replaces the map entry; stored members are never mutated.
//   - Reads (Map / ListByType / GetMember / Random) are lock-free and return the
//     stored member directly. Callers must treat it as read-only.
//   - Writes take mutex's write lock. A notification reads the listener slice
//     header under the read lock, releases it, then invokes callbacks with no
//     lock held. Listeners may therefore call any Discovery method (including
//     member writes and listener registration) without deadlocking; a listener
//     registered during a notification does not receive that event.
//   - Notifications are delivered after the state change is committed, but they
//     may interleave with later changes. Treat an event as a hint and re-query
//     GetMember when the authoritative state matters.
//
// The read-only contract is what makes lock-free reads possible: mutating a
// returned member (including its Settings map) would corrupt shared state.
type ComponentDefault struct {
	cfacade.ComponentBase
	mutex                sync.RWMutex                 // write lock: member updates and listener registration; read lock: notifications
	memberMap            sync.Map                     // key:nodeID, value:*cproto.Member (immutable after Store)
	onAddListener        []cfacade.MemberListener     // listeners for member add events
	onUpdateListener     []cfacade.MemberListener     // listeners for member update events
	onRemoveListener     []cfacade.MemberListener     // listeners for member remove events
	eventMutex           sync.Mutex                   // guards connection state and connection listeners
	connState            connState                    // generic discovery connection state
	onConnectListener    []func(cfacade.IApplication) // listeners for the first successful connection
	onDisconnectListener []func(cfacade.IApplication) // listeners for connection loss
	onReconnectListener  []func(cfacade.IApplication) // listeners for reconnection after connection loss
}

// connState is the generic discovery connection state maintained by the event
// layer. Backends report connected/disconnected facts; the layer maps them to
// OnConnect / OnDisconnect / OnReconnect transitions.
type connState int

const (
	connStateNeverConnected connState = iota // no successful connection yet
	connStateConnected                       // discovery service is available
	connStateDisconnected                    // was connected, now unavailable
)

func (*ComponentDefault) Name() string {
	return "discovery"
}

// Init loads node configuration from the profile file.
func (n *ComponentDefault) Init() {
	n.loadConfig()
}

func (n *ComponentDefault) Mode() string {
	return "default"
}

// OnRunning reports the file-based default discovery as connected once the
// application reaches the running state, so listeners registered during
// component Init/OnAfterInit receive the first OnConnect event.
func (n *ComponentDefault) OnRunning() {
	n.NotifyConnected()
}

// loadConfig parses the "node" section of the profile file and populates memberMap.
// Each node entry must have: node_id, and optional __settings__.
// Duplicate nodeIDs or empty nodeIDs within a node type will skip that entry.
//
// It is called from Init on the main goroutine, before background goroutines
// and actors start, so it does not take mutex.
func (n *ComponentDefault) loadConfig() {
	nodeConfig := cprofile.GetConfig(ConfigKeyNode)
	if nodeConfig.LastError() != nil {
		clog.Errorf("`%s` property not found in profile file.", ConfigKeyNode)
		return
	}

	for _, nodeType := range nodeConfig.Keys() {
		typeJson := nodeConfig.Get(nodeType)
		for i := 0; i < typeJson.Size(); i++ {
			item := typeJson.Get(i)

			nodeID := item.Get(ConfigKeyNodeID).ToString()
			if nodeID == "" {
				clog.Errorf("nodeID is empty in nodeType = %s", nodeType)
				break
			}

			if _, found := n.memberMap.Load(nodeID); found {
				clog.Errorf("nodeType = %s, nodeID = %s, duplicate nodeID", nodeType, nodeID)
				break
			}

			member := &cproto.Member{
				NodeID:   nodeID,
				NodeType: nodeType,
				Settings: make(map[string]string),
			}

			settings := item.Get(ConfigKeySettings)
			for _, key := range settings.Keys() {
				member.Settings[key] = settings.Get(key).ToString()
			}

			n.memberMap.Store(member.NodeID, member)
		}
	}
}

// Map returns all known members. The returned members are read-only.
func (n *ComponentDefault) Map() map[string]cfacade.IMember {
	memberMap := map[string]cfacade.IMember{}

	n.memberMap.Range(func(key, value any) bool {
		if member, ok := value.(cfacade.IMember); ok {
			memberMap[member.GetNodeID()] = member
		}
		return true
	})

	return memberMap
}

// ListByType returns members of the given nodeType, excluding any nodes listed
// in filterNodeID. The returned members are read-only.
func (n *ComponentDefault) ListByType(nodeType string, filterNodeID ...string) []cfacade.IMember {
	var memberList []cfacade.IMember

	n.memberMap.Range(func(key, value any) bool {
		member, ok := value.(cfacade.IMember)
		if !ok {
			return true
		}

		if member.GetNodeType() == nodeType {
			if _, found := cslice.StringIn(member.GetNodeID(), filterNodeID); !found {
				memberList = append(memberList, member)
			}
		}

		return true
	})

	return memberList
}

// Random returns a random member of the given nodeType.
// Returns nil, false if no members of that type exist.
func (n *ComponentDefault) Random(nodeType string) (cfacade.IMember, bool) {
	memberList := n.ListByType(nodeType)
	memberLen := len(memberList)

	if memberLen < 1 {
		return nil, false
	}

	if memberLen == 1 {
		return memberList[0], true
	}

	return memberList[rand.Intn(memberLen)], true
}

// GetType returns the node type for the given nodeID.
func (n *ComponentDefault) GetType(nodeID string) (nodeType string, err error) {
	member, found := n.GetProtoMember(nodeID)
	if !found {
		return "", cerr.Errorf("nodeID = %s not found.", nodeID)
	}
	return member.GetNodeType(), nil
}

// GetMember looks up a member by nodeID. The returned member is read-only.
// Returns nil, false if not found or nodeID is empty.
func (n *ComponentDefault) GetMember(nodeID string) (cfacade.IMember, bool) {
	member, ok := n.GetProtoMember(nodeID)
	return member, ok
}

// GetProtoMember looks up a member by nodeID and returns the concrete protobuf
// member. Members must have been stored as *cproto.Member, which is what all
// built-in backends use. The returned member is read-only.
func (n *ComponentDefault) GetProtoMember(nodeID string) (*cproto.Member, bool) {
	if nodeID == "" {
		return nil, false
	}

	value, found := n.memberMap.Load(nodeID)
	if !found {
		return nil, false
	}

	member, ok := value.(*cproto.Member)
	if !ok {
		return nil, false
	}

	return member, true
}

// GetCloneMember returns a deep copy of the member with the given nodeID.
// The copy is private to the caller and safe to modify.
//
// Read-only callers may call it without a lock because published members are
// immutable. Update paths (clone-modify-store) must hold mutex's write lock
// while calling it, so the copy is based on the latest value and cannot lose
// a concurrent update.
func (n *ComponentDefault) GetCloneMember(nodeID string) (*cproto.Member, bool) {
	member, found := n.GetProtoMember(nodeID)
	if !found {
		return nil, false
	}

	return member.Clone(), true
}

// UpdateSetting updates a single setting on the local node's member entry
// and notifies OnUpdateMember listeners. The stored member is replaced by a new
// immutable copy. If the local node is not in the member map, the call is ignored.
//
// Backends with a transport layer (nats, etcd) override this method to also
// broadcast the change to other nodes.
func (n *ComponentDefault) UpdateSetting(key, value string) {
	if n.App() == nil {
		return
	}

	nodeID := n.App().NodeID()
	if nodeID == "" {
		return
	}

	n.mutex.Lock()
	updated, found := n.GetCloneMember(nodeID)
	if !found {
		n.mutex.Unlock()
		return
	}

	updated.UpdateSetting(key, value)
	n.memberMap.Store(nodeID, updated)
	n.mutex.Unlock()

	n.notifyUpdateListeners(updated)
}

// UpdateSettings updates multiple settings on the local node's member entry
// and notifies OnUpdateMember listeners once. The stored member is replaced by a
// new immutable copy. If the local node is not in the member map, the call is ignored.
//
// Backends with a transport layer (nats, etcd) override this method to also
// broadcast the change to other nodes.
func (n *ComponentDefault) UpdateSettings(settings map[string]string) {
	if n.App() == nil {
		return
	}

	nodeID := n.App().NodeID()
	if nodeID == "" {
		return
	}

	n.mutex.Lock()
	updated, found := n.GetCloneMember(nodeID)
	if !found {
		n.mutex.Unlock()
		return
	}

	updated.UpdateSettings(settings)
	n.memberMap.Store(nodeID, updated)
	n.mutex.Unlock()

	n.notifyUpdateListeners(updated)
}

// OnAddMember registers a listener that is called after a member is added via AddMember().
// Nil listeners are silently ignored.
func (n *ComponentDefault) OnAddMember(listener cfacade.MemberListener) {
	if listener == nil {
		return
	}

	n.mutex.Lock()
	n.onAddListener = append(n.onAddListener, listener)
	n.mutex.Unlock()
}

// OnUpdateMember registers a listener that is called when an existing member is updated via UpdateMember().
// Nil listeners are silently ignored.
func (n *ComponentDefault) OnUpdateMember(listener cfacade.MemberListener) {
	if listener == nil {
		return
	}

	n.mutex.Lock()
	n.onUpdateListener = append(n.onUpdateListener, listener)
	n.mutex.Unlock()
}

// OnRemoveMember registers a listener that is called after a member is removed via RemoveMember().
// Nil listeners are silently ignored.
func (n *ComponentDefault) OnRemoveMember(listener cfacade.MemberListener) {
	if listener == nil {
		return
	}

	n.mutex.Lock()
	n.onRemoveListener = append(n.onRemoveListener, listener)
	n.mutex.Unlock()
}

// OnConnect registers a listener invoked once when the discovery service first
// becomes available. Nil listeners are silently ignored.
func (n *ComponentDefault) OnConnect(listener cfacade.ConnectListener) {
	if listener == nil {
		return
	}

	n.eventMutex.Lock()
	n.onConnectListener = append(n.onConnectListener, func(app cfacade.IApplication) {
		listener(app)
	})
	n.eventMutex.Unlock()
}

// OnDisconnect registers a listener invoked when a connected discovery service
// becomes unavailable. Nil listeners are silently ignored.
func (n *ComponentDefault) OnDisconnect(listener cfacade.DisconnectListener) {
	if listener == nil {
		return
	}

	n.eventMutex.Lock()
	n.onDisconnectListener = append(n.onDisconnectListener, func(app cfacade.IApplication) {
		listener(app)
	})
	n.eventMutex.Unlock()
}

// OnReconnect registers a listener invoked when the discovery service becomes
// available again after a disconnect. Nil listeners are silently ignored.
func (n *ComponentDefault) OnReconnect(listener cfacade.ReconnectListener) {
	if listener == nil {
		return
	}

	n.eventMutex.Lock()
	n.onReconnectListener = append(n.onReconnectListener, func(app cfacade.IApplication) {
		listener(app)
	})
	n.eventMutex.Unlock()
}

// NotifyConnected reports that the discovery backend is connected/available.
// First connection emits OnConnect; a connection after a disconnect emits
// OnReconnect. Consecutive duplicate reports are ignored.
func (n *ComponentDefault) NotifyConnected() {
	n.eventMutex.Lock()
	var listeners []func(cfacade.IApplication)
	switch n.connState {
	case connStateNeverConnected:
		n.connState = connStateConnected
		listeners = n.onConnectListener
	case connStateDisconnected:
		n.connState = connStateConnected
		listeners = n.onReconnectListener
	default:
		n.eventMutex.Unlock()
		return
	}
	n.eventMutex.Unlock()

	notifyConnectionListeners(n.App(), listeners)
}

// NotifyDisconnected reports that the discovery backend became unavailable.
// Only a connected -> disconnected transition emits OnDisconnect; reports
// before the first connection or consecutive duplicates are ignored.
func (n *ComponentDefault) NotifyDisconnected() {
	n.eventMutex.Lock()
	if n.connState != connStateConnected {
		n.eventMutex.Unlock()
		return
	}
	n.connState = connStateDisconnected
	listeners := n.onDisconnectListener
	n.eventMutex.Unlock()

	notifyConnectionListeners(n.App(), listeners)
}

// notifyConnectionListeners invokes a listener snapshot with panic isolation so
// one faulty listener cannot break discovery processing. Callbacks run without
// holding mutex; a listener registered during a notification does not receive
// the current event.
func notifyConnectionListeners(app cfacade.IApplication, listeners []func(cfacade.IApplication)) {
	for _, listener := range listeners {
		cutils.Try(func() {
			listener(app)
		}, func(errString string) {
			clog.Errorf("Discovery connection listener panic: %s", errString)
		})
	}
}

// AddMember inserts an immutable protobuf member into the local member table.
// If the member already exists, it is left unchanged and add listeners are not
// notified; use UpdateMember to replace an existing member.
func (n *ComponentDefault) AddMember(member *cproto.Member) {
	if member == nil || member.GetNodeID() == "" {
		clog.Warnf("Ignore invalid member: %v", member)
		return
	}

	n.mutex.Lock()
	_, isDuplicate := n.memberMap.LoadOrStore(member.GetNodeID(), member)
	n.mutex.Unlock()

	if isDuplicate {
		clog.Debugf("Duplicate! [member = %s]", member)
		return
	}

	clog.Debugf("Add [member = %s]", member)

	n.notifyAddListeners(member)
}

// UpdateMember replaces a member only when it already exists locally.
// Unknown members are ignored, so a delayed update broadcast cannot resurrect a
// member that was already removed. Returns true when the member was updated.
func (n *ComponentDefault) UpdateMember(member *cproto.Member) bool {
	return n.replaceExistingMember(member, true)
}

// ReplaceMember replaces a member only when it already exists locally, without
// notifying update listeners. Backends that publish their own change events
// (e.g. over a transport layer) use it to keep the local table in sync while
// owning the notification policy.
func (n *ComponentDefault) ReplaceMember(member *cproto.Member) bool {
	return n.replaceExistingMember(member, false)
}

func (n *ComponentDefault) replaceExistingMember(member *cproto.Member, notify bool) bool {
	if member == nil || member.NodeID == "" {
		clog.Warnf("Ignore invalid member: %v", member)
		return false
	}

	n.mutex.Lock()
	_, loaded := n.memberMap.Load(member.NodeID)
	if loaded {
		n.memberMap.Store(member.NodeID, member)
	}
	n.mutex.Unlock()

	if !loaded {
		return false
	}

	if notify {
		n.notifyUpdateListeners(member)
	}

	return true
}

// RemoveMember deletes a member from the local member table by nodeID.
// If the member existed, notifies all onRemoveListener callbacks.
func (n *ComponentDefault) RemoveMember(nodeID string) {
	n.mutex.Lock()
	value, loaded := n.memberMap.LoadAndDelete(nodeID)
	n.mutex.Unlock()

	if !loaded {
		return
	}

	member, ok := value.(cfacade.IMember)
	if !ok {
		return
	}

	clog.Debugf("Remove member. [member = %s]", member)

	n.notifyRemoveListeners(member)
}

// notifyMemberListeners invokes a listener snapshot with panic isolation so one
// faulty listener cannot break discovery processing. Callbacks run without
// holding mutex; a listener may update members or register listeners, and such
// changes are not included in the current notification.
func notifyMemberListeners(listeners []cfacade.MemberListener, member cfacade.IMember) {
	for _, listener := range listeners {
		cutils.Try(func() {
			listener(member)
		}, func(errString string) {
			clog.Errorf("Member listener panic: %s", errString)
		})
	}
}

// notifyAddListeners snapshots the listener header under the read lock and then
// invokes callbacks outside the lock. Appending only writes beyond the old len
// (or into a new backing array), so iterating the old header is race-free.
func (n *ComponentDefault) notifyAddListeners(member cfacade.IMember) {
	n.mutex.RLock()
	listeners := n.onAddListener
	n.mutex.RUnlock()
	notifyMemberListeners(listeners, member)
}

// notifyUpdateListeners snapshots the listener header under the read lock and
// then invokes callbacks outside the lock.
func (n *ComponentDefault) notifyUpdateListeners(member cfacade.IMember) {
	n.mutex.RLock()
	listeners := n.onUpdateListener
	n.mutex.RUnlock()
	notifyMemberListeners(listeners, member)
}

// notifyRemoveListeners snapshots the listener header under the read lock and
// then invokes callbacks outside the lock.
func (n *ComponentDefault) notifyRemoveListeners(member cfacade.IMember) {
	n.mutex.RLock()
	listeners := n.onRemoveListener
	n.mutex.RUnlock()
	notifyMemberListeners(listeners, member)
}
