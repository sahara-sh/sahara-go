package sahara

import (
	"context"
	"errors"
	"time"
)

// Contract, shapes: what os/exec gives as the exit code of a process that did not exit by itself.
const notExited = -1

// RunOptions is how a command runs.
type RunOptions struct {
	// Entries of its environment, beside the guest's own.
	Env map[string]string
	// The directory it runs in.
	Dir string
	// How long it may run before the guest ends it. No limit when nil.
	TimeLimit *time.Duration
	// Text for its standard input.
	Input string
}

// RunResult is how a command ended.
type RunResult struct {
	// The exit code, or -1 if the command did not exit by itself.
	ExitCode int
	// Everything it wrote to standard output.
	Stdout string
	// Everything it wrote to standard error.
	Stderr string
	// The command as the guest holds it.
	Command CommandInfo
}

// Run runs a shell line and waits until it ends. A non-zero exit is a result, not an error.
func (s *Sandbox) Run(ctx context.Context, line string, options *RunOptions) (*RunResult, error) {
	if options == nil {
		options = &RunOptions{}
	}
	run := runCommand{
		Shell:     line,
		Env:       options.Env,
		Cwd:       options.Dir,
		TimeLimit: options.TimeLimit,
		Input:     options.Input,
	}
	if err := checkText(run); err != nil {
		return nil, err
	}
	result, err := s.runInBoot(ctx, run)
	if refused, ok := errors.AsType[*APIError](err); ok && refused.Reason == ReasonBootChanged && !errors.Is(err, ErrNoAnswer) {
		return s.runInBoot(ctx, run)
	}
	return result, err
}

func (s *Sandbox) runInBoot(ctx context.Context, run runCommand) (*RunResult, error) {
	boot, err := s.knownBoot(ctx)
	if err != nil {
		return nil, err
	}
	command := s.Command(newUnique())
	run.Boot, run.Wait = boot, waitStep
	ended, err := command.start(ctx, run)
	if err != nil {
		s.boot.CompareAndSwap(boot, 0)
		if errors.Is(err, ErrNotSent) {
			return nil, err
		}
		return nil, command.canceled(ctx, err)
	}
	if ended.State == CommandStateRunning {
		if ended, err = command.Wait(ctx); err != nil {
			return nil, command.canceled(ctx, err)
		}
	}
	result, err := command.result(ctx, ended)
	if err != nil {
		return nil, command.canceled(ctx, err)
	}
	return result, nil
}

func (c *Command) canceled(ctx context.Context, err error) error {
	if ended := ctx.Err(); ended != nil && errors.Is(err, ended) {
		return &RunCanceledError{SandboxID: c.sandbox.id, CommandID: c.id, Err: err}
	}
	return err
}

func (s *Sandbox) knownBoot(ctx context.Context) (int64, error) {
	if boot := s.boot.Load(); boot != 0 {
		return boot, nil
	}
	info, err := s.Info(ctx, nil)
	if err != nil {
		return 0, err
	}
	s.boot.Store(info.Boot)
	return info.Boot, nil
}

func (c *Command) result(ctx context.Context, ended *CommandInfo) (*RunResult, error) {
	switch ended.State {
	case CommandStateLost:
		return nil, &SandboxError{Kind: SandboxErrorKindCommandLost, SandboxID: c.sandbox.id, Message: "lost command " + c.id + ": it booted again while the command ran"}
	case CommandStateFailed:
		return nil, &SandboxError{Kind: SandboxErrorKindCommandNotStarted, SandboxID: c.sandbox.id, Message: "did not run command " + c.id + ": " + ended.Failure}
	}
	stdout, err := c.wholeOutput(ctx, outputStreamStdout, ended.Stdout, ended.StdoutData)
	if err != nil {
		return nil, err
	}
	stderr, err := c.wholeOutput(ctx, outputStreamStderr, ended.Stderr, ended.StderrData)
	if err != nil {
		return nil, err
	}
	result := &RunResult{ExitCode: notExited, Stdout: string(stdout), Stderr: string(stderr), Command: *ended}
	if ended.ExitCode != nil {
		result.ExitCode = *ended.ExitCode
	}
	return result, nil
}
