package pomeloPacket

import (
	"net"
	"testing"
)

func TestEncodeRespectsMaxPacketSize(t *testing.T) {
	if _, err := Encode(Data, []byte("12345"), 4); err == nil {
		t.Fatal("expected PacketSizeExceed")
	}

	if _, err := Encode(Data, []byte("1234"), 4); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseHeaderRespectsMaxPacketSize(t *testing.T) {
	header := []byte{Data, 0, 0, 5}

	if _, err := ParseHeader(header, 4); err == nil {
		t.Fatal("expected PacketSizeExceed")
	}

	size, err := ParseHeader(header, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if size != 5 {
		t.Fatalf("size = %d, want 5", size)
	}
}

func TestReadRespectsMaxPacketSize(t *testing.T) {
	pkg, err := Encode(Data, []byte("hello"), DefaultMaxPacketSize)
	if err != nil {
		t.Fatalf("encode failed: %v", err)
	}

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	go func() {
		_, _ = client.Write(pkg)
		_ = client.Close()
	}()

	_, isBreak, err := Read(server, 4)
	if err == nil {
		t.Fatal("expected PacketSizeExceed")
	}
	if !isBreak {
		t.Fatal("expected break=true on read error")
	}
}
