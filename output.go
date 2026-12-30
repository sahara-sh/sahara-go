package sahara

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/url"
	"strconv"
	"time"
)

// OutputOptions is how a command's output is read.
type OutputOptions struct {
	// Where the read starts. The first byte that is still held when nil.
	Offset *int64
	// Whether the read ends with what there is now, and not with the command.
	NoFollow bool
}

// OutputGapError is output that the guest dropped before it was read. A read from KeptFrom goes on.
type OutputGapError struct {
	// The offset of the first byte that is missing.
	Offset int64
	// The offset of the first byte that is still held.
	KeptFrom int64
	// How many bytes are missing.
	Missing int64
}

// Error says which bytes are missing.
func (e *OutputGapError) Error() string {
	return fmt.Sprintf("%d bytes of output, from offset %d to %d, are no longer held", e.Missing, e.Offset, e.KeptFrom)
}

// Output is one read of a command's output. A read that is cut goes on by
// itself with the next byte. One goroutine can use it at a time, but Close can
// be called at any time.
type Output struct {
	command  *Command
	stream   outputStream
	noFollow bool
	ctx      context.Context
	stop     context.CancelCauseFunc

	reading   *outputReading
	at        int64
	pending   []byte
	boot      int64
	end       outputEnd
	final     error
	seenEnded bool

	cut    error
	cutAt  time.Time
	repeat int
}

type outputReading struct {
	*liveStream
	start  int64
	digest hash.Hash
}

// Stdout reads the command's standard output until the command ends. The
// context ends the whole read, and Close lets go of it.
func (c *Command) Stdout(ctx context.Context, options *OutputOptions) (*Output, error) {
	return c.output(ctx, outputStreamStdout, options)
}

// Stderr reads the command's standard error, as Stdout does.
func (c *Command) Stderr(ctx context.Context, options *OutputOptions) (*Output, error) {
	return c.output(ctx, outputStreamStderr, options)
}

func (c *Command) output(ctx context.Context, stream outputStream, options *OutputOptions) (*Output, error) {
	if options == nil {
		options = &OutputOptions{}
	}
	if err := checkNumbers(options); err != nil {
		return nil, err
	}
	output := c.newOutput(ctx, stream, options)
	if err := output.openFirst(options.Offset == nil); err != nil {
		output.Close()
		return nil, err
	}
	return output, nil
}

func (c *Command) newOutput(ctx context.Context, stream outputStream, options *OutputOptions) *Output {
	output := &Output{command: c, stream: stream, noFollow: options.NoFollow}
	output.ctx, output.stop = context.WithCancelCause(ctx)
	if options.Offset != nil {
		output.at = *options.Offset
	}
	return output
}

func (o *Output) openFirst(anywhere bool) error {
	if anywhere {
		info, err := o.command.Info(o.ctx)
		if err != nil {
			return err
		}
		o.at = info.sizeOf(o.stream).KeptFrom
	}
	err := o.open(time.Time{})
	for o.reading == nil {
		gap, dropped := errors.AsType[*OutputGapError](err)
		switch {
		case anywhere && dropped:
			o.at = gap.KeptFrom
			err = o.open(time.Time{})
		case err != nil:
			return err
		default:
			err = o.reopen()
		}
	}
	return nil
}

func (c *CommandInfo) sizeOf(stream outputStream) OutputSize {
	if stream == outputStreamStderr {
		return c.Stderr
	}
	return c.Stdout
}

// Offset is the offset after the last byte that was read.
func (o *Output) Offset() int64 { return o.at - int64(len(o.pending)) }

// Boot is the sandbox's boot that the output is read in.
func (o *Output) Boot() int64 { return o.boot }

// Complete says, at the end of the read, if the command has ended and this was the end of its output.
func (o *Output) Complete() bool { return o.end.Complete }

// Lost says, at the end of the read, if some of what the command wrote may be
// missing: the command was lost with its host, or the sandbox's disk refused it.
func (o *Output) Lost() bool { return o.end.Lost }

// Close ends the read and lets go of its connection.
func (o *Output) Close() error {
	o.stop(fs.ErrClosed)
	return nil
}

// Read reads the next bytes and waits for them. It gives io.EOF at the end, and
// an *OutputGapError where bytes were dropped.
func (o *Output) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	for {
		switch {
		case o.final != nil:
			return 0, o.final
		case o.ctx.Err() != nil:
			o.finish(o.stopped())
		case len(o.pending) > 0:
			n := copy(data, o.pending)
			o.pending = o.pending[n:]
			return n, nil
		default:
			if err := o.advance(); err != nil {
				o.finish(err)
			}
		}
	}
}

func (o *Output) stopped() error {
	if context.Cause(o.ctx) == fs.ErrClosed {
		return fs.ErrClosed
	}
	return endOf(o.ctx)
}

func (o *Output) finish(why error) {
	o.letGo()
	o.stop(nil)
	o.final = why
	if o.final != io.EOF && o.final != fs.ErrClosed {
		o.final = fmt.Errorf("the read of %s of command %s at offset %d: %w", o.stream, o.command.id, o.Offset(), why)
	}
}

func (o *Output) letGo() {
	if o.reading != nil {
		o.reading.close()
		o.reading = nil
	}
}

