package cherryCluster

import (
	"fmt"
	"time"

	ccode "github.com/cherry-game/cherry/code"
	cerror "github.com/cherry-game/cherry/error"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	ccodec "github.com/cherry-game/cherry/net/message/codec"
	cnats "github.com/cherry-game/cherry/net/nats"
	cproto "github.com/cherry-game/cherry/net/proto"
	cprofile "github.com/cherry-game/cherry/profile"
	"github.com/nats-io/nats.go"
	"google.golang.org/protobuf/proto"
)

const (
	Name = "cluster_component"
)

type (
	Component struct {
		cfacade.Component
		natsSubjects
		prefix                string         // cluster prefix
		localSubject          string         // local subject
		remoteSubject         string         // remote subject
		replySubject          string         // reply subject
		remoteNodeTypeSubject string         // remote node type subject
		publishConnect        *cnats.Connect // send: Publish/Request/ReplySync
		subscribeConnect      *cnats.Connect // receive: Subscribe
		messageCodec          cfacade.IMessageCodec
	}

	natsSubjects struct {
		localSubjectFormat      string // cherry.{prefix}.local.{nodeType}.{nodeID}
		remoteSubjectFormat     string // cherry.{prefix}.remote.{nodeType}.{nodeID}
		remoteTypeSubjectFormat string // cherry.{prefix}.remoteType.{nodeType}
		replySubjectFormat      string // cherry.{prefix}.reply.{nodeType}.{nodeID}
	}
)

func New() *Component {
	return &Component{
		messageCodec: ccodec.NewProtobufCodec(),
		natsSubjects: natsSubjects{
			localSubjectFormat:      "cherry-%s.local.%s.%s",
			remoteSubjectFormat:     "cherry-%s.remote.%s.%s",
			remoteTypeSubjectFormat: "cherry-%s.remoteType.%s",
			replySubjectFormat:      "cherry-%s.reply.%s.%s",
		},
	}
}

func (*Component) Name() string {
	return Name
}

func (*Component) Mode() string {
	return "nats"
}

func (p *Component) Init() {
	p.loadNatsConfig()

	p.localProcess()
	p.remoteProcess()
	p.remoteTypeProcess()

	clog.Info("Nats cluster execute OnInit().")
}

func (p *Component) OnStop() {
	if p.publishConnect != nil {
		p.publishConnect.Close()
	}
	if p.subscribeConnect != nil {
		p.subscribeConnect.Close()
	}
	clog.Info("Nats cluster execute OnStop().")
}

func (p *Component) loadNatsConfig() {
	natsConfig := cprofile.GetConfig("cluster").GetConfig("nats")
	if natsConfig.LastError() != nil {
		panic("Cluster->nats config not found.")
	}

	p.prefix = natsConfig.GetString("prefix", "node")
	p.localSubject = p.GetLocalSubject(p.prefix, p.App().NodeType(), p.App().NodeID())
	p.remoteSubject = p.GetRemoteSubject(p.prefix, p.App().NodeType(), p.App().NodeID())
	p.remoteNodeTypeSubject = p.GetRemoteTypeSubject(p.prefix, p.App().NodeType())
	p.replySubject = p.GetReplySubject(p.prefix, p.App().NodeType(), p.App().NodeID())

	var err error
	p.publishConnect, err = cnats.NewConnectFromConfig(natsConfig, "cluster-publish")
	if err != nil {
		panic(err)
	}
	p.subscribeConnect, err = cnats.NewConnectFromConfig(natsConfig, "cluster-subscribe")
	if err != nil {
		panic(err)
	}

	p.publishConnect.Connect()
	p.subscribeConnect.Connect()

	if err = p.publishConnect.SubscribeReply(p.replySubject); err != nil {
		panic(err)
	}
}

func (p *Component) localProcess() {
	process := func(natsMsg *nats.Msg) {
		msg := cfacade.GetMessage()
		if err := p.getMessageCodec().Unmarshal(natsMsg.Data, msg); err != nil {
			clog.Warnf("Unmarshal fail. [subject = %s, dataLen = %d, err = %s]",
				natsMsg.Subject,
				len(natsMsg.Data),
				err,
			)
			return
		}

		p.App().ActorSystem().PostLocal(msg)
	}

	err := p.subscribeConnect.Subscribe(p.localSubject, process)
	if err != nil {
		clog.Errorf("Create subscribe fail. [subject = %s, err = %v]",
			p.localSubject,
			err,
		)
	}
}

