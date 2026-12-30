package sahara

import (
	"context"
	"fmt"
	"sync/atomic"
)

// Sandbox is a handle on one sandbox. It is safe for concurrent use.
type Sandbox struct {
	client *Client
	id     string
	boot   atomic.Int64
}

// Sandbox makes a handle and sends nothing.
func (c *Client) Sandbox(id string) *Sandbox {
	return &Sandbox{client: c, id: id}
}

// ID is the sandbox's ID.
func (s *Sandbox) ID() string { return s.id }

// Format prints the sandbox's ID.
func (s *Sandbox) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Sandbox(%s)", s.id)
}

// InfoOptions is how a sandbox is read.
type InfoOptions struct {
	// The least journal position that the answer is as of.
	MinPosition int64
	// Whether the answer has what an operator reads of it too.
	Explain bool
}

// Info reads the sandbox.
func (s *Sandbox) Info(ctx context.Context, options *InfoOptions) (*SandboxInfo, error) {
	if options == nil {
		options = &InfoOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	query := selecting(nil, options.MinPosition)
	if options.Explain {
		query.Set("explain", "true")
	}
	return send(ctx, s.client, readSandboxCall(s.id), query)
}

// Close closes the sandbox for good. Closing a closed one changes nothing.
func (s *Sandbox) Close(ctx context.Context) error {
	_, err := s.RequestClose(ctx)
	return err
}

// RequestClose closes the sandbox as Close does, and says if that changed anything.
func (s *Sandbox) RequestClose(ctx context.Context) (*Recorded, error) {
	return send(ctx, s.client, closeSandboxCall(s.id), nil)
}
