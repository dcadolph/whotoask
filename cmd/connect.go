package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/prompt"
	"github.com/dcadolph/whotoask/internal/secret"
	"github.com/dcadolph/whotoask/internal/siteaddr"
	"github.com/dcadolph/whotoask/internal/slack"
	"github.com/dcadolph/whotoask/internal/tokenhelp"
)

// credField describes one credential or config value connect collects.
type credField struct {
	// env is the environment variable the value belongs in, e.g. WHOTOASK_SLACK_TOKEN.
	env string
	// label is the human prompt, e.g. "Slack bot token".
	label string
	// secret reads the value without echo when true.
	secret bool
	// site marks a site address, which is tidied before it is checked and saved.
	site bool
	// hint is a short format reminder shown with the prompt, e.g. "starts with xoxb-".
	hint string
	// optional marks a value that may be left blank.
	optional bool
	// minted marks a value the source's sign-in mints rather than one the user
	// types. It is never prompted for and never printed as an export line.
	minted bool
}

// sourceSpec is the static description of one connectable source: what it gives,
// how to create its credential, which values to collect, and how to validate
// them. The connect driver is one loop over this, not eight commands.
type sourceSpec struct {
	// id is the source identifier, matching the index --source value.
	id string
	// title is the display name, e.g. "Slack".
	title string
	// summary is the one-line "what you get".
	summary string
	// steps are the setup or credential click-path lines shown before collecting.
	steps []string
	// creds are the values to collect; empty for file and repo sources.
	creds []credField
	// authFix is the guidance shown when a credential is rejected.
	authFix string
	// signIn mints the values the typed ones lead to, such as a Microsoft sign-in,
	// writing them into c. It runs after the typed fields and before validate,
	// and is nil for a source whose credentials are all typed.
	signIn func(ctx context.Context, c map[string]string, out io.Writer) error
	// validate makes a cheap read-only auth check from collected creds; nil for
	// sources that need no credentials.
	validate func(ctx context.Context, c map[string]string) error
	// server describes the same source on a site the company runs itself, nil for
	// a source with only one kind of site.
	server *sourceSpec
	// indexFlag names an index flag the first index always turns on, such as
	// jira-server, empty when it needs none.
	indexFlag string
}

// connectSpecs returns the source descriptions in setup order: the no-credential
// sources first, then everything that needs a token, matching the cookbook.
func connectSpecs() []sourceSpec {
	return append(fileSourceSpecs(),
		slackSpec(), teamsSpec(), githubSpec(), jiraSpec(), confluenceSpec(), pagerdutySpec(), graphSpec())
}

// fileSourceSpecs returns the sources read from local files and clones, which
// need no credentials.
func fileSourceSpecs() []sourceSpec {
	return []sourceSpec{
		{
			id:      "org-csv",
			title:   "Org chart (CSV)",
			summary: "The backbone of the graph: names, titles, teams, and topics every source joins onto by email.",
			steps: []string{
				"Point this at a CSV with a header row. Recognized columns: name, email,",
				"title, team, org, manager, and topics (semicolon-separated). A row needs a name or email.",
			},
		},
		{
			id:      "matters",
			title:   "Matters (billing CSV)",
			summary: "Who billed time to which matter, in which practice area, doing what. The universal export every practice-management system produces.",
			steps: []string{
				"Export time entries or matters as CSV from your billing or practice system.",
				"Recognized columns: timekeeper email, name, matter, practice area, narrative, date.",
			},
		},
		{
			id:      "codeowners",
			title:   "CODEOWNERS",
			summary: "Who owns which paths, straight from a repository's CODEOWNERS file.",
			steps:   []string{"Point this at a CODEOWNERS file or a repo root that contains one."},
		},
		{
			id:      "git",
			title:   "Git history",
			summary: "Who actually commits to what, read from local clones. Works for any repo you can clone.",
			steps:   []string{"Point this at one or more local repo roots. Bot accounts like dependabot are skipped."},
		},
	}
}

// tokenSteps lays out how to make source's token as the lines connect prints,
// from the words the Mac app shows on the same source's card. server picks the
// steps for a site the company runs itself. It panics on a source with no help.
func tokenSteps(source string, server bool) []string {
	h, ok := tokenhelp.For(source)
	if ok && server {
		ok = h.Server != nil
		if ok {
			h = *h.Server
		}
	}
	if !ok {
		panic("connect: no token help for " + source)
	}
	lines := []string{h.Lead}
	if h.Link != "" {
		lines = append(lines, "Go to "+h.Link)
	}
	for i, s := range h.Steps {
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, s.Text))
	}
	if h.Note != "" {
		lines = append(lines, h.Note)
	}
	return lines
}

// slackSpec describes the Slack source and its bot token.
func slackSpec() sourceSpec {
	return sourceSpec{
		id:      "slack",
		title:   "Slack",
		summary: "The strongest single source: which channels exist, what they are about, and who is active on each topic.",
		steps:   tokenSteps("slack", false),
		creds: []credField{
			{env: slackTokenEnv, label: "Slack bot token", secret: true, hint: "starts with xoxb-"},
		},
		authFix: "The token is wrong or missing a scope. Recreate it with the four scopes above, then re-enter.",
		validate: func(ctx context.Context, c map[string]string) error {
			return connector.NewSlack(c[slackTokenEnv], connector.SlackOptions{}).Ping(ctx)
		},
	}
}

