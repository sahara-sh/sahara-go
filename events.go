package sahara

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const headerLastEvent = "Last-Event-ID"

// EventsOptions is which events a watch gives.
type EventsOptions struct {
	// The one sandbox. It goes with no labels and no host.
	SandboxID string
	// The one host, with the sandboxes on it or on their way to it. Only an operator's watch takes it.
	HostID string
	// The labels that a sandbox or a host has to carry, each with this value.
	Labels map[string]string
	// The kinds of event. None is every kind.
	Kinds []EventKind
	// The ID of the event to start after. Empty is from the oldest that is kept.
	After string
	// Whether to end after the events that are kept now.
	NoFollow bool
	// Whether to watch as an operator: every kind of event, of sandboxes and of hosts.
	Operator bool
}

// WatchOverflowError is a watch whose next events are no longer kept.
type WatchOverflowError struct {
	// The journal position that the install keeps events from.
	KeptFrom int64
}

// Error says from where the install keeps events.
func (e *WatchOverflowError) Error() string {
	return fmt.Sprintf("the events after the last one seen are no longer kept: the install keeps them from position %d", e.KeptFrom)
}

// Events watches events until the loop or the context ends. A watch that is cut goes on after its last event.
func (c *Client) Events(ctx context.Context, options *EventsOptions) iter.Seq2[Event, error] {
	if options == nil {
		options = &EventsOptions{}
	}
	route := eventsRoute()
	if options.Operator {
		route = operatorEventsRoute()
	}
	started := watch{client: c, route: route, query: options.query(), follows: !options.NoFollow, last: options.After}
	return func(yield func(Event, error) bool) {
		current := started
		if err := current.run(ctx, func(event Event) bool { return yield(event, nil) }); err != nil {
			yield(Event{}, err)
		}
	}
}

func (o *EventsOptions) query() url.Values {
	query := selecting(o.Labels, 0)
	query.Set("follow", strconv.FormatBool(!o.NoFollow))
	if o.SandboxID != "" {
		query.Set("sandbox", o.SandboxID)
	}
	if o.HostID != "" {
		query.Set("host", o.HostID)
	}
	if len(o.Kinds) > 0 {
		kinds := make([]string, len(o.Kinds))
		for i, kind := range o.Kinds {
			kinds[i] = string(kind)
		}
		query.Set("kind", strings.Join(kinds, ","))
	}
	return query
}

type watch struct {
	client  *Client
	route   route
	query   url.Values
	follows bool
	last    string
}

func (w *watch) run(ctx context.Context, give func(Event) bool) error {
	var until time.Time
	for repeat := 0; ; repeat++ {
		stream, err := w.open(ctx, until)
		if err != nil {
			return err
		}
		err = w.read(ctx, stream, give)
		stream.close()
		if err == nil {
			return nil
		}
		cut, isCut := errors.AsType[*lostError](err)
		if !isCut {
			return w.route.failed(err)
		}
		if stream.heard || until.IsZero() {
			repeat, until = 0, time.Now().Add(w.client.patience)
		}
		wait := pauseBefore(repeat, nil)
		if !w.follows || !time.Now().Add(wait).Before(until) {
			return w.route.failed(fmt.Errorf("%w: %w", ErrNoAnswer, cut.public()))
		}
		pauseFor(ctx, wait)
		if ended := endOf(ctx); ended != nil {
			return w.route.failed(ended)
		}
	}
}

func (w *watch) open(ctx context.Context, until time.Time) (*liveStream, error) {
	header := http.Header{}
	if w.last != "" {
		header.Set(headerLastEvent, w.last)
	}
	return w.client.openLive(ctx, request{route: w.route, query: w.query, header: header, until: until})
}

func (w *watch) read(ctx context.Context, stream *liveStream, give func(Event) bool) error {
	for {
		said, err := stream.next()
		if ended := endOf(ctx); ended != nil {
			return ended
		}
		if errors.Is(err, io.EOF) && !w.follows {
			return nil
		}
		if err != nil {
			return &lostError{cause: fmt.Errorf("the stream was cut: %w", err), sent: true}
		}
		if said.name == eventOverflow {
			return overflowIn(said.data)
		}
		event, err := eventIn(said.data)
		if err != nil {
			return err
		}
		if event == nil {
			continue
		}
		w.last = event.ID
		if !give(*event) {
			return nil
		}
	}
}

func garbled(why error) error {
	return &lostError{cause: fmt.Errorf("the stream is garbled: %w", why), sent: true}
}

func overflowIn(data string) error {
	var overflow struct {
		KeptFrom *int64 `json:"kept_from"`
	}
	if err := json.Unmarshal([]byte(data), &overflow); err != nil {
		return garbled(fmt.Errorf("the overflow is not JSON: %w", err))
	}
	if overflow.KeptFrom == nil {
		return garbled(errors.New("the overflow has no kept_from"))
	}
	return &WatchOverflowError{KeptFrom: *overflow.KeptFrom}
}

func eventIn(data string) (*Event, error) {
	var named struct {
		ID   string    `json:"id"`
		Kind EventKind `json:"kind"`
	}
	err := json.Unmarshal([]byte(data), &named)
	if _, foreign := errors.AsType[*json.UnmarshalTypeError](err); foreign {
		return nil, nil
	}
	if err != nil {
		return nil, garbled(fmt.Errorf("an event is not JSON: %w", err))
	}
	if named.ID == "" || named.Kind == "" {
		return nil, nil
	}
	event := new(Event)
	if err := json.Unmarshal([]byte(data), event); err != nil {
		return nil, fmt.Errorf("%w: event %s: %w", ErrUnreadable, named.ID, err)
	}
	return event, nil
}
