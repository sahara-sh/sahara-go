package sahara

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
)

// Dial connects to a port of the sandbox. The context ends only the dial, and not the connection.
func (s *Sandbox) Dial(ctx context.Context, port int) (*Conn, error) {
	if err := checkNumber("port", int64(port)); err != nil {
		return nil, err
	}
	asked := request{
		route:  tcpRoute(s.id, port),
		header: http.Header{"Connection": {"Upgrade"}, "Upgrade": {upgradeTCP}},
		over:   s.client.upgrades(),
	}
	conn, release, err := repeated(ctx, s.client, asked.route, pace{}, func(ctx context.Context, now try) (*Conn, error) {
		return s.client.dial(ctx, asked, now)
	})
	if err != nil {
		return nil, err
	}
	release()
	return conn, nil
}

func (c *Client) upgrades() *http.Transport {
	transport := newTransport(c.trust.config(c.host))
	transport.DialContext = c.transport.DialContext
	transport.DisableKeepAlives = true
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	return transport
}

func (c *Client) dial(ctx context.Context, asked request, now try) (*Conn, error) {
	var conn net.Conn
	response, err := c.exchange(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(got httptrace.GotConnInfo) { conn = got.Conn },
	}), asked, now)
	if err != nil {
		return nil, err
	}
	stream, ok := response.Body.(tunnelStream)
	if !ok {
		response.Body.Close()
		return nil, &lostError{cause: errors.New("the answer opened no raw stream"), sent: true}
	}
	return &Conn{netConn: conn, stream: stream}, nil
}

type tunnelStream interface {
	io.ReadWriteCloser
	CloseWrite() error
}

type netConn = net.Conn

// Conn is a [net.Conn] to a port of a sandbox. Its addresses are those of the connection to the
// install. A connection that is cut reads as an error, not as io.EOF.
type Conn struct {
	netConn
	reading sync.Mutex
	stream  tunnelStream
}

// Read reads what the port sent.
func (c *Conn) Read(data []byte) (int, error) {
	c.reading.Lock()
	defer c.reading.Unlock()
	return c.stream.Read(data)
}

// CloseWrite ends what is sent to the port. Reads go on.
func (c *Conn) CloseWrite() error { return c.stream.CloseWrite() }
