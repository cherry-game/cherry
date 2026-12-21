package cherryError

import "fmt"

// ClusterNodeNotFoundError reports that the target node is missing from
// discovery. Match it with errors.As(*ClusterNodeNotFoundError).
type ClusterNodeNotFoundError struct {
	NodeID   string
	Source   string
	Target   string
	FuncName string
}

func (e *ClusterNodeNotFoundError) Error() string {
	return fmt.Sprintf("Node not found in discovery. [nodeID = %s, source = %s, target = %s, funcName = %s]",
		e.NodeID,
		e.Source,
		e.Target,
		e.FuncName,
	)
}

// ClusterNodeTypeIsNilError reports an empty target node type.
type ClusterNodeTypeIsNilError struct {
	NodeType string
}

func (e *ClusterNodeTypeIsNilError) Error() string {
	return fmt.Sprintf("Cluster node type is nil. [nodeType = %s]", e.NodeType)
}

// ClusterNodeTypeNotFoundError reports that no member exists for the target
// node type.
type ClusterNodeTypeNotFoundError struct {
	NodeType string
}

func (e *ClusterNodeTypeNotFoundError) Error() string {
	return fmt.Sprintf("Cluster node type member not found. [nodeType = %s]", e.NodeType)
}

// clusterContext holds the shared context of cluster transport errors. It is
// embedded in the typed errors below so their fields stay directly accessible
// (e.g. e.NodeID, e.Err) while formatting and Unwrap are shared.
type clusterContext struct {
	NodeID   string
	NodeType string
	Subject  string
	Source   string
	Target   string
	FuncName string
	Err      error
}

func (e *clusterContext) format() string {
	return fmt.Sprintf("nodeID = %s, nodeType = %s, subject = %s, source = %s, target = %s, funcName = %s, err = %v",
		e.NodeID,
		e.NodeType,
		e.Subject,
		e.Source,
		e.Target,
		e.FuncName,
		e.Err,
	)
}

func (e *clusterContext) Unwrap() error {
	return e.Err
}

// ClusterMarshalError reports a failed cluster packet marshal. The underlying
// error is reachable through Unwrap/errors.Is/errors.As.
type ClusterMarshalError struct {
	clusterContext
}

func (e *ClusterMarshalError) Error() string {
	return fmt.Sprintf("Cluster packet marshal failed. [%s]", e.format())
}

// ClusterUnmarshalError reports a failed cluster packet or response unmarshal.
type ClusterUnmarshalError struct {
	clusterContext
}

func (e *ClusterUnmarshalError) Error() string {
	return fmt.Sprintf("Cluster unmarshal failed. [%s]", e.format())
}

// ClusterPublishError reports a failed cluster publish. The underlying error
// is reachable through Unwrap/errors.Is/errors.As.
type ClusterPublishError struct {
	clusterContext
}

func (e *ClusterPublishError) Error() string {
	return fmt.Sprintf("Cluster publish failed. [%s]", e.format())
}

// ClusterRequestError reports a failed cluster request. The underlying error
// (e.g. NATSRequestTimeoutError) is reachable through Unwrap/errors.Is/errors.As.
type ClusterRequestError struct {
	clusterContext
}

func (e *ClusterRequestError) Error() string {
	return fmt.Sprintf("Cluster request failed. [%s]", e.format())
}

// NewClusterNodeNotFoundError creates a ClusterNodeNotFoundError.
func NewClusterNodeNotFoundError(nodeID, source, target, funcName string) error {
	return &ClusterNodeNotFoundError{NodeID: nodeID, Source: source, Target: target, FuncName: funcName}
}

// NewClusterNodeTypeIsNilError creates a ClusterNodeTypeIsNilError.
func NewClusterNodeTypeIsNilError(nodeType string) error {
	return &ClusterNodeTypeIsNilError{NodeType: nodeType}
}

// NewClusterNodeTypeNotFoundError creates a ClusterNodeTypeNotFoundError.
func NewClusterNodeTypeNotFoundError(nodeType string) error {
	return &ClusterNodeTypeNotFoundError{NodeType: nodeType}
}

// NewClusterMarshalError creates a ClusterMarshalError.
func NewClusterMarshalError(nodeID, nodeType, subject, source, target, funcName string, err error) error {
	return &ClusterMarshalError{clusterContext{
		NodeID: nodeID, NodeType: nodeType, Subject: subject,
		Source: source, Target: target, FuncName: funcName, Err: err,
	}}
}

// NewClusterUnmarshalError creates a ClusterUnmarshalError.
func NewClusterUnmarshalError(nodeID, nodeType, subject, source, target, funcName string, err error) error {
	return &ClusterUnmarshalError{clusterContext{
		NodeID: nodeID, NodeType: nodeType, Subject: subject,
		Source: source, Target: target, FuncName: funcName, Err: err,
	}}
}

// NewClusterPublishError creates a ClusterPublishError.
func NewClusterPublishError(nodeID, nodeType, subject, source, target, funcName string, err error) error {
	return &ClusterPublishError{clusterContext{
		NodeID: nodeID, NodeType: nodeType, Subject: subject,
		Source: source, Target: target, FuncName: funcName, Err: err,
	}}
}

// NewClusterRequestError creates a ClusterRequestError.
func NewClusterRequestError(nodeID, nodeType, subject, source, target, funcName string, err error) error {
	return &ClusterRequestError{clusterContext{
		NodeID: nodeID, NodeType: nodeType, Subject: subject,
		Source: source, Target: target, FuncName: funcName, Err: err,
	}}
}
