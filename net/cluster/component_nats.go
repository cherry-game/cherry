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
	p := &Component{
		natsSubjects: natsSubjects{
			localSubjectFormat:      "cherry-%s.local.%s.%s",
			remoteSubjectFormat:     "cherry-%s.remote.%s.%s",
			remoteTypeSubjectFormat: "cherry-%s.remoteType.%s",
			replySubjectFormat:      "cherry-%s.reply.%s.%s",
		},
	}
	p.SetMessageCodec(ccodec.NewProtobufCodec())

	return p
}

func (*Component) Name() string {
	return Name
}

func (*Component) Mode() string {
	return "nats"
}

func (p *Component) Init() {
	if p.messageCodec == nil {
		panic("Cluster message codec is nil, call SetMessageCodec before Init.")
	}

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

// SetMessageCodec sets the codec used to encode/decode cluster messages.
// New() sets ProtobufCodec by default; call this before Init to replace it.
// A nil codec is ignored.
func (p *Component) SetMessageCodec(codec cfacade.IMessageCodec) {
	if codec != nil {
		p.messageCodec = codec
	}
}

func (p *Component) getMessageCodec() cfacade.IMessageCodec {
	return p.messageCodec
}

func (p *Component) PublishLocal(nodeID string, msg *cfacade.Message) error {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		return cerror.NewClusterNodeNotFoundError(nodeID, msg.Source, msg.Target, msg.FuncName)
	}

	nodeType := member.GetNodeType()
	subject := p.GetLocalSubject(p.prefix, nodeType, nodeID)

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		return cerror.NewClusterMarshalError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	if err = p.publishConnect.Publish(subject, bytes); err != nil {
		return cerror.NewClusterPublishError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	return nil
}

func (p *Component) PublishRemote(nodeID string, msg *cfacade.Message) error {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		return cerror.NewClusterNodeNotFoundError(nodeID, msg.Source, msg.Target, msg.FuncName)
	}

	nodeType := member.GetNodeType()
	subject := p.GetRemoteSubject(p.prefix, nodeType, nodeID)

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		return cerror.NewClusterMarshalError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	if err = p.publishConnect.Publish(subject, bytes); err != nil {
		return cerror.NewClusterPublishError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	return nil
}

func (p *Component) PublishRemoteType(nodeType string, msg *cfacade.Message) error {
	if nodeType == "" {
		return cerror.NewClusterNodeTypeIsNilError(nodeType)
	}

	if members := p.App().Discovery().ListByType(nodeType); len(members) < 1 {
		return cerror.NewClusterNodeTypeNotFoundError(nodeType)
	}

	subject := p.GetRemoteTypeSubject(p.prefix, nodeType)

	bytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		return cerror.NewClusterMarshalError("", nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	if err = p.publishConnect.Publish(subject, bytes); err != nil {
		return cerror.NewClusterPublishError("", nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	return nil
}

func (p *Component) RequestRemote(nodeID string, msg *cfacade.Message, timeout ...time.Duration) ([]byte, error) {
	member, found := p.App().Discovery().GetMember(nodeID)
	if !found {
		return nil, cerror.NewClusterNodeNotFoundError(nodeID, msg.Source, msg.Target, msg.FuncName)
	}

	nodeType := member.GetNodeType()
	subject := p.GetRemoteSubject(p.prefix, nodeType, nodeID)

	reqBytes, err := p.getMessageCodec().Marshal(msg)
	if err != nil {
		return nil, cerror.NewClusterMarshalError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	natsData, err := p.RequestSync(subject, reqBytes, timeout...)
	if err != nil {
		return nil, cerror.NewClusterRequestError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	rsp := &cproto.Response{}
	if err = proto.Unmarshal(natsData, rsp); err != nil {
		return nil, cerror.NewClusterUnmarshalError(nodeID, nodeType, subject, msg.Source, msg.Target, msg.FuncName, err)
	}

	if ccode.IsFail(rsp.Code) {
		return nil, cerror.NewCodeError("Request Remote failed", rsp.Code)
	}

	return rsp.Data, nil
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
