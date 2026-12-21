package simple

import (
	"sync"

	cerr "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
)

var (
	// agentMu guards sidAgentMap and uidSIDMap. It keeps the two maps and the
	// per-agent uid consistent across Bind/Unbind transactions.
	agentMu     sync.RWMutex
	sidAgentMap = make(map[cfacade.SID]*Agent)      // sid → *Agent
	uidSIDMap   = make(map[cfacade.UID]cfacade.SID) // uid → sid
)

// BindSID registers an agent in the sid lookup map.
func BindSID(agent *Agent) {
	agentMu.Lock()
	sidAgentMap[agent.SID()] = agent
	agentMu.Unlock()
}

// Bind associates a uid with an existing sid. A sid is unique to one
// connection/Agent and is not rebound to a different uid; duplicate login is a
// different sid binding the same uid.
// Returns any previously bound agent for the same uid (duplicate login).
func Bind(sid cfacade.SID, uid cfacade.UID) (*Agent, error) {
	if sid == "" {
		return nil, cerr.Errorf("[sid = %s] less than 1.", sid)
	}
	if uid < 1 {
		return nil, cerr.Errorf("[uid = %d] less than 1.", uid)
	}

	agentMu.Lock()
	defer agentMu.Unlock()

	agent, found := sidAgentMap[sid]
	if !found {
		return nil, cerr.Errorf("[sid = %s] does not exist.", sid)
	}

	var oldAgent *Agent
	if oldSID, found := uidSIDMap[uid]; found && oldSID != sid {
		oldAgent = sidAgentMap[oldSID]
	}

	agent.SetUID(uid)
	uidSIDMap[uid] = sid

	return oldAgent, nil
}

// Unbind removes the sid→agent mapping and cleans up the uid→sid entry
// if it still points to this sid.
func Unbind(sid cfacade.SID) {
	var found bool

	agentMu.Lock()
	agent, ok := sidAgentMap[sid]
	if ok {
		delete(sidAgentMap, sid)
		if nowSID, ok := uidSIDMap[agent.UID()]; ok && nowSID == sid {
			delete(uidSIDMap, agent.UID())
		}
		found = true
	}
	agentMu.Unlock()

	if !found {
		return
	}

	clog.Debugf("Unbind agent. sid = %s", sid)
}

// GetAgentWithSID looks up an agent by session id.
func GetAgentWithSID(sid cfacade.SID) (*Agent, bool) {
	agentMu.RLock()
	agent, found := sidAgentMap[sid]
	agentMu.RUnlock()

	return agent, found
}

// GetAgentWithUID looks up an agent by user id.
func GetAgentWithUID(uid cfacade.UID) (*Agent, bool) {
	if uid < 1 {
		return nil, false
	}

	agentMu.RLock()
	defer agentMu.RUnlock()

	sid, found := uidSIDMap[uid]
	if !found {
		return nil, false
	}

	agent, found := sidAgentMap[sid]
	return agent, found
}

// GetAgent resolves an agent by sid first, falling back to uid.
func GetAgent(sid string, uid cfacade.UID) (*Agent, bool) {
	if sid != "" {
		return GetAgentWithSID(sid)
	}
	if uid > 0 {
		return GetAgentWithUID(uid)
	}
	return nil, false
}

// GetSID returns the session id bound to the given user id.
func GetSID(uid int64) (cfacade.SID, bool) {
	agentMu.RLock()
	sid, found := uidSIDMap[uid]
	agentMu.RUnlock()

	return sid, found
}

// ForeachAgent iterates over all connected agents. The callback runs without
// holding the lock and may call other registration APIs.
func ForeachAgent(fn func(a *Agent)) {
	agentMu.RLock()
	agents := make([]*Agent, 0, len(sidAgentMap))
	for _, agent := range sidAgentMap {
		agents = append(agents, agent)
	}
	agentMu.RUnlock()

	for _, agent := range agents {
		fn(agent)
	}
}

// Count returns the total number of connected agents.
func Count() int {
	agentMu.RLock()
	count := len(sidAgentMap)
	agentMu.RUnlock()

	return count
}
