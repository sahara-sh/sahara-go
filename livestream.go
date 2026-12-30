package sahara

import (
	"context"
	"fmt"
	"io"
	"time"
)

// Derived, ends: two keepalives of the gateway, so that a late one is not taken for a gateway that is gone.
const silenceBound = 2 * streamKeepalive

var errSilent = fmt.Errorf("it said nothing for %v", silenceBound)

type liveStream struct {
	*eventStream
	ctx    context.Context
	cancel context.CancelCauseFunc
	body   io.ReadCloser
	heard  bool
}

func (c *Client) openLive(ctx context.Context, asked request) (*liveStream, error) {
	live, cancel := context.WithCancelCause(ctx)
	response, err := c.open(live, asked)
	if err != nil {
		cancel(nil)
		return nil, err
	}
	stream := &liveStream{ctx: live, cancel: cancel, body: response.Body}
	stream.eventStream = newEventStream(stream)
	return stream, nil
}

func (s *liveStream) Read(data []byte) (int, error) {
	silence := time.AfterFunc(silenceBound, func() { s.cancel(errSilent) })
	defer silence.Stop()
	n, err := s.body.Read(data)
	s.heard = s.heard || n > 0
	if err != nil && context.Cause(s.ctx) == errSilent {
		err = errSilent
	}
	return n, err
}

func (s *liveStream) close() {
	s.body.Close()
	s.cancel(nil)
}
