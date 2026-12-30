package sahara

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"
)

// Placeholder, shapes: how finely the other clients see that a body moves. The
// transport asks for more only when the connection has taken what it has.
const movedAtOnce = 64 << 10

type movement struct{ last atomic.Pointer[time.Time] }

func newMovement() *movement {
	m := &movement{}
	m.moved()
	return m
}

func (m *movement) moved() {
	now := time.Now()
	m.last.Store(&now)
}

func (m *movement) allows(patience time.Duration) time.Time {
	return m.last.Load().Add(patience)
}

type movingBody struct {
	io.ReadCloser
	moving *movement
}

func (b movingBody) Read(data []byte) (int, error) {
	n, err := b.ReadCloser.Read(data[:min(len(data), movedAtOnce)])
	if n > 0 {
		b.moving.moved()
	}
	return n, err
}

func (m *movement) follow(sent *http.Request) {
	if sent.Body == nil || sent.Body == http.NoBody {
		return
	}
	sent.Body = movingBody{sent.Body, m}
	if again := sent.GetBody; again != nil {
		sent.GetBody = func() (io.ReadCloser, error) {
			body, err := again()
			return movingBody{body, m}, err
		}
	}
}

func upload(ctx context.Context, client *Client, to route, query url.Values, data []byte) ([]byte, error) {
	return transfer(ctx, client, request{route: to, query: query, body: data}, func(_ http.Header, body io.Reader) ([]byte, error) {
		return io.ReadAll(body)
	})
}

func uploaded[Answer any](ctx context.Context, client *Client, to route, query url.Values, data []byte) (*Answer, error) {
	body, err := upload(ctx, client, to, query, data)
	if err != nil {
		return nil, err
	}
	answer := new(Answer)
	if err := json.Unmarshal(body, answer); err != nil {
		return nil, to.failed(fmt.Errorf("%w: %w", ErrUnreadable, err))
	}
	return answer, nil
}

type part struct {
	offset int64
	length *int64
}

func (p part) of(size int64) int64 {
	rest := max(0, size-p.offset)
	if p.length == nil {
		return rest
	}
	return min(rest, *p.length)
}

func download(ctx context.Context, client *Client, from route, query url.Values, asked part) ([]byte, error) {
	return transfer(ctx, client, request{route: from, query: query}, func(header http.Header, body io.Reader) ([]byte, error) {
		return readSized(header, body, asked)
	})
}

func readSized(header http.Header, body io.Reader, asked part) ([]byte, error) {
	size, err := strconv.ParseInt(header.Get(headerFileSize), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("the answer names no size: %w", err)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if want := asked.of(size); int64(len(data)) != want {
		return nil, fmt.Errorf("the answer has %d of %d bytes", len(data), want)
	}
	return data, nil
}

func transfer(ctx context.Context, client *Client, asked request, read func(http.Header, io.Reader) ([]byte, error)) ([]byte, error) {
	asked.bulk, asked.moving = true, newMovement()
	data, release, err := repeated(ctx, client, asked.route, pace{moving: asked.moving}, func(ctx context.Context, now try) ([]byte, error) {
		response, err := client.exchange(ctx, asked, now)
		if err != nil {
			return nil, err
		}
		asked.moving.moved()
		defer response.Body.Close()
		data, err := read(response.Header, movingBody{response.Body, asked.moving})
		if err != nil {
			return nil, &lostError{cause: err, sent: true}
		}
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	release()
	return data, nil
}
