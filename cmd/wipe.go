package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/secret"
)

// wipeWord is what a person types to confirm a wipe. A word rather than a y/n
// answer, since the wipe cannot be undone and a reflexive "y" is too easy.
const wipeWord = "wipe"

// wipePlan is what a wipe would remove.
type wipePlan struct {
	// Files are the paths whotoask wrote under the data directory, present now.
	Files []string
	// Credentials are the keychain entries whotoask stored, present now.
	Credentials []string
	// Unread are the keychain entries that could not be read, so each may or may not
	// be there. A wipe tries to delete them all the same.
	Unread []string
	// NoKeychain reports that no keychain answers on this machine.
	NoKeychain bool
}

// empty reports whether there is nothing to remove.
func (p wipePlan) empty() bool {
	return len(p.Files) == 0 && len(p.Credentials) == 0 && len(p.Unread) == 0
}

// newWipeCmd builds the wipe command, which removes every file whotoask writes
// under the data directory and every credential it stored in the keychain.
func newWipeCmd(opts *options) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "wipe",
		Short: "Delete everything whotoask stored on this machine",
		Long: `Delete every file whotoask writes under the data directory and every
credential whotoask connect saved in the OS keychain. The index, its sources,
remembered conversations and their archive, feedback, facts, the refresh config,
and the attestation signing key all go. It lists what it will remove and asks
you to type "wipe" first; --yes skips the question for scripts.

Files whotoask did not write are left in place, so pointing --data-dir at a
shared directory never deletes anything else. Environment variables and a
scheduled refresh are outside its reach, and it names any that remain.`,
		Example: `  whotoask wipe
  whotoask wipe --data-dir /var/lib/whotoask --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.ErrOrStderr()
			plan, err := planWipe(opts)
			if err != nil {
				return err
			}
			if plan.empty() {
				credentials := " and no stored credentials"
				if plan.NoKeychain {
					credentials = ""
				}
				fmt.Fprintf(out, "nothing to wipe: no whotoask files in %s%s\n", opts.dataDir, credentials)
				warnWipeLeftovers(out, plan)
				return nil
			}
			printWipePlan(out, plan)
			if !yes && !confirmWipe(cmd.InOrStdin(), out) {
				fmt.Fprintln(out, "left everything as it was")
				return nil
			}
			files, credentials, err := runWipe(opts, plan)
			fmt.Fprintf(out, "wiped %d files and %d stored credentials\n", files, credentials)
			warnWipeLeftovers(out, plan)
			return err
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Wipe without asking.")
	return cmd
}

// planWipe lists the files and credentials present now that a wipe removes.
// The file half is the engine's, so an app wipes the same files.
func planWipe(opts *options) (wipePlan, error) {
	files, err := engine.PlanWipe(opts.dir())
	if err != nil {
		return wipePlan{}, err
	}
	plan := wipePlan{Files: files}
	keychain := opts.secrets()
	for _, name := range credentialNames() {
		stored, err := keychain.Stored(name)
		switch {
		case errors.Is(err, secret.ErrNoKeychain):
			plan.NoKeychain = true
			return plan, nil
		case err != nil:
			plan.Unread = append(plan.Unread, name)
		case stored:
			plan.Credentials = append(plan.Credentials, name)
		}
	}
	return plan, nil
}

// credentialNames returns every credential name whotoask connect can store,
// sorted and without duplicates.
func credentialNames() []string {
	var names []string
	for _, spec := range connectSpecs() {
		for _, cf := range spec.creds {
			names = append(names, cf.env)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// printWipePlan writes what a wipe would remove.
func printWipePlan(w io.Writer, plan wipePlan) {
	fmt.Fprintln(w, "This deletes, and it cannot be undone:")
	for _, f := range plan.Files {
		fmt.Fprintf(w, "  %s\n", f)
	}
	for _, c := range plan.Credentials {
		fmt.Fprintf(w, "  keychain: %s\n", c)
	}
	for _, c := range plan.Unread {
		fmt.Fprintf(w, "  keychain: %s, if it is there; the keychain could not be read\n", c)
	}
}

// confirmWipe asks the person to type the wipe word and reports whether they
// did. Anything else, including closed input, declines.
func confirmWipe(in io.Reader, w io.Writer) bool {
	fmt.Fprintf(w, "Type %q to delete these: ", wipeWord)
	var answer string
	if _, err := fmt.Fscanln(in, &answer); err != nil {
		return false
	}
	return strings.TrimSpace(answer) == wipeWord
}

// runWipe removes every file whotoask keeps, then the data directory itself when
// nothing else is left in it, then every planned credential, and returns how many
// files and credentials went. It removes everything it can before reporting, so one
// stuck file does not leave the rest behind. The error names every credential that
// may remain.
func runWipe(opts *options, plan wipePlan) (files, credentials int, err error) {
	removed, err := engine.Wipe(opts.dir())
	errs := []error{err}
	keychain := opts.secrets()
	var remain []string
	var refused error
	for _, name := range slices.Concat(plan.Credentials, plan.Unread) {
		err := keychain.Delete(name)
		switch {
		case err == nil:
			credentials++
		case !errors.Is(err, secret.ErrNotFound):
			remain, refused = append(remain, name), err
		}
	}
	if len(remain) > 0 {
		errs = append(errs, fmt.Errorf("the keychain refused, so these credentials may still be in it: %s. "+
			"Unlock it and run `whotoask wipe` again: %w", strings.Join(remain, ", "), refused))
	}
	return len(removed), credentials, errors.Join(errs...)
}

// warnWipeLeftovers names what a wipe cannot reach: a keychain that never answered,
// credentials still set in the environment, and a scheduled refresh that would
// rebuild the index.
func warnWipeLeftovers(w io.Writer, plan wipePlan) {
	if plan.NoKeychain {
		fmt.Fprintln(w, "no keychain answers here, so none was checked; if you saved a token in a desktop "+
			"session on this machine, run whotoask wipe there too")
	}
	for _, name := range credentialNames() {
		if os.Getenv(name) != "" {
			fmt.Fprintf(w, "%s is still set in your environment; unset it yourself\n", name)
		}
	}
	for _, name := range []string{keyring.EnvKey, keyring.EnvPassphrase} {
		if os.Getenv(name) != "" {
			fmt.Fprintf(w, "%s is still set in your environment; unset it yourself\n", name)
		}
	}
	if plist, err := schedulePlistPath(); err == nil {
		if _, err := os.Stat(plist); err == nil {
			fmt.Fprintln(w, "a weekly refresh is still scheduled; remove it with: whotoask schedule --remove")
		}
	}
}
