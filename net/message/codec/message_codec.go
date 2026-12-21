package cherryCodec

import (
	cmessage "github.com/cherry-game/cherry/net/message"
	cproto "github.com/cherry-game/cherry/net/proto"
	"google.golang.org/protobuf/proto"
)

// ProtobufCodec is the default codec for Message. It encodes a Message using
// the ClusterPacket proto wire format. It structurally implements
// cfacade.IMessageCodec.
type ProtobufCodec struct{}

// NewProtobufCodec returns a new ProtobufCodec.
func NewProtobufCodec() *ProtobufCodec {
	return &ProtobufCodec{}
}

func (*ProtobufCodec) Name() string {
	return "protobuf"
}

func (*ProtobufCodec) Marshal(msg *cmessage.Message) ([]byte, error) {
	cp := cproto.GetClusterPacket()
	defer cp.Recycle()

	cp.BuildTime = msg.BuildTime
	cp.SourcePath = msg.Source
	cp.TargetPath = msg.Target
	cp.FuncName = msg.FuncName
	cp.Session = msg.Session

	if argBytes, ok := msg.Args.([]byte); ok {
		cp.ArgBytes = argBytes
	}

	return proto.Marshal(cp)
}

func (*ProtobufCodec) Unmarshal(data []byte, msg *cmessage.Message) error {
	cp := cproto.GetClusterPacket()
	defer cp.Recycle()

	if err := proto.Unmarshal(data, cp); err != nil {
		return err
	}

	msg.BuildTime = cp.BuildTime
	msg.Source = cp.SourcePath
	msg.Target = cp.TargetPath
	msg.FuncName = cp.FuncName
	msg.Args = cp.ArgBytes // keep as []byte, decoded on-demand by Actor
	msg.Session = cp.Session

	return nil
}
