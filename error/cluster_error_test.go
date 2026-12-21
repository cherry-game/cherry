package cherryError

import (
	"errors"
	"testing"
)

func TestClusterRequestError_AsAndUnwrap(t *testing.T) {
	cause := errors.New("nats down")
	var err error = &ClusterRequestError{
		clusterContext: clusterContext{
			NodeID:   "node-1",
			NodeType: "game",
			Subject:  "subject-1",
			Source:   "src.actor",
			Target:   "dst.actor",
			FuncName: "ping",
			Err:      cause,
		},
	}

	var reqErr *ClusterRequestError
	if !errors.As(err, &reqErr) {
		t.Fatal("errors.As failed for ClusterRequestError")
	}
	if reqErr.NodeID != "node-1" || reqErr.NodeType != "game" || reqErr.Subject != "subject-1" ||
		reqErr.Source != "src.actor" || reqErr.Target != "dst.actor" || reqErr.FuncName != "ping" {
		t.Fatalf("unexpected error fields: %+v", reqErr)
	}
	if !errors.Is(err, cause) {
		t.Fatal("errors.Is should match wrapped cause")
	}

	wrapped := &ClusterMarshalError{clusterContext: clusterContext{NodeID: "node-1", Err: cause}}
	if !errors.Is(wrapped, cause) {
		t.Fatal("errors.Is should match wrapped cause")
	}
}

func TestClusterTypedErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "node not found", err: &ClusterNodeNotFoundError{NodeID: "node-1"}},
		{name: "node type nil", err: &ClusterNodeTypeIsNilError{}},
		{name: "node type not found", err: &ClusterNodeTypeNotFoundError{NodeType: "game"}},
		{name: "publish", err: &ClusterPublishError{clusterContext: clusterContext{NodeID: "node-1", Err: errors.New("publish")}}},
		{name: "unmarshal", err: &ClusterUnmarshalError{clusterContext: clusterContext{NodeID: "node-1", Err: errors.New("unmarshal")}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Error() == "" {
				t.Fatal("Error() should not be empty")
			}
		})
	}
}