func (o *Output) advance() error {
	if o.reading == nil {
		return o.reopen()
	}
	event, err := o.reading.next()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		if o.reading.heard {
			o.sayAlive()
		}
		o.takeAsCut((&lostError{cause: err}).public())
		return nil
	}
	switch event.name {
	case eventOutputPart:
		o.take(event.data)
	case eventOutputEnd:
		return o.takeEnd(event.data)
	}
	return nil
}

func (o *Output) sayAlive() {
	o.cutAt, o.repeat = time.Time{}, 0
}

func (o *Output) takeAsCut(why error) {
	o.letGo()
	o.cut = why
	if o.cutAt.IsZero() {
		o.cutAt = time.Now()
	}
}

func (o *Output) take(data string) {
	var chunk outputChunk
	if err := json.Unmarshal([]byte(data), &chunk); err != nil {
		o.takeAsCut(fmt.Errorf("the read is garbled: %w", err))
		return
	}
	if chunk.Offset != o.at {
		o.takeAsCut(fmt.Errorf("the read is garbled: offset %d came at %d", chunk.Offset, o.at))
		return
	}
	o.reading.digest.Write(chunk.Data)
	o.pending = chunk.Data
	o.at += int64(len(chunk.Data))
	o.sayAlive()
}

func (o *Output) takeEnd(data string) error {
	var end outputEnd
	if err := json.Unmarshal([]byte(data), &end); err != nil {
		o.takeAsCut(fmt.Errorf("the read is garbled: %w", err))
		return nil
	}
	if end.Length != o.at || end.SHA256 != hex.EncodeToString(o.reading.digest.Sum(nil)) {
		o.takeAsCut(errors.New("the read is garbled: the bytes are not the ones that the guest sent"))
		return nil
	}
	if end.Complete || o.noFollow || o.hasNoMore() {
		o.end = end
		return io.EOF
	}
	o.takeAsCut(errors.New("the read ended before the command did"))
	return nil
}

func (o *Output) hasNoMore() bool {
	if o.at != o.reading.start {
		return false
	}
	if o.seenEnded {
		return true
	}
	info, err := o.command.Info(o.ctx)
	o.seenEnded = err == nil && info.State != CommandStateRunning
	return false
}

func (o *Output) reopen() error {
	patience := o.command.sandbox.client.patience
	until := o.cutAt.Add(patience)
	wait := pauseBefore(o.repeat, nil)
	o.repeat++
	if patience < 0 || !time.Now().Add(wait).Before(until) {
		return fmt.Errorf("%w: the read was cut: %w", ErrNoAnswer, o.cut)
	}
	pauseFor(o.ctx, wait)
	if o.ctx.Err() != nil {
		return o.stopped()
	}
	err := o.open(until)
	if err != nil && o.ctx.Err() != nil {
		return o.stopped()
	}
	return err
}

func (o *Output) open(until time.Time) error {
	stream, err := o.command.sandbox.client.openLive(o.ctx, request{
		route: commandOutputRoute(o.command.sandbox.id, o.command.id),
		query: url.Values{
			"stream": {string(o.stream)},
			"offset": {strconv.FormatInt(o.at, 10)},
			"follow": {strconv.FormatBool(!o.noFollow)},
		},
		bulk:  true,
		until: until,
	})
	if err != nil {
		return o.gapIn(err)
	}
	boot, err := openingOf(stream, o.at)
	if err != nil {
		stream.close()
		if o.ctx.Err() != nil {
			return o.stopped()
		}
		o.takeAsCut(fmt.Errorf("the read did not open: %w", (&lostError{cause: err}).public()))
		return nil
	}
	o.reading = &outputReading{liveStream: stream, start: o.at, digest: sha256.New()}
	o.boot = boot
	return nil
}

func openingOf(stream *liveStream, from int64) (boot int64, err error) {
	first, err := stream.next()
	if err != nil {
		return 0, err
	}
	if first.name != eventOutputOpen {
		return 0, fmt.Errorf("it began with a %q event", first.name)
	}
	var opening outputOpen
	if err := json.Unmarshal([]byte(first.data), &opening); err != nil {
		return 0, err
	}
	if opening.Offset != from {
		return 0, fmt.Errorf("it began at offset %d and not at %d", opening.Offset, from)
	}
	stream.heard = stream.from.Buffered() > 0
	return opening.Boot, nil
}

func (o *Output) gapIn(refused error) error {
	refusal, ok := errors.AsType[*APIError](refused)
	if !ok || refusal.Reason != ReasonOffsetNotHeld {
		return refused
	}
	info, err := o.command.Info(o.ctx)
	if err != nil {
		return refused
	}
	keptFrom := info.sizeOf(o.stream).KeptFrom
	if keptFrom <= o.at {
		return refused
	}
	return &OutputGapError{Offset: o.at, KeptFrom: keptFrom, Missing: keptFrom - o.at}
}

func (c *Command) wholeOutput(ctx context.Context, stream outputStream, size OutputSize, inline []byte) ([]byte, error) {
	if size.Length == size.KeptFrom {
		return nil, nil
	}
	if size.KeptFrom == 0 && int64(len(inline)) == size.Length {
		return inline, nil
	}
	output := c.newOutput(ctx, stream, &OutputOptions{Offset: &size.KeptFrom})
	defer output.Close()
	output.seenEnded = true
	if err := output.openFirst(false); err != nil {
		return nil, err
	}
	return io.ReadAll(output)
}
