package sahara

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"
)

// Placeholder, ends: the patience of the other clients, which nobody has measured.
const defaultPatience = 30 * time.Second

// Placeholder, paces: the first wait of the other clients before a repeat, which nobody has measured.
const firstPause = 200 * time.Millisecond

var errLate = errors.New("the patience ran out")

type request struct {
	route
	query  url.Values
	header http.Header
	body   []byte
	bulk   bool
	once   bool
	until  time.Time
	moving *movement
	over   *http.Transport
}

type pace struct {
	once   bool
	until  time.Time
	hold   time.Duration
	moving *movement
}

type try struct {
	hold     time.Duration
	answerBy time.Time
}

func send[Answer any](ctx context.Context, client *Client, sent call[Answer], query url.Values) (*Answer, error) {
	return ask(ctx, client, sent.route, pace{}, func(time.Duration) (call[Answer], url.Values) { return sent, query })
}

func sendOnce[Answer any](ctx context.Context, client *Client, sent call[Answer]) (*Answer, error) {
	return ask(ctx, client, sent.route, pace{once: true}, func(time.Duration) (call[Answer], url.Values) { return sent, nil })
}

func ask[Answer any](ctx context.Context, client *Client, to route, how pace, holding func(time.Duration) (call[Answer], url.Values)) (*Answer, error) {
	answer, release, err := repeated(ctx, client, to, how, func(ctx context.Context, now try) (*Answer, error) {
		sent, query := holding(now.hold)
		asked := request{route: sent.route, query: query, once: how.once}
		if sent.body != nil {
			data, err := bodyOf(sent.body)
			if err != nil {
				return nil, err
			}
			asked.body, asked.header = data, http.Header{"Content-Type": {"application/json"}}
		}
		response, err := client.exchange(ctx, asked, now)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			return nil, &lostError{cause: err, sent: true}
		}
		answer := new(Answer)
		if err := json.Unmarshal(data, answer); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreadable, err)
		}
		return answer, nil
	})
	if err != nil {
		return nil, err
	}
	release()
	return answer, nil
}

func bodyOf(body any) ([]byte, error) {
	if err := checkNumbers(body); err != nil {
		return nil, err
	}
	data, err := json.Marshal(withSecretsAsText(body))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return data, nil
}

func (c *Client) open(ctx context.Context, asked request) (*http.Response, error) {
	response, release, err := repeated(ctx, c, asked.route, pace{once: asked.once, until: asked.until}, func(ctx context.Context, now try) (*http.Response, error) {
		return c.exchange(ctx, asked, now)
	})
	if err != nil {
		return nil, err
	}
	response.Body = &openBody{ReadCloser: response.Body, release: release, ended: func() error { return endOf(ctx) }}
	return response, nil
}

type openBody struct {
	io.ReadCloser
	release context.CancelFunc
	ended   func() error
}

func (b *openBody) Read(data []byte) (int, error) {
	n, err := b.ReadCloser.Read(data)
	if err != nil && err != io.EOF {
		if ended := b.ended(); ended != nil {
			err = ended
		}
	}
	return n, err
}

func (b *openBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}

func repeated[Answer any](ctx context.Context, client *Client, to route, how pace, send func(context.Context, try) (Answer, error)) (Answer, context.CancelFunc, error) {
	var none Answer
	began := time.Now()
	until, hold := began.Add(client.patience), how.hold
	if !how.until.IsZero() {
		until = how.until
	}
	left := how.hold
	var before history
	cutBefore := false
	for repeat := 0; ; repeat++ {
		if ended := endOf(ctx); ended != nil {
			return none, nil, to.failed(before.withoutAnswer(ended))
		}
		answer, release, err := attempt(ctx, client.patience, how.moving, until, hold, left, send)
		if err == nil {
			return answer, release, nil
		}
		lost, isLost := errors.AsType[*lostError](err)
		refusal, isRefusal := errors.AsType[*APIError](err)
		earlier := before
		before.maybeDone = before.maybeDone || mayHaveHappened(err)
		if how.moving != nil && !cutBefore {
			cutBefore = true
			until = latest(until, how.moving.allows(client.patience))
		}
		if isLost {
			if ended := endOf(ctx); ended != nil {
				return none, nil, to.failed(before.withoutAnswer(ended))
			}
			end := until.Add(hold)
			until = latest(until, earliest(time.Now().Add(client.patience), end))
			hold = end.Sub(until)
		}
		wait := pauseBefore(repeat, refusal)
		if how.once || !isWorthRepeating(lost, refusal) || !time.Now().Add(wait).Before(until) {
			return none, nil, to.failed(before.verdict(err, earlier.maybeDone, time.Since(began)))
		}
		if isRefusal {
			before.answered = refusal
		}
		pauseFor(ctx, wait)
		left = max(0, how.hold-time.Since(began))
	}
}

