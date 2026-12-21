package cherryMessage

import (
	"testing"

	cproto "github.com/cherry-game/cherry/net/proto"
)

func TestGetMessage(t *testing.T) {
	m := GetMessage()
	if m.BuildTime <= 0 {
		t.Fatalf("BuildTime = %d, want > 0", m.BuildTime)
	}
	if m.Source != "" || m.Target != "" || m.FuncName != "" {
		t.Fatalf("new message should have empty routing fields: %+v", m)
	}
	if m.Args != nil || m.Session != nil || m.ChanResult != nil {
		t.Fatalf("new message should have zero payload fields: %+v", m)
	}
}

func TestMessageTargetPath(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantNil bool
		childID string
		isChild bool
	}{
		{name: "parent", path: "node-1.actor-1", childID: "", isChild: false},
		{name: "child", path: "node-1.actor-1.child-1", childID: "child-1", isChild: true},
		{name: "empty", path: "", wantNil: true},
		{name: "one segment", path: "invalid", wantNil: true},
		{name: "too many segments", path: "a.b.c.d", wantNil: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := GetMessage()
			m.Target = tt.path

			path := m.TargetPath()
			if tt.wantNil {
				if path != nil {
					t.Fatalf("TargetPath() = %+v, want nil", path)
				}
				return
			}
			if path == nil {
				t.Fatal("TargetPath() = nil, want non-nil")
			}
			if path.ChildID != tt.childID {
				t.Fatalf("ChildID = %q, want %q", path.ChildID, tt.childID)
			}
			if path.IsChild() != tt.isChild {
				t.Fatalf("IsChild() = %v, want %v", path.IsChild(), tt.isChild)
			}
			if path.IsParent() == tt.isChild {
				t.Fatalf("IsParent() = %v, want %v", path.IsParent(), !tt.isChild)
			}
			if path.String() != tt.path {
				t.Fatalf("String() = %q, want %q", path.String(), tt.path)
			}
			if cached := m.TargetPath(); cached != path {
				t.Fatal("TargetPath() should reuse the cached result")
			}
		})
	}
}

func TestMessageClone(t *testing.T) {
	payload := &struct{ Value string }{Value: "payload"}
	session := &cproto.Session{Uid: 42, Data: map[string]string{"k": "v"}}
	ch := make(chan interface{}, 1)

	original := GetMessage()
	original.BuildTime = 12345
	original.Source = "node-1.source"
	original.Target = "node-2.target"
	original.FuncName = "ping"
	original.Args = payload
	original.Session = session
	original.ReqID = "req-1"
	original.Reply = "reply-1"
	original.ChanResult = ch

	clone := original.Clone()
	if clone == original {
		t.Fatal("Clone() should return a new Message")
	}
	if clone.BuildTime != original.BuildTime ||
		clone.Source != original.Source ||
		clone.Target != original.Target ||
		clone.FuncName != original.FuncName ||
		clone.ReqID != original.ReqID ||
		clone.Reply != original.Reply {
		t.Fatalf("Clone() did not copy scalar fields: clone=%+v original=%+v", clone, original)
	}
	if clone.Args != original.Args {
		t.Fatal("Clone() should share Args")
	}
	if clone.Session != original.Session {
		t.Fatal("Clone() should share Session")
	}
	if clone.ChanResult != original.ChanResult {
		t.Fatal("Clone() should share ChanResult")
	}

	clone.Source = "changed"
	if original.Source != "node-1.source" {
		t.Fatal("mutating clone scalar fields must not affect original")
	}
}

func TestMessageTargetPath_CacheNotSharedBetweenClones(t *testing.T) {
	original := GetMessage()
	original.Target = "node-1.actor-1"
	originalPath := original.TargetPath()
	if originalPath == nil {
		t.Fatal("original TargetPath() = nil")
	}

	clone := original.Clone()
	clonePath := clone.TargetPath()
	if clonePath == nil {
		t.Fatal("clone TargetPath() = nil")
	}
	if clonePath == originalPath {
		t.Fatal("Clone() should not share the cached TargetPath")
	}
}
