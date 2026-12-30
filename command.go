package sahara

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"
)

// Command is a handle on one command of a sandbox. It is safe for concurrent use.
type Command struct {
	sandbox *Sandbox
	id      string
}

// Command makes a handle and sends nothing. The caller chooses the command's ID.
func (s *Sandbox) Command(id string) *Command {
	return &Command{sandbox: s, id: id}
}

// ID is the command's ID.
func (c *Command) ID() string { return c.id }

// Format prints the command's ID and its sandbox's.
func (c *Command) Format(state fmt.State, _ rune) {
	fmt.Fprintf(state, "sahara.Command(%s in %s)", c.id, c.sandbox.id)
}

// Commands lists the commands that the sandbox holds records of, the newest first.
func (s *Sandbox) Commands(ctx context.Context) iter.Seq2[CommandInfo, error] {
	return pages(0, func(string) ([]CommandInfo, string, error) {
		list, err := send(ctx, s.client, listCommandsCall(s.id), nil)
		if err != nil {
			return nil, "", err
		}
		return list.Commands, "", nil
	})
}

// CommandOptions is how a command starts.
type CommandOptions struct {
	// Entries of its environment, beside the guest's own.
	Env map[string]string
	// The directory it runs in.
	Dir string
	// How long it may run before the guest ends it. No limit when nil.
	TimeLimit *time.Duration
	// Text for its standard input.
	Input string
	// Whether its standard input stays open for WriteInput.
	Stdin bool
	// How long the start waits for the command to end. It can answer earlier.
	Wait time.Duration
	// The sandbox's boot that it may start in. The boot of now when zero. A
	// start that is made again with the same boot cannot run the command twice.
	Boot int64
}

// Start starts a shell line. A command that runs under this ID already is not started again.
func (c *Command) Start(ctx context.Context, line string, options *CommandOptions) (*CommandInfo, error) {
	return c.startWith(ctx, runCommand{Shell: line}, options)
}

// StartProgram starts a program with its arguments, as Start does, with no shell.
func (c *Command) StartProgram(ctx context.Context, program []string, options *CommandOptions) (*CommandInfo, error) {
	return c.startWith(ctx, runCommand{Program: program}, options)
}

func (c *Command) startWith(ctx context.Context, run runCommand, options *CommandOptions) (*CommandInfo, error) {
	if options == nil {
		options = &CommandOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	run.Boot, run.Env, run.Cwd, run.TimeLimit = options.Boot, options.Env, options.Dir, options.TimeLimit
	run.Input, run.Stdin, run.Wait = options.Input, options.Stdin, options.Wait
	if err := checkText(run); err != nil {
		return nil, err
	}
	if run.Boot == 0 {
		info, err := c.sandbox.Info(ctx, nil)
		if err != nil {
			return nil, err
		}
		run.Boot = info.Boot
	}
	return c.start(ctx, run)
}

func (c *Command) start(ctx context.Context, run runCommand) (*CommandInfo, error) {
	sent := startCommandCall(c.sandbox.id, c.id, run)
	hold := min(run.Wait, commandWait)
	if deadline, bounded := ctx.Deadline(); bounded {
		hold = max(0, min(hold, time.Until(deadline)))
	}
	started, err := ask(ctx, c.sandbox.client, sent.route, pace{hold: hold}, func(left time.Duration) (call[CommandInfo], url.Values) {
		run.Wait = left
		sent.body = run
		return sent, nil
	})
	if refused, ok := errors.AsType[*APIError](err); ok && refused.Reason == ReasonCommandEnded && errors.Is(err, ErrNoAnswer) {
		return c.Info(ctx)
	}
	return started, err
}

func checkText(run runCommand) error {
	texts := append([]string{run.Shell, run.Cwd, run.Input}, run.Program...)
	for name, value := range run.Env {
		texts = append(texts, name, value)
	}
	for _, text := range texts {
		if !utf8.ValidString(text) {
			return fmt.Errorf("%w: a command, its directory, its environment and its input have to be UTF-8 text", ErrNotSent)
		}
	}
	return nil
}

// Info reads the command.
func (c *Command) Info(ctx context.Context) (*CommandInfo, error) {
	return send(ctx, c.sandbox.client, readCommandCall(c.sandbox.id, c.id), nil)
}

// Wait waits until the command does not run any more. Its State says how it ended.
func (c *Command) Wait(ctx context.Context) (*CommandInfo, error) {
	for {
		info, err := sendWait(ctx, c.sandbox.client, waitCommandCall(c.sandbox.id, c.id), url.Values{})
		if err != nil {
			return nil, err
		}
		if info.State != CommandStateRunning {
			return info, nil
		}
	}
}

// SignalOptions is what comes after a signal.
type SignalOptions struct {
	// How long after the signal the guest kills the command if it still runs. Not at all when nil.
	KillAfter *time.Duration
}

// Signal sends a signal to every process of the command. It is sent once:
// after an error that is ErrNoAnswer it can have arrived.
func (c *Command) Signal(ctx context.Context, signal Signal, options *SignalOptions) (*CommandInfo, error) {
	body := signalCommand{Signal: signal}
	if options != nil {
		body.KillAfter = options.KillAfter
	}
	return sendOnce(ctx, c.sandbox.client, signalCommandCall(c.sandbox.id, c.id, body))
}

// InputOptions is how input is written.
type InputOptions struct {
	// Whether standard input is closed after the bytes.
	Close bool
}

// WriteInput writes bytes to the command's standard input at an offset, which
// is how many bytes were written before them. A repeat changes nothing.
func (c *Command) WriteInput(ctx context.Context, offset int64, data []byte, options *InputOptions) (*InputWritten, error) {
	if err := checkNumber("offset", offset); err != nil {
		return nil, err
	}
	query := url.Values{
		"offset": {strconv.FormatInt(offset, 10)},
		"close":  {strconv.FormatBool(options != nil && options.Close)},
	}
	return uploaded[InputWritten](ctx, c.sandbox.client, commandInputRoute(c.sandbox.id, c.id), query, data)
}
