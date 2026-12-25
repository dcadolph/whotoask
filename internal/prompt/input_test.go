package prompt

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

// TestInputEndsWithContext checks that an Input passes on what its file holds,
// and that a prompt waiting on it returns the context's error once that is done.
func TestInputEndsWithContext(t *testing.T) {
	t.Parallel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := NewInput(ctx, r)
	ui := New(in, io.Discard, io.Discard)

	if _, err := io.WriteString(w, "billing\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := ui.Line("Topic"); got != "billing" || err != nil {
		t.Fatalf("Line = %q, %v, want billing", got, err)
	}
	if in.Interrupted() {
		t.Error("Interrupted() = true for a read that was answered")
	}

	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := ui.Line("Topic"); !errors.Is(err, context.Canceled) {
		t.Errorf("Line after the context ended = %v, want context.Canceled", err)
	}
	if !in.Interrupted() {
		t.Error("Interrupted() = false after a read was cut short")
	}
	if _, err := in.Read(make([]byte, 8)); !errors.Is(err, context.Canceled) {
		t.Errorf("Read after the context ended = %v, want context.Canceled", err)
	}
}
