package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/render"
	"github.com/dcadolph/whotoask/internal/util"
)

// newForgetCmd builds the forget command, which purges one person from
// everything whotoask stores and keeps them out of every later index.
func newForgetCmd(opts *options) *cobra.Command {
	var (
		yes      bool
		allow    bool
		excluded bool
	)
	cmd := &cobra.Command{
		Use:   "forget <email or name>",
		Short: "Purge a person from the index, remembered conversations, facts, and votes",
		Long: `Purge a person from everything whotoask stores on this machine, and keep
them out of every later index.

Their records are removed from the index under every identity they were known
by, references to them are stripped from channel membership and org relations,
their retained conversation notes are deleted, conversations they were alone in
are forgotten entirely, recorded facts naming any of their identities are
removed, the change history stops naming them, every feedback vote cast on
them is deleted, and if they were the record tied to you, that tie goes too.
A conversation with other participants keeps its pointer and loses its
searchable words, since theirs cannot be separated out.

Every identifier they were known by goes on an exclusion list in the data
directory, so re-indexing a source that still holds them leaves them out. The
list stores a salted hash of each identifier and of their full name, never
either one as written, and a person joined to a listed identifier on a later
index is purged whole.
--allow takes one person back off the list, and --excluded prints how many
are on it and never who.

Three caveats:
  - What other people wrote stays and can still name the person, such as a
    channel's topic, a conversation's title, or a word a coworker used.
  - A vote cast on somebody else keeps its question and comment, which can
    name the person. Delete feedback.json to drop every recorded question.
  - Anyone holding the exclusion list and a guess can test the guess, since
    the salt sits in the same file. It keeps the list from being read off as
    names, not from confirming a suspicion.

Examples:
  whotoask forget jane@example.com
  whotoask forget "Jane Roe" --yes
  whotoask forget --allow jane@example.com
  whotoask forget --excluded`,
		Args: func(cmd *cobra.Command, args []string) error {
			if excluded {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case excluded:
				return runForgetExcluded(cmd, opts)
			case allow:
				return runForgetAllow(cmd, opts, args[0])
			}
			return runForgetPerson(cmd, opts, args[0], yes)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Purge without asking.")
	cmd.Flags().BoolVar(&allow, "allow", false,
		"Take the person known by the identifier back off the exclusion list. The next index brings them back.")
	cmd.Flags().BoolVar(&excluded, "excluded", false,
		"Print how many people are on the exclusion list, never who.")
	cmd.MarkFlagsMutuallyExclusive("allow", "excluded")
	return cmd
}

// runForgetExcluded prints how many people are on the exclusion list.
func runForgetExcluded(cmd *cobra.Command, opts *options) error {
	st, err := opts.store()
	if err != nil {
		return err
	}
	e, err := st.LoadExclusions()
	if err != nil {
		return err
	}
	noun := "people are"
	if e.Len() == 1 {
		noun = "person is"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%d %s on the exclusion list\n", e.Len(), noun)
	return nil
}

// runForgetAllow takes the person listed under id off the exclusion list. It
// never echoes the identifier, which until this call was on the list.
func runForgetAllow(cmd *cobra.Command, opts *options, id string) error {
	if _, err := os.Stat(opts.dir().Excluded()); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: nobody is on the exclusion list", ErrBadArgs)
	}
	// The same lock every index write takes, so the list cannot change while a
	// fold is reading it.
	unlock, err := util.LockFile(opts.indexPath() + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := opts.store()
	if err != nil {
		return err
	}
	ok, err := st.Allow(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: that identifier is not on the exclusion list", ErrBadArgs)
	}
	fmt.Fprintln(cmd.ErrOrStderr(),
		"took one person off the exclusion list. The next index brings them back if a source still holds them.")
	return nil
}

// runForgetPerson purges the one person query names from the index, the remembered
// conversations, the recorded facts, the change log, the feedback votes, and the
// record tied to the user, asking first unless yes is set. It lists every identifier the person was known
// by on the exclusion list before the purge, so a purge that stops partway still
// keeps them out of the next index, which finishes the job.
func runForgetPerson(cmd *cobra.Command, opts *options, query string, yes bool) error {
	// Taking the lock creates the data directory, so a purge with no
	// index to purge from would leave a directory and a lock file
	// behind on a machine that had neither. Nothing can be purged in
	// that case anyway, so say so before touching the disk.
	if _, err := os.Stat(opts.indexPath()); err != nil {
		return noIndexError(err)
	}
	// The same lock every index write takes, so a purge cannot interleave
	// with a scheduled refresh and leave the person half-removed.
	unlock, err := util.LockFile(opts.indexPath() + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := opts.store()
	if err != nil {
		return err
	}
	if loadedAt, err := st.LoadSample(); err != nil {
		return err
	} else if !loadedAt.IsZero() {
		return engine.ErrSample
	}
	ix, err := opts.openIndex(cmd)
	if err != nil {
		return noIndexError(err)
	}
	if err := opts.loadSources(ix); err != nil {
		return err
	}
	person, err := forgetTarget(ix.FindPeople(query), query)
	if err != nil {
		return err
	}
	out := cmd.ErrOrStderr()
	label := person.Name
	if person.Email != "" {
		label += " <" + person.Email + ">"
	}
	if !yes && !confirmForget(cmd, label, len(person.Identities)) {
		fmt.Fprintln(out, "left everything as it was")
		return nil
	}

	// The conversations load first, so a store sealed under a passphrase of
	// its own can still be asked for, and the store is taken after it so a
	// passphrase entered to load the index seals everything under that key.
	store, err := opts.openEpisodes(cmd)
	if err != nil {
		return err
	}
	if st, err = opts.store(); err != nil {
		return err
	}
	rep, err := st.ForgetPerson(ix, person, store)
	if err != nil {
		return err
	}

	// The person is on the exclusion list by now, so the summary names nobody.
	fmt.Fprintf(out,
		"forgot one person and listed them so no later index brings them back: %d records removed, "+
			"%d mentions stripped, %d conversations dropped, %d edited, %d facts removed, "+
			"%d change entries edited, %d votes removed, %d saved items removed, "+
			"%d history questions removed\n",
		rep.Records, rep.Mentions, rep.Dropped, rep.Edited, rep.Facts, rep.Changes, rep.Votes,
		rep.Saved, rep.History)
	if rep.Self {
		fmt.Fprintln(out, "they were the record tied to you, so no record is tied now")
	}
	fmt.Fprintln(out, "what other people wrote stays and can still name them, such as a channel's topic, "+
		"a conversation's title, or a word a coworker used")
	return nil
}

// forgetTarget returns the single person a purge names, refusing no match
// and refusing namesakes.
func forgetTarget(people []*model.Person, query string) (*model.Person, error) {
	if len(people) == 0 {
		return nil, fmt.Errorf("%w: no person matches %q", ErrBadArgs, query)
	}
	// A purge must never pick among namesakes: resolving "Jane Roe" to
	// an arbitrary one of two Jane Roes deletes somebody nobody named.
	if len(people) > 1 {
		lines := make([]string, 0, len(people))
		for _, p := range people {
			line := "  " + render.EscapeControls(string(p.ID))
			if p.Email != "" && !strings.EqualFold(p.Email, string(p.ID)) {
				line += " <" + render.EscapeControls(p.Email) + ">"
			}
			lines = append(lines, line)
		}
		return nil, fmt.Errorf(
			"%w: %q names %d people; purge one by email or id:\n%s",
			ErrBadArgs, query, len(people), strings.Join(lines, "\n"))
	}
	return people[0], nil
}

// confirmForget asks on stderr whether to purge label and reports whether
// the answer read from stdin was y or yes. The label comes from a source other
// people write to, so its control characters are shown rather than sent.
func confirmForget(cmd *cobra.Command, label string, identities int) bool {
	fmt.Fprintf(cmd.ErrOrStderr(), "This purges %s and %d linked identities from the index, "+
		"remembered conversations, recorded facts, and feedback votes.\nProceed? [y/N]: ",
		render.EscapeControls(label), identities)
	var answer string
	if _, err := fmt.Fscanln(cmd.InOrStdin(), &answer); err != nil {
		return false
	}
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
}
