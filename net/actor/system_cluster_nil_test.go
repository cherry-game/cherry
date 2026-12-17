package cherryActor

import (
	"testing"

	ccode "github.com/cherry-game/cherry/code"
	cfacade "github.com/cherry-game/cherry/facade"
)

// clusterNilTestApp provides a fixed node ID and a nil Cluster, mimicking
// standalone mode where no cluster component is registered.
type clusterNilTestApp struct {
	cfacade.IApplication
}

func (*clusterNilTestApp) NodeID() string            { return "node1" }
func (*clusterNilTestApp) Cluster() cfacade.ICluster { return nil }

// Cross-node Call must fail with ActorPublishRemoteError instead of panicking
// when Cluster is nil.
func TestCallCrossNodeNilCluster(t *testing.T) {
	system := NewSystem()
	system.Set(&clusterNilTestApp{})

	if code := system.Call("node1.actorA", "node2.actorB", "fn", nil); code != ccode.ActorPublishRemoteError {
		t.Fatalf("Call code = %d, want %d", code, ccode.ActorPublishRemoteError)
	}
}

// Cross-node CallWait must fail with RPCRemoteExecuteError instead of panicking
// when Cluster is nil.
func TestCallWaitCrossNodeNilCluster(t *testing.T) {
	system := NewSystem()
	system.Set(&clusterNilTestApp{})

	if code := system.CallWait("node1.actorA", "node2.actorB", "fn", nil, nil); code != ccode.RPCRemoteExecuteError {
		t.Fatalf("CallWait code = %d, want %d", code, ccode.RPCRemoteExecuteError)
	}
}

// CallType must fail with ActorPublishRemoteError instead of panicking when
// Cluster is nil.
func TestCallTypeNilCluster(t *testing.T) {
	system := NewSystem()
	system.Set(&clusterNilTestApp{})

	if code := system.CallType("game", "actorB", "fn", nil); code != ccode.ActorPublishRemoteError {
		t.Fatalf("CallType code = %d, want %d", code, ccode.ActorPublishRemoteError)
	}
}
