package pomeloClient

import (
	"testing"
	"time"
)

func TestNewClientDefaults(t *testing.T) {
	client := New()
	if client.TagName != "client" {
		t.Fatalf("unexpected TagName: %q", client.TagName)
	}
	if client.IsConnected() {
		t.Fatal("new client should not be connected")
	}
	if client.serializer == nil {
		t.Fatal("serializer should not be nil")
	}
	if client.requestTimeout != 10*time.Second {
		t.Fatalf("unexpected requestTimeout: %v", client.requestTimeout)
	}
}
