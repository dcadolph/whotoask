package cmd

import (
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/render"
)

// newStatusCmd builds the status command: one view of what the index holds and
// how fresh it is, so a user need not re-run an index to answer "when did I last
// index?", "what is in here?", "is it encrypted?", or "what did this Mac reach?".
func newStatusCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show what the index holds and how fresh it is",
		Long: `Report the index: when it was last built, how many people, channels, teams,
CODEOWNERS groups, subjects, and mined words it holds, how many records each
source contributed, whether it carries embeddings, and whether a key is set to
encrypt it at rest. It also says how many people the exclusion list keeps out,
the policy in force, and each host a source contacted.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ix, err := opts.loadIndex(cmd)
			if err != nil {
				return noIndexError(err)
			}
			codec, err := opts.codec()
			if err != nil {
				return err
			}
			st := engine.New(ix, opts.pol).Status(opts.now())
			view := map[string]any{
				"index":                     opts.indexPath(),
				"people":                    st.People,
				"channels":                  st.Channels,
				"teams":                     st.Teams,
				"subjects":                  st.Subjects,
				"words":                     st.Words,
				"sources":                   st.Sources,
				"embeddings":                st.Embeddings,
				"encryption_key_configured": codec != nil,
			}
			if st.Groups > 0 {
				view["codeowners_groups"] = st.Groups
			}
			if st.Deactivated > 0 {
				view["deactivated"] = st.Deactivated
			}
			if !st.BuiltAt.IsZero() {
				view["built_at"] = st.BuiltAt.Format(time.RFC3339)
				view["age"] = st.Age.Round(time.Minute).String()
			}
			store, err := opts.store()
			if err != nil {
				return err
			}
			hosts, err := store.LoadHosts()
			if err != nil {
				return err
			}
			excluded, err := store.LoadExclusions()
			if err != nil {
				return err
			}
			readAt, err := store.LastRead()
			if err != nil {
				return err
			}
			// The age counts from the last read that worked, since the index
			// file is also written by work that reads nothing.
			if !st.BuiltAt.IsZero() && !readAt.IsZero() {
				view["read_at"] = readAt.Format(time.RFC3339)
				view["age"] = opts.now().Sub(readAt).Round(time.Minute).String()
			}
			view["hosts"] = hosts.Contacted()
			view["excluded"] = excluded.Len()
			view["policy"] = engine.PolicyOf(opts.pol)
			return opts.render(cmd.OutOrStdout(), view, func(w io.Writer, s style) {
				render.RenderStatus(w, view, s)
			})
		},
	}
	return cmd
}
