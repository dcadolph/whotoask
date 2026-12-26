package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// noArgs refuses arguments to a command that takes none, which would otherwise be
// dropped with nothing said. Each repeatable path flag named is offered when it
// was used, since a shell turns a * after it into separate arguments and only the
// first of them belongs to the flag.
func noArgs(pathFlags ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		msg := fmt.Sprintf("%s takes no arguments, and got %s", cmd.CommandPath(), quoteAll(args))
		for _, name := range pathFlags {
			if cmd.Flags().Changed(name) {
				msg += fmt.Sprintf(". --%s takes one path, so repeat it for each: --%s A --%s B. "+
					"A shell turns a * after it into many paths", name, name, name)
			}
		}
		return fmt.Errorf("%w: %s", ErrBadArgs, msg)
	}
}

// quoteAll quotes up to three of args for a message and counts the rest.
func quoteAll(args []string) string {
	const limit = 3
	var quoted []string
	for _, a := range args[:min(len(args), limit)] {
		quoted = append(quoted, fmt.Sprintf("%q", a))
	}
	out := strings.Join(quoted, ", ")
	if n := len(args) - limit; n > 0 {
		out += fmt.Sprintf(", and %d more", n)
	}
	return out
}

// refuseUnknownSubcommands makes every group of commands under root, one that does
// nothing by itself, fail on a name it does not have. Without it a mistyped
// "vault encrypt" prints the help and succeeds, and a script reads that as done.
func refuseUnknownSubcommands(root *cobra.Command) {
	for _, group := range root.Commands() {
		if !group.HasSubCommands() || group.Runnable() {
			continue
		}
		group.SuggestionsMinimumDistance = 2
		group.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			msg := fmt.Sprintf("%s has no command %q", cmd.CommandPath(), args[0])
			if near := cmd.SuggestionsFor(args[0]); len(near) > 0 {
				msg += fmt.Sprintf(". Did you mean %s?", strings.Join(near, " or "))
			}
			return fmt.Errorf("%w: %s", ErrBadArgs, msg)
		}
	}
}
