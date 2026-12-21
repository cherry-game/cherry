package cherryCodec

import (
	"testing"

	cfacade "github.com/cherry-game/cherry/facade"
	cmessage "github.com/cherry-game/cherry/net/message"
	cproto "github.com/cherry-game/cherry/net/proto"
)

var _ cfacade.IMessageCodec = (*ProtobufCodec)(nil)

func TestProtobufCodec_Name(t *testing.T) {
	if name := NewProtobufCodec().Name(); name != "protobuf" {
		t.Fatalf("Name() = %q, want protobuf", name)
	}
}

func TestProtobufCodec_Roundtrip(t *testing.T) {
	codec := NewProtobufCodec()
	msg := cmessage.GetMessage()
	msg.BuildTime = 123456
	msg.Source = "game-1.player-100"
	msg.Target = "map-1.player-100"
	msg.FuncName = "enter"
	msg.Args = []byte(`{"id":100}`)
	msg.Session = &cproto.Session{
		Sid:        "sid-1",
		Uid:        100,
		AgentPath:  "gate-1.agent-1",
		Ip:         "127.0.0.1",
		Mid:        7,
		FromNodeID: "gate-1",
		Data:       map[string]string{"player_id": "100"},
	}

	data, err := codec.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	restored := cmessage.GetMessage()
	if err := codec.Unmarshal(data, restored); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	if restored.BuildTime != msg.BuildTime {
		t.Fatalf("BuildTime = %d, want %d", restored.BuildTime, msg.BuildTime)
	}
	if restored.Source != msg.Source {
		t.Fatalf("Source = %q, want %q", restored.Source, msg.Source)
	}
	if restored.Target != msg.Target {
		t.Fatalf("Target = %q, want %q", restored.Target, msg.Target)
	}
	if restored.FuncName != msg.FuncName {
		t.Fatalf("FuncName = %q, want %q", restored.FuncName, msg.FuncName)
	}
	if string(restored.Args.([]byte)) != string(msg.Args.([]byte)) {
		t.Fatalf("Args = %q, want %q", restored.Args, msg.Args)
	}

	session := restored.Session
	if session == nil {
		t.Fatal("Session = nil, want *cproto.Session")
	}
	if session.Sid != "sid-1" || session.Uid != 100 || session.AgentPath != "gate-1.agent-1" ||
		session.Ip != "127.0.0.1" || session.Mid != 7 || session.FromNodeID != "gate-1" ||
		session.Data["player_id"] != "100" {
		t.Fatalf("Session roundtrip mismatch: %+v", session)
	}
}

func TestProtobufCodec_NilSession(t *testing.T) {
	codec := NewProtobufCodec()
	msg := cmessage.GetMessage()
	msg.Target = "node-1.actor-1"
	msg.FuncName = "ping"

	data, err := codec.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	restored := cmessage.GetMessage()
	if err := codec.Unmarshal(data, restored); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if restored.Session != nil {
		t.Fatalf("Session = %#v, want nil", restored.Session)
	}
}