func (p *Component) remoteProcess() {
	process := func(natsMsg *nats.Msg) {
		msg := cfacade.GetMessage()
		if err := p.getMessageCodec().Unmarshal(natsMsg.Data, msg); err != nil {
			clog.Warnf("Unmarshal fail. [subject = %s, dataLen = %d, err = %v]",
				natsMsg.Subject,
				len(natsMsg.Data),
				err,
			)
			return
		}

		if len(natsMsg.Reply) > 0 {
			msg.ReqID = natsMsg.Header.Get(cnats.REQ_ID)
			msg.Reply = natsMsg.Reply
		}

		p.App().ActorSystem().PostRemote(msg)
	}

	err := p.subscribeConnect.Subscribe(p.remoteSubject, process)
	if err != nil {
		clog.Errorf("Create subscribe fail. [subject = %s, err = %v]",
			p.remoteSubject,
			err,
		)
	}
}

func (p *Component) remoteTypeProcess() {
	process := func(natsMsg *nats.Msg) {
		msg := cfacade.GetMessage()
		if err := p.getMessageCodec().Unmarshal(natsMsg.Data, msg); err != nil {
			clog.Warnf("Unmarshal fail. [subject = %s, dataLen = %d, err = %v]",
				natsMsg.Subject,
				len(natsMsg.Data),
				err,
			)
			return
		}

		p.App().ActorSystem().PostRemote(msg)
	}

	err := p.subscribeConnect.Subscribe(p.remoteNodeTypeSubject, process)
	if err != nil {
		clog.Errorf("Create subscribe fail. [subject = %s, err = %v]",
			p.remoteSubject,
			err,
		)
	}
}

// SetMessageCodec replaces the codec used to encode/decode cluster messages.
// It must be called before Init; a nil codec is ignored.
func (p *Component) SetMessageCodec(codec cfacade.IMessageCodec) {
	if codec != nil {
		p.messageCodec = codec
	}
}

func (p *Component) getMessageCodec() cfacade.IMessageCodec {
	if p.messageCodec == nil {
		return ccodec.NewProtobufCodec()
	}
	return p.messageCodec
}

func (p *Component) PublishLocal(nodeID string, msg *cfacade.Message) error {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		clog.Warnf("NodeID not found in discovery. [nodeID = %s]", nodeID)
		return cerror.DiscoveryNotFoundNode
	}

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		clog.Warnf("Marshal error. [nodeID = %s, err = %v]",
			nodeID,
			err,
		)
		return cerror.ClusterPacketMarshalFail
	}

	nodeType := member.GetNodeType()
	subject := p.GetLocalSubject(p.prefix, nodeType, nodeID)
	err = p.publishConnect.Publish(subject, bytes)
	if err != nil {
		clog.Warnf("Nats publish fail. [nodeID = %s, err = %v]",
			nodeID,
			err,
		)

		return cerror.ClusterPublishFail
	}

	return nil
}

func (p *Component) PublishRemote(nodeID string, msg *cfacade.Message) error {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		clog.Warnf("NodeID not found in discovery. [nodeID = %s]", nodeID)
		return cerror.DiscoveryNotFoundNode
	}

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		clog.Warnf("Marshal error. [nodeID = %s, err = %v]",
			nodeID,
			err,
		)
		return cerror.ClusterPacketMarshalFail
	}

	nodeType := member.GetNodeType()
	subject := p.GetRemoteSubject(p.prefix, nodeType, nodeID)
	err = p.publishConnect.Publish(subject, bytes)
	if err != nil {
		clog.Warnf("Nats publish fail. [nodeID = %s, err = %v]",
			nodeID,
			err,
		)

		return cerror.ClusterPublishFail
	}

	return nil
}

