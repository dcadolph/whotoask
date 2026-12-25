package cmd

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Credential environment variables, named in the engine's source registry.
const (
	slackTokenEnv      = engine.SlackTokenEnv
	githubTokenEnv     = engine.GitHubTokenEnv
	pagerdutyTokenEnv  = engine.PagerDutyTokenEnv
	graphTokenEnv      = engine.GraphTokenEnv
	graphURLEnv        = engine.GraphURLEnv
	jiraURLEnv         = engine.JiraURLEnv
	jiraEmailEnv       = engine.JiraEmailEnv
	jiraTokenEnv       = engine.JiraTokenEnv
	confluenceURLEnv   = engine.ConfluenceURLEnv
	confluenceEmailEnv = engine.ConfluenceEmailEnv
	confluenceTokenEnv = engine.ConfluenceTokenEnv
	teamsTenantEnv     = engine.TeamsTenantEnv
	teamsClientIDEnv   = engine.TeamsClientIDEnv
	teamsRefreshEnv    = engine.TeamsRefreshTokenEnv
	teamsAuthorityEnv  = engine.TeamsAuthorityEnv
)

// newIndexCmd builds the index command, which ingests a source into the index.
func newIndexCmd(opts *options) *cobra.Command {
	var req engine.IndexRequest
	cmd := &cobra.Command{
		Use:   "index",
		Short: "Build the index from a source",
		Long: `Build or extend the index from one source per run. Combine sources with --merge;
people join across sources by email, or by an alias file (--aliases) when a
source only knows a handle. Dated activity decays per --half-life-days.

Re-indexing Jira, Confluence, GitHub, Slack, or Microsoft Teams with --merge is
incremental: it fetches only what changed since the last run and folds it in,
keeping everyone it did not re-read. GitHub skips its whole-repo contributor and
CODEOWNERS snapshots on an incremental run, and Slack misses edits to messages
older than the window, so pass --full periodically to re-read everything and
recompact.

Sources and their credentials:
  org-csv     --file people.csv                          none
  matters     --file time-entries.csv                    none
  codeowners  --file CODEOWNERS|repo-root                none
  git         --repo-path DIR (repeatable)               none
  json        --file FILE or - for stdin                 none
  slack       [--include-private] [--slack-join]         WHOTOASK_SLACK_TOKEN
  slack-export --file export.zip|DIR [--include-private]  none
  teams       [--include-private]                        WHOTOASK_TEAMS_TENANT/CLIENT_ID
              (sign in with whotoask connect teams)       WHOTOASK_TEAMS_REFRESH_TOKEN
              (a refresh reads it at most once a day)
  github      --repo o/r | --github-org ORG              WHOTOASK_GITHUB_TOKEN
  jira        --jira-project KEY | --jira-jql JQL        WHOTOASK_JIRA_URL/EMAIL/TOKEN
              (--jira-server for self-hosted Server/DC)   WHOTOASK_JIRA_URL[/TOKEN]
  confluence  --confluence-space KEY | --confluence-cql  WHOTOASK_CONFLUENCE_* (or Jira's)
              (--confluence-server for self-hosted)       WHOTOASK_CONFLUENCE_URL[/TOKEN]
  pagerduty   (no scope flags)                           WHOTOASK_PAGERDUTY_TOKEN
  graph       (no scope flags)                           WHOTOASK_GRAPH_TOKEN
              (WHOTOASK_GRAPH_URL for a sovereign cloud)

Start with the org chart, then merge everything else onto it:
  whotoask index --source org-csv --file people.csv
  whotoask index --source slack --merge
  whotoask index --source git --repo-path ~/src/billing --merge`,
		Args: noArgs("repo-path"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runIndex(cmd, opts, &req)
		},
	}
	f := cmd.Flags()
	f.Var(newOnceValue(&req.Source, "org-csv"), "source",
		"Source type: "+engine.SourceNames()+".")
	engine.RegisterIndexFlags(f, &req.IndexArgs)
	return cmd
}

// runIndex reads one source and folds it into the index through the engine,
// recording the flags it ran with so a refresh can replay them. A relative path
// in the flags becomes absolute first, so the record names the same place from
// whatever directory a refresh starts in. A run reading standard input is not
// recorded, since a refresh could not supply it.
func runIndex(cmd *cobra.Command, opts *options, req *engine.IndexRequest) error {
	return recordedIndex(cmd.Context(), opts, opts.indexer(cmd), cmd.Flags(), req)
}

// recordedIndex runs req through x and records the flags set on fs, which are
// bound to req, for a refresh to replay. The index and connect commands share
// it, so a source added either way is refreshed the same way.
func recordedIndex(
	ctx context.Context, opts *options, x *engine.Indexer, fs *pflag.FlagSet, req *engine.IndexRequest,
) error {
	if err := engine.AbsPathFlags(fs); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	x.Record = func(source, scope string) error {
		if engine.ReadsStdin(source, req.File) {
			return nil
		}
		st, err := opts.store()
		if err != nil {
			return err
		}
		return st.RecordInvocation(source, scope, engine.ReplayFlags(fs), opts.now())
	}
	return damagedIndexError(x.Index(ctx, *req))
}

// indexer returns the engine indexer over the data directory, wired to the
// environment's codec and credentials and to a terminal passphrase prompt.
func (o *options) indexer(cmd *cobra.Command) *engine.Indexer {
	return &engine.Indexer{
		Dir:      o.dir(),
		Codec:    o.codec,
		Unlock:   o.unlocker(cmd),
		Policy:   o.pol,
		Creds:    o.secrets().Resolve,
		SaveCred: o.saveCred,
		Log:      cmd.ErrOrStderr(),
		Causes:   true,
		Stdin:    cmd.InOrStdin(),
		Now:      o.clock,
	}
}

// unlocker returns the indexer's Unlock: the passphrase prompt the loaders
// share, refused outright for a file sealed under a raw key. A failure is
// remembered and returned at once on any later call, so one run never asks
// again after the operator could not open the index.
func (o *options) unlocker(cmd *cobra.Command) engine.UnlockFunc {
	var failed error
	return func(label string, try func(vault.Codec) error) (vault.Codec, error) {
		if failed != nil {
			return nil, failed
		}
		path := o.indexPath()
		if label == engine.EpisodesPassphrase {
			path = o.episodePath()
		}
		if err := refuseKeyModePrompt(path); err != nil {
			failed = err
			return nil, err
		}
		c, err := unlockAndLoad(cmd, o, label, func(c vault.Codec) (vault.Codec, error) {
			return c, try(c)
		})
		if err != nil {
			failed = err
			return nil, err
		}
		return c, nil
	}
}

// saveCred stores a credential a source renewed during a run in the keychain.
// A credential the environment supplies is never written back: it returns
// ErrCredFromEnv, which the source logs.
func (o *options) saveCred(name, value string) error {
	if os.Getenv(name) != "" {
		return engine.ErrCredFromEnv
	}
	return o.secrets().Save(name, value)
}

// jsonInput opens the JSON import source: stdin when file is empty or "-",
// otherwise the named file. The returned close func is always safe to call,
// so the caller closes unconditionally without tracking which branch ran.
func jsonInput(cmd *cobra.Command, file string) (io.Reader, func(), error) {
	if file == "" || file == "-" {
		return cmd.InOrStdin(), func() {}, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, fmt.Errorf("json source: open %s: %w", file, err)
	}
	return f, func() { _ = f.Close() }, nil
}
