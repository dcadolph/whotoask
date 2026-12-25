package cmd

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/render"
	"github.com/dcadolph/whotoask/internal/util"
)

// meView is what me prints: the user's own record and how it is known.
type meView struct {
	// Person is the canonical id of the user's own record.
	Person string `json:"person"`
	// Name is its display name.
	Name string `json:"name"`
	// Via names the sources whose sign-ins tied it, or holds "picked" for a record picked by hand.
	Via []string `json:"via"`
}

// newMeCmd builds the me command, which says which record in the index is yours and how that
// is known, and lets you pick it by hand once when no sign-in names you.
func newMeCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "me",
		Short: "Show which record in the index is yours",
		Long: `Your own record is the person your GitHub, Jira, or Confluence sign-in names
when you index, or the one you picked by hand when none does. Recall and near
answer only for it. When no sign-in names you, pick yours with whotoask me pick
and your email or id. A pick is made once per data directory, and only whotoask
wipe takes it back.

  whotoask me
  whotoask me pick jane@example.com`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ix, err := opts.loadIndex(cmd)
			if err != nil {
				return noIndexError(err)
			}
			return showMe(cmd, opts, ix)
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "pick PERSON",
		Short: "Pick your own record by hand, once",
		Long: `Pick your own record by its email or id, not by name. whotoask search with
--json shows both. A pick is made once per data directory, and only whotoask
wipe takes it back.

  whotoask me pick jane@example.com`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ix, err := opts.loadIndex(cmd)
			if err != nil {
				return noIndexError(err)
			}
			unlock, err := util.LockFile(opts.indexPath() + util.LockSuffix)
			if err != nil {
				return err
			}
			defer unlock()
			st, err := opts.store()
			if err != nil {
				return err
			}
			if err := st.ClaimSelf(ix, args[0], opts.now()); err != nil {
				if errors.Is(err, engine.ErrSelfPicked) {
					return alreadyPickedError{}
				}
				return err
			}
			return showMe(cmd, opts, ix)
		},
	})
	return cmd
}

// alreadyPickedError is engine.ErrSelfPicked with the way back that a terminal has.
// The engine's own words name the app's Reset.
type alreadyPickedError struct{}

// Error says how to take the pick back.
func (alreadyPickedError) Error() string {
	return "your record was already picked, and a pick is made once. " +
		"whotoask wipe takes it back, along with the index and everything else whotoask keeps here"
}

// Unwrap returns the engine's error.
func (alreadyPickedError) Unwrap() error { return engine.ErrSelfPicked }

// showMe prints the user's own record in ix and how it is known, or returns the error
// matching ErrNoIdentity that says how one gets tied.
func showMe(cmd *cobra.Command, opts *options, ix *index.Index) error {
	st, err := opts.store()
	if err != nil {
		return err
	}
	id, err := st.OwnRecord(ix)
	if err != nil {
		return err
	}
	rec, err := st.LoadSelf()
	if err != nil {
		return err
	}
	view := meView{Person: string(id), Via: rec.Tie(ix).Via}
	if p := ix.Graph.People[id]; p != nil {
		view.Name = p.Name
	}
	return opts.render(cmd.OutOrStdout(), view, func(w io.Writer, _ style) {
		how := "picked by hand"
		if !slices.Contains(view.Via, engine.SelfPicked) {
			how = "tied by your " + andJoin(view.Via) + " sign-in" + plural(len(view.Via))
		}
		fmt.Fprintf(w, "Your own record is %s (%s), %s.\n",
			render.EscapeControls(view.Name), render.EscapeControls(view.Person), how)
	})
}

// andJoin joins words as a sentence lists them: "a", "a and b", or "a, b, and c".
func andJoin(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	case 2:
		return words[0] + " and " + words[1]
	}
	return strings.Join(words[:len(words)-1], ", ") + ", and " + words[len(words)-1]
}
