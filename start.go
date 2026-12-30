package sahara

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
)

// Start creates a sandbox and waits until it is ready. It waits for a snapshot that is still being taken. A start that fails closes what it made.
func (c *Client) Start(ctx context.Context, options *CreateOptions) (*Sandbox, error) {
	asked := c.Sandbox(NewSandboxID())
	created, maybeMade, err := asked.createOnceStored(ctx, options)
	if err != nil {
		if maybeMade {
			err = asked.closeAfter(ctx, options, err)
		}
		return nil, err
	}
	sandbox := c.Sandbox(created.Sandbox.ID)
	if err := sandbox.waitReady(ctx, &created.Sandbox); err != nil {
		return nil, sandbox.closeAfter(ctx, options, err)
	}
	return sandbox, nil
}

// Create creates the sandbox under the handle's ID. A repeat changes nothing.
func (s *Sandbox) Create(ctx context.Context, options *CreateOptions) (*Created, error) {
	if options == nil {
		options = &CreateOptions{}
	}
	return send(ctx, s.client, createSandboxCall(s.id, *options), nil)
}

func (s *Sandbox) createOnceStored(ctx context.Context, options *CreateOptions) (created *Created, maybeMade bool, err error) {
	for {
		created, err = s.Create(ctx, options)
		if err == nil {
			return created, true, nil
		}
		maybeMade = maybeMade || mayHaveHappened(err)
		refused, ok := errors.AsType[*APIError](err)
		if !ok || refused.Kind != ErrorKindNotReady || options == nil || options.Snapshot == "" {
			return nil, maybeMade, err
		}
		if _, waitErr := s.client.Snapshot(options.Snapshot).waitTaken(ctx); waitErr != nil {
			return nil, maybeMade, snapshotNotAwaited(ctx, err, waitErr)
		}
	}
}

func snapshotNotAwaited(ctx context.Context, refused, waitErr error) error {
	err := fmt.Errorf("%w; the wait for its snapshot ended: %v", refused, waitErr)
	if ended := endOf(ctx); ended != nil {
		err = fmt.Errorf("%w: %w", err, ended)
	}
	return err
}

// WaitReady waits until the sandbox is ready, and fails if it closes or cannot start.
func (s *Sandbox) WaitReady(ctx context.Context) error {
	info, err := s.Info(ctx, nil)
	if err != nil {
		return err
	}
	return s.waitReady(ctx, info)
}

func (s *Sandbox) waitReady(ctx context.Context, seen *SandboxInfo) error {
	for {
		switch {
		case seen.Phase == PhaseClosing, seen.Phase == PhaseClosed, seen.Diagnosis.Cause == CauseStartFailing:
			return s.notReady(seen, nil)
		case seen.Phase != PhasePending && seen.Phase != PhaseStarting:
			s.boot.Store(seen.Boot)
			return nil
		}
		info, err := sendWait(ctx, s.client, readSandboxCall(s.id), url.Values{"wait": {"ready"}})
		if err != nil && ctx.Err() != nil {
			return s.notReady(seen, err)
		}
		if err != nil {
			return err
		}
		seen = info
	}
}

func (s *Sandbox) notReady(seen *SandboxInfo, ended error) error {
	why := seen.Diagnosis.Summary
	if why == "" {
		why = "it is " + string(seen.Phase)
	}
	return &SandboxError{Kind: SandboxErrorKindNotReady, SandboxID: s.id, Message: "is not ready: " + why, Diagnosis: seen.Diagnosis, Err: ended}
}

func (s *Sandbox) closeAfter(ctx context.Context, options *CreateOptions, failure error) error {
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.client.patienceToClose())
	closed := make(chan error, 1)
	go func() {
		defer cancel()
		closed <- s.leaveNone(closing, options)
	}()
	select {
	case err := <-closed:
		if err == nil {
			return failure
		}
	case <-ctx.Done():
	}
	return fmt.Errorf("%w; sandbox %s may still run: close it by this ID if it is not wanted", failure, s.id)
}

func (s *Sandbox) leaveNone(ctx context.Context, options *CreateOptions) error {
	err := s.Close(ctx)
	if refused, ok := errors.AsType[*APIError](err); !ok || refused.Reason != ReasonUnknownSandbox {
		return err
	}
	if _, err := s.Create(ctx, options); err != nil {
		return err
	}
	return s.Close(ctx)
}

func (c *Client) patienceToClose() time.Duration {
	if c.patience < 0 {
		return defaultPatience
	}
	return c.patience
}
