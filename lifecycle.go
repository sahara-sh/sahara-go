package sahara

import (
	"context"
	"net/url"
)

// Heartbeat starts the sandbox's idle timeout again.
func (s *Sandbox) Heartbeat(ctx context.Context) (*Heartbeat, error) {
	return send(ctx, s.client, heartbeatCall(s.id), nil)
}

// Pause asks for the sandbox to be paused with its memory. The next call to it resumes it.
func (s *Sandbox) Pause(ctx context.Context) (*Recorded, error) {
	return send(ctx, s.client, pauseSandboxCall(s.id), nil)
}

// Move moves the running sandbox to another host. With no host in the options, the install chooses.
func (s *Sandbox) Move(ctx context.Context, options *MoveOptions) (*Recorded, error) {
	var move MoveOptions
	if options != nil {
		move = *options
	}
	if move.ID == "" {
		move.ID = newUnique()
	}
	return send(ctx, s.client, moveSandboxCall(s.id, move), nil)
}

// BootFromDisk boots the paused sandbox from its disk and gives up its memory.
func (s *Sandbox) BootFromDisk(ctx context.Context) (*Recorded, error) {
	return s.Move(ctx, &MoveOptions{FromDisk: true})
}

// WaitClosed waits until the sandbox is closed. It does not close it.
func (s *Sandbox) WaitClosed(ctx context.Context) (*SandboxInfo, error) {
	return waitUntil(ctx, s.client, readSandboxCall(s.id), "closed", func(info *SandboxInfo) bool {
		return info.Phase == PhaseClosed
	})
}

// WaitPaused waits while a pause is to come. The Pause of its answer is empty if the pause was dropped.
func (s *Sandbox) WaitPaused(ctx context.Context) (*SandboxInfo, error) {
	return waitUntil(ctx, s.client, readSandboxCall(s.id), "paused", func(info *SandboxInfo) bool {
		return info.Pause != PauseStateAsked
	})
}

func waitUntil[Answer any](ctx context.Context, client *Client, read call[Answer], wait string, settled func(*Answer) bool) (*Answer, error) {
	for {
		answer, err := sendWait(ctx, client, read, url.Values{"wait": {wait}})
		if err != nil {
			return nil, err
		}
		if settled(answer) {
			return answer, nil
		}
	}
}