// scopeLines lays out a space-separated permission list as indented step lines,
// four permissions to a line.
func scopeLines(scopes string) []string {
	var lines []string
	for some := range slices.Chunk(strings.Fields(scopes), 4) {
		lines = append(lines, "     "+strings.Join(some, "  "))
	}
	return lines
}

// teamsSpec describes the Microsoft Teams source with the system browser.
func teamsSpec() sourceSpec { return teamsSpecWith(newTeamsLoopback()) }

// teamsSpecWith describes the Microsoft Teams source: the app registration an
// admin makes once, the two ids it gives, and the browser sign-in that mints
// the refresh token through l.
func teamsSpecWith(l *teamsLoopback) sourceSpec {
	return sourceSpec{
		id:    "teams",
		title: "Microsoft Teams",
		summary: "The channels of the teams you belong to, what they are about, and who is active on each " +
			"topic. Chats are never read.",
		steps: slices.Concat([]string{
			"An admin of your Microsoft 365 organization does steps 1 to 5 once.",
			"1. In the Microsoft Entra admin center, open App registrations, then New registration.",
			"   Name it WhoToAsk and choose Single tenant only.",
			"2. Open Authentication, Add Redirect URI, Mobile and desktop applications, and add",
			"   http://localhost and msauth.com.dcadolph.whotoask://auth, one at a time.",
			"3. Open API permissions, Add a permission, Microsoft Graph, Delegated permissions, and add:",
		}, scopeLines(graph.Scopes), []string{
			"4. Select Grant admin consent for your organization.",
			"5. Copy the Application (client) ID and the Directory (tenant) ID from Overview.",
			"Then sign in here, on the machine that has your browser.",
		}),
		creds: []credField{
			{env: teamsTenantEnv, label: "Directory (tenant) ID", hint: "from the app's Overview"},
			{env: teamsClientIDEnv, label: "Application (client) ID", hint: "from the app's Overview"},
			{env: teamsRefreshEnv, label: "Microsoft Teams sign-in", secret: true, minted: true},
		},
		authFix: "Check the two ids, both redirect URIs of step 2, and that an admin granted consent " +
			"in step 4, then sign in again.",
		signIn: func(ctx context.Context, c map[string]string, out io.Writer) error {
			s, err := teamsSignInFor(c)
			if err != nil {
				return err
			}
			tokens, err := l.signIn(ctx, s, out)
			if err != nil {
				return err
			}
			c[teamsRefreshEnv] = tokens.Refresh
			return nil
		},
		validate: func(ctx context.Context, c map[string]string) error {
			s, err := teamsSignInFor(c)
			if err != nil {
				return err
			}
			if c[teamsRefreshEnv] == "" {
				return fmt.Errorf("%w: no sign-in", graph.ErrSignIn)
			}
			// Microsoft renews the refresh token on every use, so the check keeps the
			// newest one for the save and the first index.
			tokens := graph.NewRefresher(s, c[teamsRefreshEnv], func(renewed string) error {
				c[teamsRefreshEnv] = renewed
				return nil
			})
			client := graph.NewWithTokens(tokens, graph.WithBaseURL(secret.Resolve(graphURLEnv)))
			return connector.NewTeams(client, connector.TeamsOptions{}).Ping(ctx)
		},
	}
}

// teamsSignInFor returns the sign-in for the tenant and client id in c, at the
// authority WHOTOASK_TEAMS_AUTHORITY names when it is set.
func teamsSignInFor(c map[string]string) (*graph.SignIn, error) {
	return graph.NewSignIn(c[teamsTenantEnv], c[teamsClientIDEnv],
		graph.WithAuthority(secret.Resolve(teamsAuthorityEnv)))
}

// githubSpec describes the GitHub source and its token.
func githubSpec() sourceSpec {
	return sourceSpec{
		id:      "github",
		title:   "GitHub",
		summary: "Contributors, PR authors, reviewers, assignees, labels, issues, repo topics, and CODEOWNERS.",
		steps:   tokenSteps("github", false),
		creds: []credField{
			{env: githubTokenEnv, label: "GitHub token", secret: true, hint: "ghp_... or github_pat_..."},
		},
		authFix: "The token is wrong, expired, or lacks read access to the repos. Recreate it and re-enter.",
		validate: func(ctx context.Context, c map[string]string) error {
			return connector.NewGitHub(c[githubTokenEnv], connector.GitHubOptions{}).Ping(ctx)
		},
	}
}

// jiraSpec describes the Jira source and its site, email, and API token.
func jiraSpec() sourceSpec {
	const summary = "Issue assignees and reporters, weighted by components, labels, summary words, and project."
	return sourceSpec{
		id:      "jira",
		title:   "Jira",
		summary: summary,
		steps:   tokenSteps("jira", false),
		creds: []credField{
			{env: jiraURLEnv, label: "Jira site URL", site: true, hint: "https://your-site.atlassian.net"},
			{env: jiraEmailEnv, label: "Atlassian account email", hint: "you@example.com"},
			{env: jiraTokenEnv, label: "Jira API token", secret: true},
		},
		authFix: "Check the email matches the account that owns the token, and the URL is the site root with no trailing path.",
		validate: func(ctx context.Context, c map[string]string) error {
			return connector.NewJira(c[jiraURLEnv], c[jiraEmailEnv], c[jiraTokenEnv], connector.JiraOptions{}).Ping(ctx)
		},
		server: &sourceSpec{
			id:      "jira",
			title:   "Jira",
			summary: summary,
			steps:   tokenSteps("jira", true),
			creds: []credField{
				{env: jiraURLEnv, label: "Jira site URL", site: true, hint: "https://jira.company.com"},
				{env: jiraTokenEnv, label: "Jira personal access token", secret: true},
			},
			authFix: "Check the token has not expired and the URL is the address you open Jira at.",
			validate: func(ctx context.Context, c map[string]string) error {
				return connector.NewJira(c[jiraURLEnv], "", c[jiraTokenEnv], connector.JiraOptions{Server: true}).Ping(ctx)
			},
			indexFlag: "jira-server",
		},
	}
}