func attempt[Answer any](ctx context.Context, patience time.Duration, moving *movement, until time.Time, hold, left time.Duration, send func(context.Context, try) (Answer, error)) (Answer, context.CancelFunc, error) {
	trying, cancel := context.WithCancelCause(ctx)
	release := func() { cancel(nil) }
	now := try{hold: left}
	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		now.answerBy = deadline
	}
	if patience > 0 && (!hasDeadline || until.Before(deadline)) {
		now.answerBy = until
	}
	if patience > 0 {
		answered := make(chan struct{})
		defer close(answered)
		go func() {
			if isLate(ctx, answered, patience, moving, until.Add(hold)) {
				cancel(errLate)
			}
		}()
	}
	answer, err := send(trying, now)
	if err == nil {
		return answer, release, nil
	}
	if lost, ok := errors.AsType[*lostError](err); ok && context.Cause(trying) == errLate {
		lost.cause = errLate
	}
	release()
	return answer, nil, err
}

func isLate(ctx context.Context, answered <-chan struct{}, patience time.Duration, moving *movement, end time.Time) bool {
	for {
		if deadline, ok := ctx.Deadline(); ok && !end.Before(deadline) {
			return false
		}
		select {
		case <-answered:
			return false
		case <-ctx.Done():
			return false
		case <-time.After(time.Until(end)):
		}
		if moving == nil || !moving.allows(patience).After(end) {
			return true
		}
		end = moving.allows(patience)
	}
}

type history struct {
	maybeDone bool
	answered  *APIError
}

func (h history) verdict(last error, earlierMaybeDone bool, took time.Duration) error {
	if lost, ok := errors.AsType[*lostError](last); ok {
		if errors.Is(lost, errLate) {
			return h.withoutAnswer(fmt.Errorf("the install did not answer within %v", took.Round(time.Millisecond)))
		}
		return h.withoutAnswer(lost.public())
	}
	if _, ok := errors.AsType[*APIError](last); ok && earlierMaybeDone {
		return fmt.Errorf("%w; an earlier try got %w", last, ErrNoAnswer)
	}
	return last
}

func (h history) withoutAnswer(cause error) error {
	kind := ErrNotSent
	if h.maybeDone {
		kind = ErrNoAnswer
	}
	if h.answered != nil {
		return fmt.Errorf("%w: %w (an earlier try was answered: %v)", kind, cause, h.answered)
	}
	return fmt.Errorf("%w: %w", kind, cause)
}

func (r route) failed(err error) error {
	return fmt.Errorf("%s %s: %w", r.method, r.path, err)
}

func isWorthRepeating(lost *lostError, refusal *APIError) bool {
	if lost != nil {
		return !lost.forGood()
	}
	return refusal != nil && (refusal.Kind == ErrorKindUnavailable || refusal.Kind == ErrorKindOverloaded)
}

func pauseBefore(repeat int, refusal *APIError) time.Duration {
	half := firstPause << repeat / 2
	least := half
	if refusal != nil {
		least = max(least, refusal.RetryAfter)
	}
	return least + rand.N(half)
}

func pauseFor(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

func endOf(ctx context.Context) error {
	ended := ctx.Err()
	if ended == nil {
		return nil
	}
	if cause := context.Cause(ctx); !errors.Is(cause, ended) {
		return fmt.Errorf("%w: %w", ended, cause)
	}
	return ended
}

func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (c *Client) exchange(ctx context.Context, asked request, now try) (*http.Response, error) {
	address := c.address + asked.path
	if len(asked.query) > 0 {
		address += "?" + asked.query.Encode()
	}
	var body io.Reader
	if asked.body != nil {
		body = bytes.NewReader(asked.body)
	}
	var reached atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { reached.Store(true) },
	})
	sent, err := http.NewRequestWithContext(traced, asked.method, address, body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	if asked.once {
		sent.GetBody = nil
	}
	if asked.moving != nil {
		asked.moving.follow(sent)
	}
	maps.Copy(sent.Header, asked.header)
	c.introduce(sent.Header, now)
	transport := c.transport
	if asked.bulk {
		transport = c.bulk
	}
	if asked.over != nil {
		transport = asked.over
	}
	response, err := transport.RoundTrip(sent)
	if err != nil {
		return nil, &lostError{cause: c.trust.explain(err), sent: reached.Load()}
	}
	c.saw(response.Header.Get(headerPosition))
	if response.StatusCode/100 == 2 || asked.over != nil && response.StatusCode == http.StatusSwitchingProtocols {
		return response, nil
	}
	defer response.Body.Close()
	return nil, c.refusalIn(response)
}

func (c *Client) introduce(header http.Header, now try) {
	header.Set("Authorization", bearerPrefix+string(c.token))
	header.Set(headerClient, "go/"+Version)
	if seen := c.seen.Load(); seen > 0 {
		header.Set(headerPosition, strconv.FormatInt(seen, 10))
	}
	if !now.answerBy.IsZero() {
		header.Set(headerWithin, millisOf(time.Until(now.answerBy)))
	}
}

func (c *Client) saw(position string) {
	at, err := strconv.ParseInt(position, 10, 64)
	if err != nil {
		return
	}
	for {
		seen := c.seen.Load()
		if at <= seen || c.seen.CompareAndSwap(seen, at) {
			return
		}
	}
}
