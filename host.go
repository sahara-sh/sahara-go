package sahara

import (
	"context"
	"fmt"
	"iter"
	"net/url"
)

// HostState is where a host is in its life.
type HostState string

// The values of HostState that this client knows.
const (
	// HostStateActive: it is a host of the install.
	HostStateActive HostState = "active"
	// HostStateLost: the install recorded it as lost.
	HostStateLost HostState = "lost"
)

// Host is a handle on one host. It is safe for concurrent use.
type Host struct {
	client *Client
	id     string
}

// Host makes a handle and sends nothing.
func (c *Client) Host(id string) *Host {
	return &Host{client: c, id: id}
}

// ID is the host's ID.
func (h *Host) ID() string { return h.id }

// Format prints the host's ID.
func (h *Host) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Host(%s)", h.id)
}

// Hosts lists the hosts. It reads each page when the loop needs it.
func (c *Client) Hosts(ctx context.Context) iter.Seq2[HostInfo, error] {
	return pages(0, func(cursor string) ([]HostInfo, string, error) {
		page, err := send(ctx, c, listHostsCall(), pageAt(url.Values{}, cursor))
		if err != nil {
			return nil, "", err
		}
		return page.Hosts, page.Cursor, nil
	})
}

// HostInfoOptions is how a host is read.
type HostInfoOptions struct {
	// The least journal position that the answer is as of.
	MinPosition int64
}

// Info reads the host.
func (h *Host) Info(ctx context.Context, options *HostInfoOptions) (*HostInfo, error) {
	if options == nil {
		options = &HostInfoOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	return send(ctx, h.client, readHostCall(h.id), selecting(nil, options.MinPosition))
}

// Cordon stops new placements on the host. A repeat changes nothing.
func (h *Host) Cordon(ctx context.Context) (*Recorded, error) {
	return send(ctx, h.client, cordonCall(h.id), nil)
}

// Uncordon allows new placements on the host again. A repeat changes nothing.
func (h *Host) Uncordon(ctx context.Context) (*Recorded, error) {
	return send(ctx, h.client, uncordonCall(h.id), nil)
}

// ReportGoneOptions is what is said of a host that is gone.
type ReportGoneOptions struct {
	// A note that is kept with the loss.
	Note string
}

// ReportGone says that the host's machine will not come back. Its sandboxes are restored elsewhere at once.
func (h *Host) ReportGone(ctx context.Context, options *ReportGoneOptions) (*Recorded, error) {
	var body gone
	if options != nil {
		body.Note = options.Note
	}
	return send(ctx, h.client, hostGoneCall(h.id, body), nil)
}
