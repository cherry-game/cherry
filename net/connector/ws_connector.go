package cherryConnector

import (
	"io"
	"net"
	"net/http"
	"time"

	cherryNet "github.com/cherry-game/cherry/extend/net"
	cfacade "github.com/cherry-game/cherry/facade"
	clog "github.com/cherry-game/cherry/logger"
	"github.com/gorilla/websocket"
)

type (
	WSConnector struct {
		cfacade.ComponentBase
		Connector
		Options
		upgrade *websocket.Upgrader
	}

	// WSConn adapts a *websocket.Conn to net.Conn for the connector pipeline.
	WSConn struct {
		*websocket.Conn
		typ      int       // current message type returned by NextReader
		reader   io.Reader // current message reader; lazily created by Read via NextReader
		remoteIP string    // client IP extracted from HTTP headers; preferred over the underlying RemoteAddr
	}
)

func (*WSConnector) Name() string {
	return "websocket_connector"
}

// OnRunning starts listening when the application reaches running state.
func (w *WSConnector) OnRunning() {
	w.Start()
}

func (w *WSConnector) OnStop() {
	w.Stop()
}

func NewWS(address string, opts ...Option) *WSConnector {
	if address == "" {
		clog.Warn("Create websocket fail. address is null.")
		return nil
	}

	ws := &WSConnector{
		Options: Options{
			address:  address,
			certFile: "",
			keyFile:  "",
			chanSize: 256,
		},
		upgrade: &websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(_ *http.Request) bool {
				return true
			},
		},
	}

	for _, opt := range opts {
		opt(&ws.Options)
	}

	ws.Connector.Setup(ws.chanSize)

	return ws
}

// Start creates the listener and launches the HTTP server, then returns.
// It is called by OnRunning during startup (and may be called directly in
// tests), so the listener is created and closed on the same goroutine.
func (w *WSConnector) Start() {
	if !w.Running() {
		return
	}

	listener, err := w.GetListener(w.certFile, w.keyFile, w.address)
	if err != nil {
		clog.Fatalf("Failed to listen: %s", err)
	}

	clog.Infof("Websocket connector listening at Address %s", w.address)
	if w.certFile != "" || w.keyFile != "" {
		clog.Infof("CertFile = %s, keyFile = %s", w.certFile, w.keyFile)
	}

	w.Connector.Start()
	go http.Serve(listener, w)
}

func (w *WSConnector) Stop() {
	w.Connector.Stop()
}

func (w *WSConnector) SetUpgrade(upgrade *websocket.Upgrader) {
	if upgrade != nil {
		w.upgrade = upgrade
	}
}

func (w *WSConnector) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	wsConn, err := w.upgrade.Upgrade(rw, r, nil)
	if err != nil {
		clog.Infof("Upgrade failure, URI=%s, Error=%s", r.RequestURI, err.Error())
		return
	}

	conn := NewWSConn(wsConn)
	conn.remoteIP = cherryNet.ExtractClientIP(r)
	w.InChan(&conn)
}

// NewWSConn return an initialized *WSConn
func NewWSConn(conn *websocket.Conn) WSConn {
	c := WSConn{
		Conn: conn,
	}
	return c
}

func (c *WSConn) Read(b []byte) (int, error) {
	if c.reader == nil {
		t, r, err := c.NextReader()
		if err != nil {
			return 0, err
		}
		c.typ = t
		c.reader = r
	}
	n, err := c.reader.Read(b)
	if err != nil && err != io.EOF {
		return n, err
	} else if err == io.EOF {
		_, r, err := c.NextReader()
		if err != nil {
			return 0, err
		}
		c.reader = r
	}

	return n, nil
}

func (c *WSConn) Write(b []byte) (int, error) {
	err := c.WriteMessage(websocket.BinaryMessage, b)
	if err != nil {
		return 0, err
	}

	return len(b), nil
}

func (c *WSConn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}

	return c.SetWriteDeadline(t)
}

func (c *WSConn) RemoteAddr() net.Addr {
	if c.remoteIP != "" {
		return &net.TCPAddr{IP: net.ParseIP(c.remoteIP)}
	}
	return c.Conn.UnderlyingConn().RemoteAddr()
}
