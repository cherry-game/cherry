package cherryError

// constError is a comparable, zero-allocation error value that can be
// declared as a constant.
type constError string

func (e constError) Error() string {
	return string(e)
}

// Parameterless errors are constants so callers share the same error value
// without allocating a new one on every return.
const (
	// func
	FuncIsNil     constError = "Func is nil"
	FuncTypeError constError = "Func type error"

	// actor
	ActorInvokeFuncNotFound constError = "Actor function not found"

	// route / message
	RouteFieldCantEmpty  constError = "Route field cannot be empty."
	RouteInvalid         constError = "Invalid route."
	MessageWrongType     constError = "Wrong message type."
	MessageInvalid       constError = "Invalid message."
	MessageRouteNotFound constError = "Route info not found in dictionary."

	// packet
	PacketWrongType     constError = "Wrong packet type."
	PacketSizeExceed    constError = "Packet size exceeded."
	PacketInvalidHeader constError = "Invalid header."
	PacketConnectClosed constError = "Client connection closed"

	PacketMsgSmallerThanExpected constError = "Received less data than expected."

	// protobuf
	ProtobufWrongValueType constError = "Protobuf wrong value type."
)
