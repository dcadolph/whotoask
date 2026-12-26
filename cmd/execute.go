// Package cmd implements the whotoask command-line interface.
package cmd

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/prompt"
)

// Execute runs the whotoask root command and returns any error to the caller. It
// installs one signal-aware context so an interrupt or termination cancels
// whatever is running, from a long index or ask to a long-lived serve or bot, and
// ends a prompt or a read of standard input. After the first one the signals work
// as usual again, so a second Ctrl-C stops a command that does not wind down. A
// closed terminal cancels too, unless the command was started to outlive it.
func Execute() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)
	if !signal.Ignored(syscall.SIGHUP) {
		// A closing terminal can send this twice, so it stays caught while the
		// command cleans up.
		var release context.CancelFunc
		ctx, release = signal.NotifyContext(ctx, syscall.SIGHUP)
		defer release()
	}
	in := prompt.NewInput(ctx, os.Stdin)
	root := newRootCmd()
	root.SetIn(in)
	err := root.ExecuteContext(ctx)
	if in.Interrupted() {
		// A prompt cut short reads as a no, which is not what the person said.
		return ctx.Err()
	}
	return err
}

// ErrorText returns an error Execute gave as the command line prints it. A source
// whose host did not answer is named ahead of what to check, with the cause in
// brackets after it.
func ErrorText(err error) string { return engine.Detail(err) }