func (p *Component) PublishRemoteType(nodeType string, msg *cfacade.Message) error {
	if nodeType == "" {
		return cerror.ClusterNodeTypeIsNil
	}

	if members := p.App().Discovery().ListByType(nodeType); len(members) < 1 {
		return cerror.ClusterNodeTypeMemberNotFound
	}

	subject := p.GetRemoteTypeSubject(p.prefix, nodeType)

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		clog.Warnf("Marshal error. [nodeType = %s, subject = %s, source = %s, target = %s, funcName = %s, err = %v]",
			nodeType,
			subject,
			msg.Source,
			msg.Target,
			msg.FuncName,
			err,
		)

		return cerror.ClusterPacketMarshalFail
	}

	err = p.publishConnect.Publish(subject, bytes)
	if err != nil {
		clog.Warnf("Nats Publish fail. [nodeType = %s, subject = %s, source = %s, target = %s, funcName = %s, err = %v]",
			nodeType,
			subject,
			msg.Source,
			msg.Target,
			msg.FuncName,
			err,
		)

		return cerror.ClusterPublishFail
	}

	return nil
}

func (p *Component) RequestRemote(nodeID string, msg *cfacade.Message, timeout ...time.Duration) ([]byte, int32) {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		clog.Warnf("NodeID not found in discovery. [nodeID = %s, source = %s, target = %s, funcName = %s]",
			nodeID,
			msg.Source,
			msg.Target,
			msg.FuncName,
		)

		return nil, ccode.DiscoveryNotFoundNode
	}

	reqBytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		clog.Warnf("Marshal fail. [nodeID = %s, source = %s, target = %s, funcName = %s, err = %v]",
			nodeID,
			msg.Source,
			msg.Target,
			msg.FuncName,
			err,
		)

		return nil, ccode.RPCMarshalError
	}

	nodeType := member.GetNodeType()
	subject := p.GetRemoteSubject(p.prefix, nodeType, nodeID)

	natsData, err := p.RequestSync(subject, reqBytes, timeout...)
	if err != nil {
		clog.Warnf("Nats request fail. [nodeID = %s, subject = %s, source = %s, target = %s, funcName = %s, err = %v]",
			nodeID,
			subject,
			msg.Source,
			msg.Target,
			msg.FuncName,
			err,
		)

		return nil, ccode.RPCRemoteExecuteError
	}

	rsp := &cproto.Response{}
	if err = proto.Unmarshal(natsData, rsp); err != nil {
		clog.Warnf("Unmarshal fail. [nodeID = %s, subject = %s, source = %s, target = %s, funcName = %s, rsp = %v, err = %v]",
			nodeID,
			subject,
			msg.Source,
			msg.Target,
			msg.FuncName,
			rsp,
			err,
		)

		return nil, ccode.RPCUnmarshalError
	}

	return rsp.Data, rsp.Code
}

func (p *Component) RequestSync(subject string, data []byte, timeout ...time.Duration) ([]byte, error) {
	reqID := cnats.NewStringReqID()
	return p.publishConnect.RequestSync(reqID, subject, data, timeout...)
}

// RequestReply publishes a reqID-carrying message to a raw subject via the publish connect.
func (p *Component) RequestReply(reqID, replySubject string, data []byte) error {
	return p.publishConnect.RequestReply(reqID, replySubject, data)
}

// RawPublish publishes data to a raw subject via the publish connect.
func (p *Component) RawPublish(subject string, data []byte) error {
	return p.publishConnect.Publish(subject, data)
}

// RawRequest sends a request to a raw subject via the publish connect.
func (p *Component) RawRequest(subject string, data []byte, timeout ...time.Duration) ([]byte, error) {
	return p.publishConnect.Request(subject, data, timeout...)
}

func (p *natsSubjects) GetLocalSubject(prefix, nodeType, nodeID string) string {
	return fmt.Sprintf(p.localSubjectFormat, prefix, nodeType, nodeID)
}

// GetRemoteSubject remote message nats chan
func (p *natsSubjects) GetRemoteSubject(prefix, nodeType, nodeID string) string {
	return fmt.Sprintf(p.remoteSubjectFormat, prefix, nodeType, nodeID)
}

func (p *natsSubjects) GetRemoteTypeSubject(prefix, nodeType string) string {
	return fmt.Sprintf(p.remoteTypeSubjectFormat, prefix, nodeType)
}

func (p *natsSubjects) GetReplySubject(prefix, nodeType, nodeID string) string {
	return fmt.Sprintf(p.replySubjectFormat, prefix, nodeType, nodeID)
}
