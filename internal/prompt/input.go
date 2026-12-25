package prompt

import (
	"context"
	"os"
	"sync/atomic"
)

// maxRead bounds the buffer of one Input read, so a caller that offers a large
// one does not have it allocated again on every read.
const maxRead = 64 << 10

// Input is a file, usually standard input, whose reads end when a context does.
// A read of a terminal or an open pipe has no deadline, so without it Ctrl-C
// during a prompt would do nothing until the next line arrived.
type Input struct {
	// ctx ends every read when it is done.
	ctx context.Context
	// f is the file read.
	f *os.File
	// interrupted reports whether a read gave way to ctx.
	interrupted atomic.Bool
}

// NewInput returns an Input that reads f until ctx is done.
func NewInput(ctx context.Context, f *os.File) *Input { return &Input{ctx: ctx, f: f} }

// Interrupted reports whether a read ended because the context did.
func (in *Input) Interrupted() bool { return in.interrupted.Load() }

// Read reads from the file, or returns the context's error once it is done. A
// read left waiting at that moment is abandoned, and what it gets is dropped.
func (in *Input) Read(p []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	buf := make([]byte, min(len(p), maxRead))
	r, err := await(in, func() result {
		n, err := in.f.Read(buf)
		return result{n: n, err: err}
	})
	if err != nil {
		return 0, err
	}
	return copy(p, buf[:r.n]), r.err
}

// await runs read on its own goroutine and returns what it gives, or the
// error of in's context when that is done first.
func await[T any](in *Input, read func() T) (T, error) {
	var zero T
	if err := in.ctx.Err(); err != nil {
		in.interrupted.Store(true)
		return zero, err
	}
	done := make(chan T, 1)
	go func() { done <- read() }()
	select {
	case v := <-done:
		return v, nil
	case <-in.ctx.Done():
		in.interrupted.Store(true)
		return zero, in.ctx.Err()
	}
}
