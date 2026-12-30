package sahara

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// Design, paces: the install holds one wait for 60 seconds at most, so a wait asks for what it gives.
const waitStep = 60 * time.Second

func holdFor(ctx context.Context) time.Duration {
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return waitStep
	}
	return max(0, min(waitStep, time.Until(deadline)))
}

func sendWait[Answer any](ctx context.Context, client *Client, sent call[Answer], query url.Values) (*Answer, error) {
	return ask(ctx, client, sent.route, pace{hold: holdFor(ctx)}, func(left time.Duration) (call[Answer], url.Values) {
		query.Set("within_ms", millisOf(left))
		return sent, query
	})
}

func millisOf(span time.Duration) string {
	return strconv.FormatInt(max(0, span).Milliseconds(), 10)
}
