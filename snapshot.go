package sahara

import (
	"context"
	"fmt"
)

// Snapshot is a handle on one snapshot. It is safe for concurrent use.
type Snapshot struct {
	client *Client
	id     string
}

// Snapshot makes a handle and sends nothing.
func (c *Client) Snapshot(id string) *Snapshot {
	return &Snapshot{client: c, id: id}
}

// ID is the snapshot's ID.
func (s *Snapshot) ID() string { return s.id }

// Format prints the snapshot's ID.
func (s *Snapshot) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Snapshot(%s)", s.id)
}

// Info reads the snapshot.
func (s *Snapshot) Info(ctx context.Context) (*SnapshotInfo, error) {
	return send(ctx, s.client, readSnapshotCall(s.id), nil)
}

// Delete deletes the snapshot. Deleting a deleted one changes nothing.
func (s *Snapshot) Delete(ctx context.Context) (*Recorded, error) {
	return send(ctx, s.client, deleteSnapshotCall(s.id), nil)
}

// WaitReady waits until the snapshot is stored, and fails with the reason if it cannot be.
func (s *Snapshot) WaitReady(ctx context.Context) (*SnapshotInfo, error) {
	info, err := s.waitTaken(ctx)
	if err != nil {
		return nil, err
	}
	if info.State != SnapshotStateFailed {
		return info, nil
	}
	why := info.Reason
	if why == "" {
		why = "no reason given"
	}
	return nil, &SandboxError{Kind: SandboxErrorKindSnapshotFailed, SandboxID: info.Sandbox, Message: "has a failed snapshot " + s.id + ": " + why}
}

func (s *Snapshot) waitTaken(ctx context.Context) (*SnapshotInfo, error) {
	return waitUntil(ctx, s.client, readSnapshotCall(s.id), "ready", func(info *SnapshotInfo) bool {
		return info.State != SnapshotStateTaking
	})
}

// TakeSnapshot keeps the sandbox's disk and processes, and waits until they are stored. The sandbox runs on.
func (s *Sandbox) TakeSnapshot(ctx context.Context, options *SnapshotOptions) (*SnapshotInfo, error) {
	id := NewSnapshotID()
	if _, err := s.RequestSnapshot(ctx, id, options); err != nil {
		return nil, err
	}
	return s.client.Snapshot(id).WaitReady(ctx)
}

// RequestSnapshot asks for a snapshot under the caller's ID and does not wait. A repeat changes nothing.
func (s *Sandbox) RequestSnapshot(ctx context.Context, id string, options *SnapshotOptions) (*Recorded, error) {
	if options == nil {
		options = &SnapshotOptions{}
	}
	return send(ctx, s.client, takeSnapshotCall(s.id, id, *options), nil)
}
