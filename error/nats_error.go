package cherryError

import "fmt"

// NATSConnNilError reports an operation on a nil NATS connection.
type NATSConnNilError struct {
	Name      string
	Operation string
	Subject   string
	Queue     string
}

func (e *NATSConnNilError) Error() string {
	return fmt.Sprintf("NATS connection is nil. [name = %s, operation = %s, subject = %s, queue = %s]",
		e.Name,
		e.Operation,
		e.Subject,
		e.Queue,
	)
}

// NATSReplySubjectEmptyError reports that SubscribeReply has not been called
// before issuing a synchronous request.
type NATSReplySubjectEmptyError struct {
	Name string
}

func (e *NATSReplySubjectEmptyError) Error() string {
	return fmt.Sprintf("NATS reply subject is empty, call SubscribeReply first. [name = %s]", e.Name)
}

// NATSSubscribeError reports a failed NATS subscribe. The underlying error is
// reachable through Unwrap/errors.Is/errors.As.
type NATSSubscribeError struct {
	Name    string
	Subject string
	Queue   string
	Err     error
}

func (e *NATSSubscribeError) Error() string {
	return fmt.Sprintf("NATS subscribe failed. [name = %s, subject = %s, queue = %s, err = %v]",
		e.Name,
		e.Subject,
		e.Queue,
		e.Err,
	)
}

func (e *NATSSubscribeError) Unwrap() error {
	return e.Err
}

// natsRequestContext holds the shared context of NATS publish/request errors.
// It is embedded so fields stay directly accessible (e.g. e.Name, e.Err)
// while formatting and Unwrap are shared.
type natsRequestContext struct {
	Name    string
	Subject string
	ReqID   string
	Err     error
}

func (e *natsRequestContext) format() string {
	return fmt.Sprintf("name = %s, subject = %s, reqID = %s, err = %v",
		e.Name,
		e.Subject,
		e.ReqID,
		e.Err,
	)
}

func (e *natsRequestContext) Unwrap() error {
	return e.Err
}

// NATSPublishError reports a failed NATS publish. The underlying error is
// reachable through Unwrap/errors.Is/errors.As.
type NATSPublishError struct {
	natsRequestContext
}

func (e *NATSPublishError) Error() string {
	return fmt.Sprintf("NATS publish failed. [%s]", e.format())
}

// NATSRequestError reports a failed NATS request. The underlying error is
// reachable through Unwrap/errors.Is/errors.As.
type NATSRequestError struct {
	natsRequestContext
}

func (e *NATSRequestError) Error() string {
	return fmt.Sprintf("NATS request failed. [%s]", e.format())
}

// NATSRequestTimeoutError reports a synchronous NATS request timeout.
type NATSRequestTimeoutError struct {
	Name    string
	Subject string
	ReqID   string
}

func (e *NATSRequestTimeoutError) Error() string {
	return fmt.Sprintf("NATS request timeout. [name = %s, subject = %s, reqID = %s]",
		e.Name,
		e.Subject,
		e.ReqID,
	)
}

// NewNATSConnNilError creates a NATSConnNilError.
func NewNATSConnNilError(name, operation, subject, queue string) error {
	return &NATSConnNilError{Name: name, Operation: operation, Subject: subject, Queue: queue}
}

// NewNATSReplySubjectEmptyError creates a NATSReplySubjectEmptyError.
func NewNATSReplySubjectEmptyError(name string) error {
	return &NATSReplySubjectEmptyError{Name: name}
}

// NewNATSSubscribeError creates a NATSSubscribeError.
func NewNATSSubscribeError(name, subject, queue string, err error) error {
	return &NATSSubscribeError{Name: name, Subject: subject, Queue: queue, Err: err}
}

// NewNATSPublishError creates a NATSPublishError.
func NewNATSPublishError(name, subject, reqID string, err error) error {
	return &NATSPublishError{natsRequestContext{Name: name, Subject: subject, ReqID: reqID, Err: err}}
}

// NewNATSRequestError creates a NATSRequestError.
func NewNATSRequestError(name, subject, reqID string, err error) error {
	return &NATSRequestError{natsRequestContext{Name: name, Subject: subject, ReqID: reqID, Err: err}}
}

// NewNATSRequestTimeoutError creates a NATSRequestTimeoutError.
func NewNATSRequestTimeoutError(name, subject, reqID string) error {
	return &NATSRequestTimeoutError{Name: name, Subject: subject, ReqID: reqID}
}