// confluenceSpec describes the Confluence source, which shares the Atlassian token.
func confluenceSpec() sourceSpec {
	const summary = "Page creators and last editors, weighted by labels, title words, and space."
	return sourceSpec{
		id:      "confluence",
		title:   "Confluence",
		summary: summary,
		steps:   tokenSteps("confluence", false),
		creds: []credField{
			{env: confluenceURLEnv, label: "Confluence site URL", site: true, hint: "https://your-site.atlassian.net"},
			{env: confluenceEmailEnv, label: "Atlassian account email", hint: "you@example.com"},
			{env: confluenceTokenEnv, label: "Confluence API token", secret: true},
		},
		authFix: "Check the email matches the token owner, and the URL is the site root with no trailing path.",
		validate: func(ctx context.Context, c map[string]string) error {
			return connector.NewConfluence(
				c[confluenceURLEnv], c[confluenceEmailEnv], c[confluenceTokenEnv], connector.ConfluenceOptions{}).Ping(ctx)
		},
		server: &sourceSpec{
			id:      "confluence",
			title:   "Confluence",
			summary: summary,
			steps:   tokenSteps("confluence", true),
			creds: []credField{
				{env: confluenceURLEnv, label: "Confluence site URL", site: true, hint: "https://confluence.company.com"},
				{env: confluenceTokenEnv, label: "Confluence personal access token", secret: true},
			},
			authFix: "Check the token has not expired and the URL is the address you open Confluence at.",
			validate: func(ctx context.Context, c map[string]string) error {
				return connector.NewConfluence(
					c[confluenceURLEnv], "", c[confluenceTokenEnv], connector.ConfluenceOptions{Server: true}).Ping(ctx)
			},
			indexFlag: "confluence-server",
		},
	}
}

// pagerdutySpec describes the PagerDuty source and its read-only key.
func pagerdutySpec() sourceSpec {
	return sourceSpec{
		id:      "pagerduty",
		title:   "PagerDuty",
		summary: "Every service and who is on call, so each on-call person gets the topics they answer for.",
		steps:   tokenSteps("pagerduty", false),
		creds: []credField{
			{env: pagerdutyTokenEnv, label: "PagerDuty API token", secret: true, hint: "read-only key"},
		},
		authFix: "The token is wrong. Create a read-only API key and re-enter.",
		validate: func(ctx context.Context, c map[string]string) error {
			return connector.NewPagerDuty(c[pagerdutyTokenEnv], connector.PagerDutyOptions{}).Ping(ctx)
		},
	}
}

// graphSpec describes the Microsoft Graph source and its bearer token.
func graphSpec() sourceSpec {
	return sourceSpec{
		id:      "graph",
		title:   "Microsoft Graph",
		summary: "The org chart from Entra ID: names, titles, and reporting lines, joined onto everything else by email.",
		steps: []string{
			"1. In Entra admin center, register an application and grant it User.Read.All (application).",
			"2. Have an admin consent to the permission.",
			"3. Acquire a bearer token for https://graph.microsoft.com and export it.",
			"Tokens expire quickly, so mint one right before indexing, or wire your own refresh.",
		},
		creds: []credField{
			{env: graphTokenEnv, label: "Microsoft Graph bearer token", secret: true},
			{env: graphURLEnv, label: "Graph base URL (blank for public cloud)", hint: "only for sovereign clouds", optional: true},
		},
		authFix: "The token is expired or missing User.Read.All. Mint a fresh one and re-enter.",
		validate: func(ctx context.Context, c map[string]string) error {
			return graph.New(c[graphTokenEnv], graph.WithBaseURL(c[graphURLEnv])).Ping(ctx)
		},
	}
}

