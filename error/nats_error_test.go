package cherryError

import (
	"errors"
	"testing"
)

func TestNATSErrors_AsAndUnwrap(t *testing.T) {
	cause := errors.New("nats failure")

	reqErr := &NATSRequestError{natsRequestContext{Name: "cluster", Subject: "sub", ReqID: "req-1", Err: cause}}
	var targetReq *NATSRequestError
	if !errors.As(error(reqErr), &targetReq) {
		t.Fatal("errors.As failed for NATSRequestError")
	}
	if targetReq.Name != "cluster" || targetReq.Subject != "sub" || targetReq.ReqID != "req-1" {
		t.Fatalf("unexpected fields: %+v", targetReq)
	}
	if !errors.Is(reqErr, cause) {
		t.Fatal("errors.Is should match wrapped cause")
	}

	timeoutErr := &NATSRequestTimeoutError{Name: "cluster", Subject: "sub", ReqID: "req-1"}
	var targetTimeout *NATSRequestTimeoutError
	if !errors.As(timeoutErr, &targetTimeout) {
		t.Fatal("errors.As failed for NATSRequestTimeoutError")
	}

	pubErr := &NATSPublishError{natsRequestContext{Name: "cluster", Subject: "sub", ReqID: "req-2", Err: cause}}
	if !errors.Is(pubErr, cause) {
		t.Fatal("errors.Is should match wrapped publish cause")
	}

	subErr := &NATSSubscribeError{Name: "cluster", Subject: "sub", Queue: "q", Err: cause}
	if !errors.Is(subErr, cause) {
		t.Fatal("errors.Is should match wrapped subscribe cause")
	}

	connErr := &NATSConnNilError{Name: "cluster", Operation: "request", Subject: "sub", Queue: "q"}
	if connErr.Error() == "" {
		t.Fatal("NATSConnNilError.Error() should not be empty")
	}
	replyErr := &NATSReplySubjectEmptyError{Name: "cluster"}
	if replyErr.Error() == "" {
		t.Fatal("NATSReplySubjectEmptyError.Error() should not be empty")
	}
}
