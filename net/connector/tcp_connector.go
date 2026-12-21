package cherryConnector

import (
	"errors"
	"net"

	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
)

type (
	TCPConnector struct {
		cfacade.ComponentBase
		Connector
		Options
	}
)

func (*TCPConnector) Name() string {
	return "tcp_connector"
}

// OnRunning starts listening when the application reaches running state.
func (t *TCPConnector) OnRunning() {
	t.Start()
}

func (t *TCPConnector) OnStop() {
	t.Stop()
}

func NewTCP(address string, opts ...Option) *TCPConnector {
	if address == "" {
		clog.Warn("Create tcp connector fail. Address is null.")
		return nil
	}

	tcp := &TCPConnector{
		Options: Options{
			address:  address,
			certFile: "",
			keyFile:  "",
			chanSize: 256,
		},
	}

	for _, opt := range opts {
		opt(&tcp.Options)
	}

	tcp.Connector.Setup(tcp.chanSize)

	return tcp
}

// Start creates the listener and launches the accept loop, then returns.
// It is called by OnRunning during startup (and may be called directly in
// tests), so the listener is created and closed on the same goroutine.
func (t *TCPConnector) Start() {
	if !t.Running() {
		return
	}

	listener, err := t.GetListener(t.certFile, t.keyFile, t.address)
	if err != nil {
		clog.Fatalf("Failed to listen: %s", err)
	}

	clog.Infof("TCP connector listening at Address %s", t.address)
	if t.certFile != "" || t.keyFile != "" {
		clog.Infof("CertFile = %s, keyFile = %s", t.certFile, t.keyFile)
	}

	t.Connector.Start()
	go t.acceptLoop(listener)
}

func (t *TCPConnector) acceptLoop(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			clog.Errorf("Failed to accept TCP connection: %s", err.Error())
			continue
		}

		t.InChan(conn)
	}
}

func (t *TCPConnector) Stop() {
	t.Connector.Stop()
}
