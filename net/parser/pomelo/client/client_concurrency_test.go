package pomeloClient

import (
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pomeloMessage "github.com/cherry-game/cherry/net/parser/pomelo/message"
)

// fakeConn is a minimal net.Conn that counts Close calls.
type fakeConn struct {
	net.Conn
	closeCount atomic.Int32
}

func (p *fakeConn) Close() error {
	p.closeCount.Add(1)
	return nil
}

func (p *fakeConn) Write(b []byte) (int, error) {
	return len(b), nil
}

func isChanClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestDisconnectConcurrentAndIdempotent(t *testing.T) {
	client := New()
	conn := &fakeConn{}
	client.conn = conn
	client.connected.Store(true)

	const goroutines = 16
	const callsPerGoroutine = 8

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < callsPerGoroutine; j++ {
				client.Disconnect()
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := conn.closeCount.Load(); got != 1 {
		t.Fatalf("conn should be closed exactly once, got %d", got)
	}
	if !isChanClosed(client.closeChan) {
		t.Fatal("closeChan should be closed")
	}
	if client.IsConnected() {
		t.Fatal("client should not be connected after Disconnect")
	}

	// Calling Disconnect again must be a no-op.
	client.Disconnect()
	if got := conn.closeCount.Load(); got != 1 {
		t.Fatalf("conn should still be closed once, got %d", got)
	}
}

func TestDisconnectWhenNotConnected(t *testing.T) {
	client := New()
	conn := &fakeConn{}
	client.conn = conn

	client.Disconnect()

	if got := conn.closeCount.Load(); got != 0 {
		t.Fatalf("conn should not be closed when not connected, got %d", got)
	}
	if isChanClosed(client.closeChan) {
		t.Fatal("closeChan should not be closed when not connected")
	}

	// Nil conn must not panic when connected.
	nilConnClient := New()
	nilConnClient.connected.Store(true)
	nilConnClient.Disconnect()
	if !isChanClosed(nilConnClient.closeChan) {
		t.Fatal("closeChan should be closed for connected client with nil conn")
	}
}

func TestIsConnectedConcurrentWithDisconnect(t *testing.T) {
	client := New()
	client.conn = &fakeConn{}
	client.connected.Store(true)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 2000; j++ {
				_ = client.IsConnected()
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			client.Disconnect()
			for j := 0; j < 2000; j++ {
				_ = client.IsConnected()
			}
		}()
	}
	close(start)
	wg.Wait()

	if client.IsConnected() {
		t.Fatal("client should be disconnected")
	}
}

func TestRequestRegistersPendingBeforeSend(t *testing.T) {
	client := New(WithRequestTimeout(50 * time.Millisecond))
	// Unbuffered channel with no receiver blocks Request in the send phase.
	client.chWrite = make(chan []byte)

	done := make(chan error, 1)
	go func() {
		_, err := client.Request("test.route", []byte("{}"))
		done <- err
	}()

	// The pending entry must be visible while Request is still blocked sending.
	var entry interface{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, ok := client.responseMaps.Load(uint(1)); ok {
			entry = v
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pending response entry was not registered before send")
		}
		time.Sleep(time.Millisecond)
	}

	if _, ok := entry.(*RequestContext); !ok {
		t.Fatalf("unexpected pending entry type: %T", entry)
	}

	// Release the blocked send so Request can wait for the response/timeout.
	select {
	case <-client.chWrite:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not reach send phase")
	}

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "time out") {
			t.Fatalf("expected timeout error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Request did not return after timeout")
	}

	if _, ok := client.responseMaps.Load(uint(1)); ok {
		t.Fatal("pending response entry should be removed after timeout")
	}
}

func TestProcessMessageAfterRequestContextClose(t *testing.T) {
	client := New()
	ctx := NewRequestContext(time.Minute)
	client.responseMaps.Store(uint(1), &ctx)
	ctx.Close() // simulate timeout cleanup before a late response arrives

	msg := &pomeloMessage.Message{Type: pomeloMessage.Response, ID: 1, Data: []byte("late")}
	client.processMessage(msg)

	select {
	case got := <-ctx.Chan:
		if got != msg {
			t.Fatalf("unexpected late response: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("late response was not delivered to the request context")
	}

	if _, ok := client.responseMaps.Load(uint(1)); ok {
		t.Fatal("pending response entry should be consumed by processMessage")
	}
}

func TestProcessMessageConcurrentWithRequestContextClose(t *testing.T) {
	const iterations = 64
	for i := 0; i < iterations; i++ {
		client := New()
		ctx := NewRequestContext(time.Minute)
		id := uint(i + 1)
		client.responseMaps.Store(id, &ctx)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			ctx.Close()
		}()
		go func() {
			defer wg.Done()
			client.processMessage(&pomeloMessage.Message{
				Type: pomeloMessage.Response,
				ID:   id,
				Data: []byte("late"),
			})
		}()
		wg.Wait()
	}
}

func TestRequestSendFailureCleansPending(t *testing.T) {
	client := New(WithRequestTimeout(time.Minute))
	// Protobuf serializer rejects string values with a marshal error.
	_, err := client.Request("test.route", "invalid")
	if err == nil {
		t.Fatal("expected send failure error")
	}

	found := false
	client.responseMaps.Range(func(key, value interface{}) bool {
		found = true
		return false
	})
	if found {
		t.Fatal("pending response entry should be removed after send failure")
	}
}
