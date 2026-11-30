package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/render"
)

// newNearCmd builds the near command, which lists the people who work nearest
// the user's own record by shared groups and shared topics. It reads only the
// record tied to the user and takes no name, so it never maps the people around
// someone else.
func newNearCmd(opts *options) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "near",
		Short: "Show who works near you, by shared groups and topics",
		Long: `List the people nearest your own record, nearest first, by shared team and
channel membership and shared topics. Your own record is the one under My
record: the person your GitHub, Jira, or Confluence sign-in names when you
index, or the one you picked in the Mac app. Co-membership is normalized by
group size, so a tight team counts for far more than a broad channel, org-wide
groups are ignored, and permission tiers of one group (store-admin,
store-write) are folded together. A deactivated person is marked and listed
after everyone who can still be reached, as ask lists them.

  whotoask near
  whotoask near --limit 5`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("%w: near shows only who works near your own record, "+
					"the one under My record, and takes no name", ErrBadArgs)
			}
			ix, err := opts.loadIndex(cmd)
			if err != nil {
				return noIndexError(err)
			}
			st, err := opts.store()
			if err != nil {
				return err
			}
			rec, err := st.LoadSelf()
			if err != nil {
				return err
			}
			tie := rec.Tie(ix)
			p := ix.Graph.People[tie.Person]
			switch {
			case len(tie.Conflict) > 0:
				return fmt.Errorf("%w: your sign-ins to %s name different people, so no record is "+
					"tied to you. Pick yours under My record in the Mac app",
					ErrNoIdentity, strings.Join(tie.Conflict, " and "))
			case p == nil:
				return fmt.Errorf("%w: no record is tied to you yet. Index GitHub, Jira, or "+
					"Confluence with your own sign-in, or pick yours under My record in the Mac app",
					ErrNoIdentity)
			}
			nearList := ix.Near(p.ID, limit)
			view := map[string]any{
				"person": map[string]string{"id": string(p.ID), "name": p.Name, "email": p.Email},
				"near":   nearList,
			}
			return opts.render(cmd.OutOrStdout(), view, func(w io.Writer, s style) {
				render.RenderNear(w, p.Name, markDeactivated(nearList), s)
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "Maximum number of people to return.")
	return cmd
}

// markDeactivated returns a copy of near in which each deactivated person's
// line opens with the word, the mark ask puts beside them, so the terminal
// says so as plainly as the JSON's deactivated field does.
func markDeactivated(near []index.Adjacent) []index.Adjacent {
	out := make([]index.Adjacent, len(near))
	for i, a := range near {
		out[i] = a
		if a.Deactivated {
			out[i].Reasons = append([]string{"deactivated"}, a.Reasons...)
		}
	}
	return out
}