// newConnectCmd builds the connect command, the interactive setup wizard.
func newConnectCmd(opts *options) *cobra.Command {
	var status, forget bool
	cmd := &cobra.Command{
		Use:   "connect [source]",
		Short: "Set up a source interactively",
		Long: `Set up a source with a guided flow: it explains what the source gives you, shows
how to create the credential, collects and validates it, runs the first index,
and shows how to ask.

Run with no argument for a menu of every source and whether it is configured.
Run with a source to set up just that one. Use --status for a non-interactive
report. Credentials are validated in memory and never logged or written to any
whotoask file. Connect then offers to save them to your OS keychain so future
runs stay connected; decline and it prints export lines to save yourself.
--forget removes a source's saved credentials from the keychain again.

Microsoft Teams is a sign-in, not a typed token: connect asks for the tenant
and client ids of your organization's app registration, opens your browser to
sign in, and keeps the sign-in in the keychain only. It never prints it.

Sources: org-csv, matters, codeowners, git, slack, teams, github, jira, confluence, pagerduty, graph.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if status {
				return runStatus(cmd, opts)
			}
			if forget {
				if len(args) != 1 {
					return fmt.Errorf("%w: name the source to forget, e.g. whotoask connect slack --forget", ErrBadArgs)
				}
				spec, ok := specByID(args[0])
				if !ok {
					return fmt.Errorf("%w: %q (want %s)", ErrUnknownSource, args[0], strings.Join(specIDs(), ", "))
				}
				return runForget(cmd, opts.secrets(), spec)
			}
			var chosen *sourceSpec
			if len(args) == 1 {
				spec, ok := specByID(args[0])
				if !ok {
					return fmt.Errorf("%w: %q (want %s)", ErrUnknownSource, args[0], strings.Join(specIDs(), ", "))
				}
				chosen = &spec
			}
			ui := prompt.New(cmd.InOrStdin(), cmd.ErrOrStderr(), cmd.ErrOrStderr())
			if !ui.Interactive() {
				return fmt.Errorf(
					"%w: connect needs an interactive terminal; use 'whotoask index' for scripts (see docs/CONNECT.md)",
					ErrBadArgs)
			}
			if chosen != nil {
				return quietAbort(runConnect(cmd, opts, ui, *chosen))
			}
			return quietAbort(runMenu(cmd, opts, ui))
		},
	}
	cmd.Flags().BoolVar(&status, "status", false, "Report which sources are configured, without prompting.")
	cmd.Flags().BoolVar(&forget, "forget", false, "Remove a source's saved credentials from the OS keychain.")
	return cmd
}

// runMenu shows every source with its configured state and sets up the chosen one.
func runMenu(cmd *cobra.Command, opts *options, ui *prompt.IO) error {
	specs := connectSpecs()
	ui.Blank()
	ui.Step("Connect a source")
	ui.Detail("Pick a source to set up or refresh. Its current state is shown.")
	ui.Blank()
	labels := make([]string, len(specs))
	for i, s := range specs {
		labels[i] = fmt.Sprintf("%-11s %s", s.id, statusNote(s))
	}
	idx, err := ui.Choose("Source", labels)
	if err != nil {
		return err
	}
	return runConnect(cmd, opts, ui, specs[idx])
}

// runConnect walks one source: explain, create the credential, collect and
// validate it, print the export line, run the first index, and show what is next.
func runConnect(cmd *cobra.Command, opts *options, ui *prompt.IO, spec sourceSpec) error {
	ui.Blank()
	ui.Step("Connect %s", spec.title)
	ui.Detail("%s", spec.summary)
	ui.Blank()
	printPrivacy(ui, opts)

	if spec.server != nil {
		ui.Blank()
		own, err := ui.Confirm(fmt.Sprintf("Does your company run its own %s (Server or Data Center)?", spec.title), false)
		if err != nil {
			return err
		}
		if own {
			spec = *spec.server
		}
	}
	if len(spec.steps) > 0 {
		ui.Blank()
		if len(spec.creds) > 0 {
			ui.Step("Create the credential")
		} else {
			ui.Step("Before you start")
		}
		for _, s := range spec.steps {
			ui.Detail("%s", s)
		}
	}

	creds := map[string]string{}
	saved := false
	if len(spec.creds) > 0 {
		ui.Blank()
		ui.Step("Enter your credentials")
		var err error
		if creds, err = collectAndValidate(cmd, opts, ui, spec); err != nil {
			return err
		}
		if saved, err = persistCreds(ui, opts.secrets(), spec, creds); err != nil {
			return err
		}
	}

	ui.Blank()
	run, err := ui.Confirm(fmt.Sprintf("Index %s now?", spec.title), true)
	if err != nil {
		return err
	}
	if !run {
		ui.Hint("Index later with:  %s%s", laterIndex(spec), mergeSuffix(opts))
	} else {
		ui.Blank()
		ui.Step("Indexing %s", spec.title)
		if ierr := runFirstIndex(cmd, opts, ui, spec, creds, saved); ierr != nil {
			ui.Blank()
			ui.Fail("Indexing failed: %v", ierr)
			return ierr
		}
		ui.Success("%s indexed.", spec.title)
	}

	ui.Blank()
	ui.Step("Next")
	ui.Detail("Ask a question:")
	ui.Command(`whotoask ask "who owns billing retries"`)
	ui.Detail("Open the web UI:")
	ui.Command("whotoask serve")
	ui.Blank()
	return nil
}

// collectAndValidate collects each credential and validates it against the
// source, re-prompting until it is accepted or the user backs out.
func collectAndValidate(cmd *cobra.Command, opts *options, ui *prompt.IO, spec sourceSpec) (map[string]string, error) {
	for {
		creds, err := collect(ui, opts.secrets(), spec)
		if err != nil {
			return nil, err
		}
		ui.Blank()
		if spec.signIn != nil {
			ui.Step("Signing in to %s", spec.title)
		} else {
			ui.Step("Validating")
		}
		verr := checkCreds(cmd, opts, spec, creds)
		if verr == nil {
			ui.Success("Credentials accepted.")
			return creds, nil
		}
		ui.Fail("%s", explainAuthError(spec, verr))
		again, cerr := ui.Confirm("Try again?", true)
		if cerr != nil {
			return nil, cerr
		}
		if !again {
			return nil, prompt.ErrAborted
		}
		ui.Blank()
	}
}

// checkCreds runs the source's sign-in, when it has one, and its credential
// check, and saves the hosts both contacted to the host log right after as one
// run, whether they passed or not.
func checkCreds(cmd *cobra.Command, opts *options, spec sourceSpec, creds map[string]string) error {
	ctx, saveHosts := opts.indexer(cmd).TrackHosts(cmd.Context(), spec.id)
	defer saveHosts()
	if spec.signIn != nil {
		if err := spec.signIn(ctx, creds, cmd.ErrOrStderr()); err != nil {
			return err
		}
	}
	return spec.validate(ctx, creds)
}

// collect prompts for each typed credential, reusing a value store already
// resolves when the user allows it, and reading secrets without echo. A minted
// value is left to the source's sign-in.
func collect(ui *prompt.IO, store *secret.Store, spec sourceSpec) (map[string]string, error) {
	creds := make(map[string]string, len(spec.creds))
	for _, cf := range spec.creds {
		if cf.minted {
			continue
		}
		if existing := store.Resolve(cf.env); existing != "" {
			use, err := ui.Confirm(fmt.Sprintf("%s is already set. Use it?", cf.env), true)
			if err != nil {
				return nil, err
			}
			if use {
				creds[cf.env] = existing
				continue
			}
		}
		label := cf.label
		if cf.hint != "" {
			label = fmt.Sprintf("%s (%s)", cf.label, cf.hint)
		}
		var (
			v   string
			err error
		)
		if cf.secret {
			v, err = ui.Secret(label)
		} else {
			v, err = ui.Line(label)
		}
		if err != nil {
			return nil, err
		}
		if v == "" {
			if cf.optional {
				continue
			}
			return nil, fmt.Errorf("%w: %s is required", ErrBadArgs, cf.env)
		}
		if cf.site {
			v = cleanSite(ui, v, spec.server == nil)
		}
		creds[cf.env] = v
	}
	return creds, nil
}

// cleanSite tidies the site address v and says what it will use when that
// differs from what was typed. own is true when the person said the company runs
// the site itself, which an address on Atlassian's cloud contradicts.
func cleanSite(ui *prompt.IO, v string, own bool) string {
	site := siteaddr.Clean(v)
	if site.URL != v {
		ui.Detail("Using %s", site.URL)
	}
	if own && site.Cloud {
		ui.Warn("Addresses ending in .atlassian.net are Cloud sites. " +
			"Run this again and answer no to Server or Data Center for this one.")
	}
	return site.URL
}

// persistCreds offers to store the collected credentials in the keychain so
// future runs read them without environment variables, falling back to printing
// export lines when the keychain is declined or unavailable. A minted value gets
// no export line, so a sign-in declined for the keychain lasts this run only. It
// reports whether the keychain took them. connect never edits dotfiles.
func persistCreds(ui *prompt.IO, store *secret.Store, spec sourceSpec, creds map[string]string) (bool, error) {
	ui.Blank()
	ui.Step("Make it permanent")
	save, err := ui.Confirm("Save these to your OS keychain?", true)
	if err != nil {
		return false, err
	}
	if save {
		if kerr := saveToKeychain(ui, store, spec, creds); kerr == nil {
			return true, nil
		}
		// A headless or locked keychain must never leave the user stuck, so fall
		// through to export lines they can persist by hand.
		ui.Detail("Could not use the keychain; add these to your shell profile instead.")
	} else {
		ui.Detail("Add these to your shell profile so future runs stay connected.")
	}
	ui.Detail("They hold your credentials, so treat that file as a secret.")
	ui.Blank()
	printExports(ui, spec, creds)
	return false, nil
}

// saveToKeychain writes each collected credential to the keychain. An error
// from the store aborts so the caller can fall back to export lines.
func saveToKeychain(ui *prompt.IO, store *secret.Store, spec sourceSpec, creds map[string]string) error {
	for _, cf := range spec.creds {
		v := creds[cf.env]
		if v == "" {
			continue
		}
		if err := store.Save(cf.env, v); err != nil {
			return err
		}
	}
	ui.Success("Saved to your OS keychain. Future runs read them from there, no environment variables needed.")
	return nil
}

// printExports prints the export lines the user adds to their shell profile,
// naming a secret variable without echoing its value. A minted value gets no
// line: it was never typed, and a pasted copy would go stale as it renews.
func printExports(ui *prompt.IO, spec sourceSpec, creds map[string]string) {
	for _, cf := range spec.creds {
		v := creds[cf.env]
		if v == "" {
			continue
		}
		if cf.minted {
			ui.Detail("The %s is kept for this run only. Run whotoask connect %s again to keep it.",
				cf.label, spec.id)
			continue
		}
		if cf.secret {
			// Do not echo the secret to the terminal, where it would land in
			// scrollback and shell history. The user just entered it, so name the
			// variable and let them paste the value in themselves.
			ui.Command("export %s='...'   # paste the value you just entered", cf.env)
			continue
		}
		ui.Command("export %s=%s", cf.env, v)
	}
}

// runFirstIndex loads the freshly collected typed credentials into the
// environment for this run, prompts for any source-specific scope, then runs
// the index command's own path, which also records the run for a refresh and
// saves where the read stopped. A minted value stays out
// of the environment, so a renewal can be saved: to the keychain when saved
// reports the user kept the credentials there, and nowhere otherwise.
// Credentials stay in memory; nothing is written to disk beyond what the index
// command already writes, the hosts the fetch contacted, and a
// renewed sign-in the user chose to keep.
func runFirstIndex(
	cmd *cobra.Command, opts *options, ui *prompt.IO, spec sourceSpec, creds map[string]string, saved bool,
) error {
	minted := map[string]bool{}
	for _, cf := range spec.creds {
		minted[cf.env] = cf.minted
	}
	for k, v := range creds {
		if v == "" || minted[k] {
			continue
		}
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("set %s: %w", k, err)
		}
	}

	req := engine.IndexRequest{Source: spec.id}
	fs := pflag.NewFlagSet("connect", pflag.ContinueOnError)
	engine.RegisterIndexFlags(fs, &req.IndexArgs)
	if err := firstIndexFlags(opts, ui, spec.id, fs); err != nil {
		return err
	}
	if spec.indexFlag != "" {
		if err := setTrue(fs, spec.indexFlag, true); err != nil {
			return err
		}
	}
	req.Merge = indexExists(opts)
	x := opts.indexer(cmd)
	x.Creds = func(name string) string {
		if v := creds[name]; v != "" {
			return v
		}
		return opts.secrets().Resolve(name)
	}
	if !saved {
		x.SaveCred = nil
	}
	return recordedIndex(cmd.Context(), opts, x, fs, &req)
}

// firstIndexFlags prompts for the scope a first index of the source needs and
// sets it on fs as the flags the index command takes, so a refresh replays the
// same read. Everything not asked keeps the index command's default. Merged
// changes, resolved tickets, and resolved incidents are recorded as a matter of
// course: they are the same metadata already being indexed, and they are what
// recall points back at.
func firstIndexFlags(opts *options, ui *prompt.IO, id string, fs *pflag.FlagSet) error {
	switch id {
	case "slack":
		return chatFlags(opts, ui, "Include private channels the bot can read?", fs)
	case "teams":
		return chatFlags(opts, ui, "Include private and shared channels you belong to?", fs)
	case "github":
		return gitHubFlags(ui, fs)
	case "jira":
		if err := listFlag(ui, "Jira project keys to index (space-separated, blank for all)",
			"jira-project", fs); err != nil {
			return err
		}
		return fs.Set("episodes", "true")
	case "confluence":
		return listFlag(ui, "Confluence space keys to index (space-separated, blank for all)",
			"confluence-space", fs)
	case "pagerduty":
		return fs.Set("episodes", "true")
	case "graph":
		return nil
	case "org-csv":
		return fileFlag(ui, "Path to the org chart CSV", fs)
	case "matters":
		return fileFlag(ui, "Path to the time entries or matters CSV", fs)
	case "codeowners":
		return fileFlag(ui, "Path to a CODEOWNERS file or a repo root", fs)
	case "git":
		line, err := ui.Line("Local repo paths (space-separated, quote one that holds a space)")
		if err != nil {
			return err
		}
		for _, path := range splitPaths(line) {
			if err := fs.Set("repo-path", path); err != nil {
				return err
			}
		}
		if !fs.Changed("repo-path") {
			return fmt.Errorf("%w: at least one repo path is required for git", ErrBadArgs)
		}
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrUnknownSource, id)
	}
}

// chatFlags asks whether to read private channels, in the words of private and
// only when policy allows it, and whether to remember conversations.
func chatFlags(opts *options, ui *prompt.IO, private string, fs *pflag.FlagSet) error {
	if opts.pol.AllowPrivateChannels() {
		include, err := ui.Confirm(private, false)
		if err != nil {
			return err
		}
		if err := setTrue(fs, "include-private", include); err != nil {
			return err
		}
	}
	remember, err := ui.Confirm(
		"Remember conversations, so whotoask recall can find who helped you and when?", true)
	if err != nil {
		return err
	}
	return setTrue(fs, "episodes", remember)
}

// setTrue turns the flag called name on when on is true and leaves it alone
// otherwise, so a no is recorded as the default.
func setTrue(fs *pflag.FlagSet, name string, on bool) error {
	if !on {
		return nil
	}
	return fs.Set(name, "true")
}

// fileFlag prompts for the required path of a file source. The answer is one path,
// so a space in it needs no quotes.
func fileFlag(ui *prompt.IO, label string, fs *pflag.FlagSet) error {
	line, err := ui.Line(label)
	if err != nil {
		return err
	}
	if line == "" {
		return fmt.Errorf("%w: a path is required", ErrBadArgs)
	}
	path := expandHome(line)
	if words := splitPaths(line); len(words) == 1 {
		path = words[0]
	}
	return fs.Set("file", path)
}

// splitPaths splits an answer into paths the way a shell would, since no shell sees
// what is typed at a prompt: a path in quotes or with its spaces escaped by a
// backslash stays whole, and a leading ~ is the home directory. A quote that never
// closes, or one inside a word, is part of the path. A backslash separates folders
// on Windows, so it escapes nothing there.
func splitPaths(line string) []string {
	var paths []string
	for rest := strings.TrimSpace(line); rest != ""; rest = strings.TrimSpace(rest) {
		if q := rest[0]; q == '"' || q == '\'' {
			if end := strings.IndexByte(rest[1:], q); end > 0 {
				after := rest[end+2:]
				if after == "" || after[0] == ' ' || after[0] == '\t' {
					paths = append(paths, expandHome(rest[1:end+1]))
					rest = after
					continue
				}
			}
		}
		var b strings.Builder
		i := 0
		for ; i < len(rest) && rest[i] != ' ' && rest[i] != '\t'; i++ {
			if rest[i] == '\\' && filepath.Separator != '\\' && i+1 < len(rest) {
				i++
			}
			b.WriteByte(rest[i])
		}
		paths = append(paths, expandHome(b.String()))
		rest = rest[i:]
	}
	return paths
}

// expandHome returns path with a leading ~ replaced by the home directory. The home
// of somebody else, such as ~ann, and a home that is not known are left alone.
func expandHome(path string) string {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && !os.IsPathSeparator(rest[0])) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return home + rest
}

// gitHubFlags asks whether to index a single repo or a whole org, resolving
// emails so people join sources.
func gitHubFlags(ui *prompt.IO, fs *pflag.FlagSet) error {
	ui.Detail("Index a single repo (owner/name) or a whole org.")
	repo, err := ui.Line("GitHub repo owner/name, or blank to index an org")
	if err != nil {
		return err
	}
	name, value := "repo", repo
	if repo == "" {
		org, err := ui.Line("GitHub org to index")
		if err != nil {
			return err
		}
		if org == "" {
			return fmt.Errorf("%w: a repo or an org is required for github", ErrBadArgs)
		}
		name, value = "github-org", org
	}
	return errors.Join(fs.Set(name, value), fs.Set("github-emails", "true"), fs.Set("episodes", "true"))
}

// listFlag prompts for a whitespace-separated list and adds each value to the
// repeatable flag called name, which stays unset when the answer is blank.
func listFlag(ui *prompt.IO, label, name string, fs *pflag.FlagSet) error {
	values, err := promptList(ui, label)
	if err != nil {
		return err
	}
	for _, v := range values {
		if err := fs.Set(name, v); err != nil {
			return err
		}
	}
	return nil
}

// promptList reads a whitespace-separated list, returning nil when left blank.
func promptList(ui *prompt.IO, label string) ([]string, error) {
	line, err := ui.Line(label)
	if err != nil {
		return nil, err
	}
	return strings.Fields(line), nil
}

// runForget removes a source's stored credentials from the OS keychain, so a
// rotated or revoked token does not outlive its welcome. Environment variables
// are out of reach here, so any still set are named for the user to unset. A
// keychain that refuses, as a locked one does, is an error that names what may
// still be there, never a word that nothing is stored.
func runForget(cmd *cobra.Command, store *secret.Store, spec sourceSpec) error {
	ui := prompt.New(cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
	if len(spec.creds) == 0 {
		ui.Detail("%s uses no credentials; nothing to forget.", spec.title)
		return nil
	}
	removed := 0
	var stuck []error
	for _, cf := range spec.creds {
		switch err := store.Delete(cf.env); {
		case err == nil:
			removed++
		case errors.Is(err, secret.ErrNotFound), errors.Is(err, secret.ErrNoKeychain):
		default:
			stuck = append(stuck, fmt.Errorf("%s: %w", cf.env, err))
		}
		if os.Getenv(cf.env) != "" {
			ui.Warn("%s is still set in your environment; unset it yourself.", cf.env)
		}
	}
	if removed > 0 {
		ui.Success("Removed %d stored credential(s) for %s from the keychain.", removed, spec.title)
	}
	if len(stuck) > 0 {
		return fmt.Errorf("connect: the keychain did not say whether these are gone, so they may still be there. "+
			"Unlock it and run this again: %w", errors.Join(stuck...))
	}
	if removed == 0 {
		ui.Detail("No stored credentials for %s in the keychain.", spec.title)
	}
	return nil
}

// connectStatusView is the machine-readable form of `connect --status`.
type connectStatusView struct {
	// Sources reports each source's readiness, in setup order.
	Sources []connectSourceStatus `json:"sources"`
	// Index is the on-disk index path.
	Index string `json:"index"`
	// IndexExists reports whether an index has been built yet.
	IndexExists bool `json:"index_exists"`
}

// connectSourceStatus is one source's readiness.
type connectSourceStatus struct {
	// ID is the source identifier, matching the index --source value.
	ID string `json:"id"`
	// Status is the human note, e.g. "configured (from keychain)".
	Status string `json:"status"`
	// Configured reports whether the source can run as things stand.
	Configured bool `json:"configured"`
}

// runStatus prints which sources are configured, without prompting, so it works
// over a pipe or in a script. Nothing is collected. It honors the global
// output contract: human lines at a terminal or under --human, JSON when piped
// or under --json or --pretty.
func runStatus(cmd *cobra.Command, opts *options) error {
	view := connectStatusView{Index: opts.indexPath(), IndexExists: indexExists(opts)}
	for _, s := range connectSpecs() {
		view.Sources = append(view.Sources, connectSourceStatus{
			ID:         s.id,
			Status:     statusNote(s),
			Configured: len(s.creds) == 0 || credsSet(s),
		})
	}
	return opts.render(cmd.OutOrStdout(), view, func(w io.Writer, _ style) {
		ui := prompt.New(cmd.InOrStdin(), w, cmd.ErrOrStderr())
		ui.Step("whotoask sources")
		for _, s := range view.Sources {
			ui.Detail("%-11s %s", s.ID, s.Status)
		}
		ui.Blank()
		if view.IndexExists {
			ui.Detail("index: %s", view.Index)
		} else {
			ui.Detail("index: none yet (%s)", view.Index)
		}
	})
}

// statusNote describes a source's readiness: sources with no credentials are
// always ready, credentialed ones report whether their credentials resolve and
// where from, since an environment variable silently outranks the keychain and
// that is the first thing to know when a fresh credential seems ignored.
func statusNote(spec sourceSpec) string {
	if len(spec.creds) == 0 {
		return "ready, no credentials needed"
	}
	if !credsSet(spec) {
		return "not configured"
	}
	sources := make(map[string]bool)
	for _, c := range spec.creds {
		if src := secret.Source(c.env); src != "" {
			sources[src] = true
		}
	}
	switch {
	case sources["env"] && sources["keychain"]:
		return "configured (env and keychain; env wins)"
	case sources["env"]:
		return "configured (from env)"
	case sources["keychain"]:
		return "configured (from keychain)"
	}
	return "configured"
}

// credsSet reports whether a source's credentials resolve, from either the
// keychain or the environment. A site the company runs itself needs no email.
// Confluence also counts as configured when the Jira variables are set, because
// it falls back to them.
func credsSet(spec sourceSpec) bool {
	if allCredsSet(spec.creds) {
		return true
	}
	if spec.server != nil && allCredsSet(spec.server.creds) && !siteaddr.Clean(secret.Resolve(spec.creds[0].env)).Cloud {
		return true
	}
	if spec.id == "confluence" {
		return secret.Resolve(jiraURLEnv) != "" && secret.Resolve(jiraEmailEnv) != "" &&
			secret.Resolve(jiraTokenEnv) != ""
	}
	return false
}

// allCredsSet reports whether every field that is needed resolves to a non-empty value.
func allCredsSet(fields []credField) bool {
	for _, cf := range fields {
		if !cf.optional && secret.Resolve(cf.env) == "" {
			return false
		}
	}
	return len(fields) > 0
}

// explainAuthError turns a validation error into a specific fix. A refused
// Microsoft sign-in names Microsoft's code. A 401 or 403, or Slack's logical
// auth error, points at the source's credential guidance. A transport error
// points at the URL and network. A server error or a spent rate limit says the
// credential was never checked.
func explainAuthError(spec sourceSpec, err error) string {
	if errors.Is(err, graph.ErrSignIn) {
		return fmt.Sprintf("Microsoft refused the sign-in (%s). %s", engine.SignInCode(err), spec.authFix)
	}
	if errors.Is(err, ErrSignInTimeout) {
		return "No answer came back from the browser within five minutes. Run connect on the machine " +
			"that has your browser, then try again."
	}
	explained := engine.ExplainSourceError(spec.title, err)
	var conn *engine.ConnFailure
	if errors.As(explained, &conn) {
		return engine.Detail(conn)
	}
	var out *engine.Outage
	if errors.As(explained, &out) {
		return out.Error() + " Your token wasn't checked."
	}
	var page *httputil.WebPageError
	if errors.As(err, &page) {
		return fmt.Sprintf("Got a web page, not data, at %s. Check the site URL is the address you open "+
			"%s at, not one of its pages.", page.URL, spec.title)
	}
	var se *httputil.StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return spec.authFix
		case http.StatusNotFound:
			return fmt.Sprintf("Not found (HTTP 404). Check the site URL is the address you open %s at.", spec.title)
		default:
			return fmt.Sprintf("The server returned HTTP %d. %s", se.Code, spec.authFix)
		}
	}
	if errors.Is(err, slack.ErrAPI) {
		return spec.authFix
	}
	return fmt.Sprintf("Could not reach the service (%v). Check the URL and your network, then try again.", err)
}

// printPrivacy states, up front, where credentials go and that the index stays
// local, so a work user can wire in whotoask and keep people data private. It
// must match what the command does: it offers the OS keychain later, so
// promising "never written to disk" here would be a lie the next prompt
// exposes.
func printPrivacy(ui *prompt.IO, opts *options) {
	ui.Hint("Privacy: credentials you enter are held in memory and never logged or")
	ui.Hint("written to any whotoask file. You will be offered your OS keychain to keep")
	ui.Hint("them; decline it and nothing is stored. Your index stays local at")
	ui.Hint("%s, readable only by you, and is never uploaded.", opts.indexPath())
}

// laterIndex returns the command that indexes spec's source, with a word in capitals
// where a value the source cannot run without goes.
func laterIndex(spec sourceSpec) string {
	line := "whotoask index --source " + spec.id
	switch spec.id {
	case "org-csv", "matters", "codeowners":
		line += " --file FILE"
	case "git":
		line += " --repo-path DIR"
	case "github":
		line += " --repo OWNER/NAME"
	}
	if spec.indexFlag != "" {
		line += " --" + spec.indexFlag
	}
	return line
}

// mergeSuffix returns " --merge" when an index already exists, matching the
// flag a later manual index run would need to add onto it.
func mergeSuffix(opts *options) string {
	if indexExists(opts) {
		return " --merge"
	}
	return ""
}

// indexExists reports whether an on-disk index is already present.
func indexExists(opts *options) bool {
	_, err := os.Stat(opts.indexPath())
	return err == nil
}

// specByID returns the source with the given id.
func specByID(id string) (sourceSpec, bool) {
	for _, s := range connectSpecs() {
		if s.id == id {
			return s, true
		}
	}
	return sourceSpec{}, false
}

// specIDs returns every source id, for the unknown-source error message.
func specIDs() []string {
	specs := connectSpecs()
	ids := make([]string, len(specs))
	for i, s := range specs {
		ids[i] = s.id
	}
	return ids
}

// quietAbort maps a user backing out, by menu quit or end of input, to a clean
// exit rather than an error.
func quietAbort(err error) error {
	// Only a prompt-level abort or end-of-input is a clean exit. A network
	// error that happens to unwrap to io.EOF, such as a server closing a
	// connection mid-fetch, must not be swallowed as if the user backed out,
	// which would report a failed first index as success.
	if errors.Is(err, prompt.ErrAborted) || errors.Is(err, prompt.ErrInputClosed) {
		return nil
	}
	return err
}
