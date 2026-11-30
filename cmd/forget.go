package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fact"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/model"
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
removed, the change history stops naming them, and every feedback vote cast on
them is deleted. A conversation with other participants keeps its pointer and
loses its searchable words, since theirs cannot be separated out.

Every identifier they were known by goes on an exclusion list in the data
directory, so re-indexing a source that still holds them leaves them out. The
list stores a salted hash of each identifier, never the identifier, and a
person joined to a listed identifier on a later index is purged whole.
--allow takes one person back off the list, and --excluded prints how many
are on it and never who.

Two caveats:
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
// conversations, the recorded facts, the change log, and the feedback votes,
// asking first unless yes is set. It lists every identifier the person was known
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
	ix, err := opts.loadIndex(cmd)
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

	// Collect the identity set and the labels the change log may show before
	// the purge rewrites the graph.
	purgeIDs := append([]model.ID{person.ID}, person.Identities...)
	labels := changeLabels(person, purgeIDs)

	// The store is taken again so a passphrase entered to load the index
	// seals the list under the same key.
	if st, err = opts.store(); err != nil {
		return err
	}
	if err := st.Exclude(ix.ForgetIDs(person)); err != nil {
		return err
	}
	res := ix.Forget(person)
	if err := opts.saveIndex(ix); err != nil {
		return err
	}

	store, err := opts.loadEpisodes(cmd)
	if err != nil {
		return err
	}
	// One pass over the whole identity set. Passing the identities one at
	// a time let a later pass read an episode already edited by an earlier
	// one as a one-person conversation, and drop a bystander with it.
	dropped, edited := store.ForgetPerson(purgeIDs)
	if err := opts.saveEpisodes(store); err != nil {
		return err
	}

	facts, err := forgetFacts(opts, purgeIDs)
	if err != nil {
		return err
	}

	changes, err := forgetChanges(opts, labels)
	if err != nil {
		return err
	}

	votes, err := forgetVotes(opts, purgeIDs)
	if err != nil {
		return err
	}

	// The person is on the exclusion list by now, so the summary names nobody.
	fmt.Fprintf(out,
		"forgot one person and listed them so no later index brings them back: %d records removed, "+
			"%d mentions stripped, %d conversations dropped, %d edited, %d facts removed, "+
			"%d change entries edited, %d votes removed\n",
		res.Records, res.Mentions, dropped, edited, facts, changes, votes)
	return nil
}

// forgetVotes removes every feedback vote cast on one of the purged identities
// and reports how many went. A vote stores the voted person's identifier, so a
// purge that left it would keep them on disk. A blank identity is skipped,
// since an empty filter matches every vote, and a missing file is left
// missing, so a purge never creates one.
func forgetVotes(opts *options, purgeIDs []model.ID) (int, error) {
	if _, err := os.Stat(opts.feedbackPath()); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	store, err := opts.loadFeedback()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range purgeIDs {
		person := strings.TrimSpace(string(id))
		if person == "" {
			continue
		}
		n, err := store.Clear(feedback.Filter{Person: person})
		removed += n
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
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
			line := "  " + string(p.ID)
			if p.Email != "" && !strings.EqualFold(p.Email, string(p.ID)) {
				line += " <" + p.Email + ">"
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
// the answer read from stdin was yes.
func confirmForget(cmd *cobra.Command, label string, identities int) bool {
	fmt.Fprintf(cmd.ErrOrStderr(), "This purges %s and %d linked identities from the index, "+
		"remembered conversations, recorded facts, and feedback votes.\nProceed? [y/N]: ",
		label, identities)
	var answer string
	if _, err := fmt.Fscanln(cmd.InOrStdin(), &answer); err != nil ||
		!strings.EqualFold(strings.TrimSpace(answer), "y") {
		return false
	}
	return true
}

// forgetFacts removes every recorded fact naming one of the purged identities
// and reports how many went. Facts survive re-indexing by design, so a purge
// that left them would keep answering questions about the person forever.
func forgetFacts(opts *options, purgeIDs []model.ID) (int, error) {
	ids := make(map[string]bool, len(purgeIDs))
	for _, id := range purgeIDs {
		if s := strings.ToLower(strings.TrimSpace(string(id))); s != "" {
			ids[s] = true
		}
	}
	store, err := opts.loadFacts()
	if err != nil {
		return 0, err
	}
	return store.ForgetMatching(func(f fact.Fact) bool {
		return factRefNames(f.Subject, ids) || factRefNames(f.Object, ids)
	})
}

// changeLabels returns every label the change log can show for the person:
// the name, the email in its stored and normalized forms, and each identity.
func changeLabels(p *model.Person, ids []model.ID) []string {
	labels := []string{p.Name, p.Email, util.NormalizeEmail(p.Email)}
	for _, id := range ids {
		labels = append(labels, string(id))
	}
	return labels
}

// forgetChanges strips the person's labels from the change log, so the history
// of who joined and left stops naming them, and returns how many entries it
// edited or dropped.
func forgetChanges(opts *options, labels []string) (int, error) {
	st, err := opts.store()
	if err != nil {
		return 0, err
	}
	entries, err := st.LoadChanges()
	if err != nil {
		return 0, err
	}
	kept, edited := engine.ForgetChangeLabels(entries, labels)
	if edited == 0 {
		return 0, nil
	}
	return edited, st.SaveChanges(kept)
}

// factRefNames reports whether a fact reference names one of the purged
// identities. References are kind:name by convention, so both the whole
// reference and the part after the kind are compared.
func factRefNames(ref string, ids map[string]bool) bool {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if ids[ref] {
		return true
	}
	if i := strings.IndexByte(ref, ':'); i >= 0 && ids[ref[i+1:]] {
		return true
	}
	return false
}
