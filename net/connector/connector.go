package cherryConnector

import (
	"crypto/tls"
	"errors"
	"net"

	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
)

type (
	// Connector is the shared base for IConnector implementations. Its lifecycle
	// is owned by the startup/shutdown goroutine: Setup initializes it, Start
	// begins accepting, and Stop is terminal — once stopped, the connector is
	// invalid and Setup/Start/OnConnect are ignored.
	Connector struct {
		onConnectFunc cfacade.OnConnectFunc
		connChan      chan net.Conn
		stopped       bool
		listener      net.Listener
	}
)

func NewConnector(size int) *Connector {
	connector := &Connector{}
	connector.Setup(size)
	return connector
}

// Setup prepares the connector in place so types embedding Connector by value
// can initialize it in their own constructor. size is the connection dispatch
// queue buffer size. Repeated calls and calls after Stop are ignored.
func (p *Connector) Setup(size int) {
	if p.stopped || p.connChan != nil {
		return
	}

	p.connChan = make(chan net.Conn, size)
}

func (p *Connector) OnConnect(fn cfacade.OnConnectFunc) {
	if fn == nil || !p.Running() {
		return
	}
	p.onConnectFunc = fn
}

func (p *Connector) InChan(conn net.Conn) {
	p.connChan <- conn
}

func (p *Connector) Start() {
	if !p.Running() {
		return
	}

	if p.onConnectFunc == nil {
		panic("On connect function is nil.")
	}

	go func() {
		for conn := range p.connChan {
			p.onConnectFunc(conn)
		}
	}()
}

func (p *Connector) Stop() {
	if p.stopped {
		return
	}
	p.stopped = true

	if p.listener != nil {
		if err := p.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			clog.Errorf("Failed to stop: %s", err)
		}
	}
}

// Running reports whether the connector has been set up and not stopped.
func (p *Connector) Running() bool {
	return !p.stopped && p.connChan != nil
}

func (p *Connector) GetListener(certFile, keyFile, address string) (net.Listener, error) {
	var (
		listener net.Listener
		err      error
	)

	if certFile == "" || keyFile == "" {
		listener, err = net.Listen("tcp", address)
	} else {
		crt, loadErr := tls.LoadX509KeyPair(certFile, keyFile)
		if loadErr != nil {
			clog.Fatalf("Failed to listen: %s", loadErr.Error())
		}

		tlsCfg := &tls.Config{
			Certificates: []tls.Certificate{crt},
		}

		listener, err = tls.Listen("tcp", address, tlsCfg)
	}

	if err != nil {
		return nil, err
	}

	p.listener = listener
	return listener, nil
}
