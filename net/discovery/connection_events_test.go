package cherryDiscovery

import (
	"sync"
	"testing"

	cfacade "github.com/cherry-game/cherry/facade"
	"github.com/nats-io/nats.go"
)

func assertEventSequence(t *testing.T, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("event count mismatch: expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d mismatch: expected %v, got %v", i, want, got)
		}
	}
}

// TestConnectionEvents_StateTransitions verifies first connect, disconnect,
// reconnect mapping, duplicate suppression, and ignored reports before the
// first connection.
func TestConnectionEvents_StateTransitions(t *testing.T) {
	d := &ComponentDefault{}
	var events []string
	d.OnConnect(func(cfacade.IApplication) { events = append(events, "connect") })
	d.OnDisconnect(func(cfacade.IApplication) { events = append(events, "disconnect") })
	d.OnReconnect(func(cfacade.IApplication) { events = append(events, "reconnect") })

	d.NotifyDisconnected() // before first connection: ignored
	d.NotifyConnected()
	d.NotifyConnected() // duplicate
	d.NotifyDisconnected()
	d.NotifyDisconnected() // duplicate
	d.NotifyConnected()
	d.NotifyConnected() // duplicate

	assertEventSequence(t, events, []string{"connect", "disconnect", "reconnect"})
}

// TestConnectionEvents_NilListeners verifies nil listeners are ignored.
func TestConnectionEvents_NilListeners(t *testing.T) {
	d := &ComponentDefault{}
	d.OnConnect(nil)
	d.OnDisconnect(nil)
	d.OnReconnect(nil)

	d.NotifyConnected()
	d.NotifyDisconnected()
	d.NotifyConnected()
}

// TestConnectionEvents_ListenerPanicDoesNotStopOthers verifies one panicking
// listener does not prevent later listeners from running.
func TestConnectionEvents_ListenerPanicDoesNotStopOthers(t *testing.T) {
	d := &ComponentDefault{}
	called := false
	d.OnConnect(func(cfacade.IApplication) { panic("boom") })
	d.OnConnect(func(cfacade.IApplication) { called = true })

	d.NotifyConnected()

	if !called {
		t.Fatal("second listener was not called after a panicking listener")
	}
}

// TestConnectionEvents_ListenerRegisteredDuringNotifyNotCalled verifies a
// listener registered during a notification does not receive the current event
// but receives later events.
func TestConnectionEvents_ListenerRegisteredDuringNotifyNotCalled(t *testing.T) {
	d := &ComponentDefault{}
	laterCalled := false
	d.OnDisconnect(func(cfacade.IApplication) {
		d.OnDisconnect(func(cfacade.IApplication) { laterCalled = true })
	})

	d.NotifyConnected()
	d.NotifyDisconnected()
	if laterCalled {
		t.Fatal("listener registered during notification must not receive the current event")
	}

	d.NotifyConnected()
	d.NotifyDisconnected()
	if !laterCalled {
		t.Fatal("listener registered during notification should receive later events")
	}
}

// TestConnectionEvents_Concurrent verifies concurrent listener registration and
// connection reports are race-free.
func TestConnectionEvents_Concurrent(t *testing.T) {
	d := &ComponentDefault{}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				d.OnConnect(func(cfacade.IApplication) {})
				d.OnDisconnect(func(cfacade.IApplication) {})
				d.OnReconnect(func(cfacade.IApplication) {})
				d.NotifyConnected()
				d.NotifyDisconnected()
			}
		}()
	}
	wg.Wait()
}

// TestComponentDefault_OnRunningNotifiesConnect verifies the default discovery
// reports its first connection when the application enters running state.
func TestComponentDefault_OnRunningNotifiesConnect(t *testing.T) {
	d := &ComponentDefault{}
	count := 0
	d.OnConnect(func(cfacade.IApplication) { count++ })

	d.OnRunning()
	if count != 1 {
		t.Fatalf("expected OnConnect once, got %d", count)
	}

	d.OnRunning() // duplicate report ignored
	if count != 1 {
		t.Fatalf("expected OnConnect to stay once, got %d", count)
	}
}

// TestComponentMaster_ServerConnectionEvents verifies server role reports:
// disconnect before first connect and events after OnStop are suppressed.
func TestComponentMaster_ServerConnectionEvents(t *testing.T) {
	m := newTestComponentMaster("master-1", "master-1")
	var events []string
	m.OnConnect(func(cfacade.IApplication) { events = append(events, "connect") })
	m.OnDisconnect(func(cfacade.IApplication) { events = append(events, "disconnect") })
	m.OnReconnect(func(cfacade.IApplication) { events = append(events, "reconnect") })

	m.handleNatsDisconnect() // before first connection: ignored
	m.NotifyConnected()      // simulates OnRunning after NATS connect
	m.handleNatsDisconnect()
	m.handleNatsReconnect()
	m.handleNatsDisconnect()

	m.stopping.Store(true)
	m.handleNatsReconnect()
	m.handleNatsDisconnect()

	assertEventSequence(t, events, []string{"connect", "disconnect", "reconnect", "disconnect"})
}

// TestComponentMaster_ClientConnectionEvents verifies client role reports:
// registration -> connect, NATS disconnect -> disconnect, server_offline ->
// disconnect, re-registration -> reconnect, kicked -> disconnect.
func TestComponentMaster_ClientConnectionEvents(t *testing.T) {
	m := newTestComponentMaster("client-1", "master-1")
	c := asClient(t, m)
	cluster := &mockCluster{}
	m.App().(*mockApp).cluster = cluster

	var events []string
	m.OnConnect(func(cfacade.IApplication) { events = append(events, "connect") })
	m.OnDisconnect(func(cfacade.IApplication) { events = append(events, "disconnect") })
	m.OnReconnect(func(cfacade.IApplication) { events = append(events, "reconnect") })

	c.setRegistered(true)
	c.setRegistered(true) // duplicate ignored
	m.handleNatsDisconnect()
	m.handleNatsReconnect() // client waits for the re-registration snapshot
	c.setRegistered(true)

	c.handleServerOffline(&nats.Msg{Header: nats.Header{}})
	c.setRegistered(true)

	c.instanceID = "inst-1"
	c.handleKickAction(&nats.Msg{Header: nats.Header{
		targetHeader:   []string{"client-1"},
		instanceHeader: []string{"inst-1"},
	}})

	assertEventSequence(t, events, []string{
		"connect", "disconnect", "reconnect",
		"disconnect", "reconnect",
		"disconnect",
	})
	if cluster.closeCalls.Load() != 1 {
		t.Fatalf("expected cluster Close called once after kick, got %d", cluster.closeCalls.Load())
	}
}
