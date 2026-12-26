package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/prompt"
	"github.com/dcadolph/whotoask/internal/secret"
	"github.com/dcadolph/whotoask/internal/slack"
	"github.com/dcadolph/whotoask/internal/tokenhelp"
)

// TestConnectHelpMatchesKeychainBehavior pins the help text to what the
// command does. It offers the OS keychain, default yes, and --forget exists to
// undo it, so any copy claiming credentials are never written to disk is a
// lie the very next prompt exposes.
func TestConnectHelpMatchesKeychainBehavior(t *testing.T) {
	t.Parallel()
	long := newConnectCmd(&options{}).Long
	if strings.Contains(long, "never written to disk") {
		t.Error("connect help claims credentials are never written to disk while it offers the keychain")
	}
	if !strings.Contains(long, "keychain") {
		t.Error("connect help does not say where saved credentials go")
	}
}

// TestConnectSpecs verifies each source description is internally consistent: a
// credentialed source has a validator, a fix message, and complete fields; a
// no-credential source has neither validator nor fields. Connect offers exactly
// the sources the registry marks connectable.
func TestConnectSpecs(t *testing.T) {
	t.Parallel()
	valid := make(map[string]bool)
	for _, s := range engine.Sources() {
		if s.Connectable {
			valid[s.Name] = true
		}
	}
	seen := make(map[string]bool)
	for _, s := range connectSpecs() {
		if s.id == "" || s.title == "" || s.summary == "" {
			t.Errorf("spec %q is missing an id, title, or summary", s.id)
		}
		if seen[s.id] {
			t.Errorf("duplicate source id %q", s.id)
		}
		seen[s.id] = true
		if !valid[s.id] {
			t.Errorf("source id %q is not an index source", s.id)
		}
		if len(s.creds) > 0 {
			if s.validate == nil {
				t.Errorf("%q has credentials but no validate func", s.id)
			}
			if s.authFix == "" {
				t.Errorf("%q has credentials but no authFix", s.id)
			}
			for _, c := range s.creds {
				if c.env == "" || c.label == "" {
					t.Errorf("%q has an incomplete credential field: %+v", s.id, c)
				}
			}
		} else if s.validate != nil {
			t.Errorf("%q has no credentials but a validate func", s.id)
		}
	}
	if diff := cmp.Diff(valid, seen); diff != "" {
		t.Errorf("connect sources differ from the registry (-registry +connect):\n%s", diff)
	}
}

// TestConnectStatus verifies the non-interactive report lists every source and
// reflects whether its credentials are set, on stdout and without color.
func TestConnectStatus(t *testing.T) {
	for _, e := range []string{
		slackTokenEnv, githubTokenEnv, pagerdutyTokenEnv, jiraURLEnv, jiraEmailEnv,
		jiraTokenEnv, confluenceURLEnv, confluenceEmailEnv, confluenceTokenEnv,
	} {
		t.Setenv(e, "")
	}
	dir := t.TempDir()
	out, _, err := runCmd(t, "connect", "--status", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	report := string(out)
	for _, id := range []string{
		"org-csv", "codeowners", "git", "slack", "github", "jira", "confluence", "pagerduty",
	} {
		if !strings.Contains(report, id) {
			t.Errorf("status missing source %q:\n%s", id, report)
		}
	}
	if !strings.Contains(report, "not configured") {
		t.Errorf("expected a not-configured source:\n%s", report)
	}
	if strings.Contains(report, "\033[") {
		t.Errorf("color leaked into piped status:\n%q", report)
	}

	t.Setenv(slackTokenEnv, "xoxb-test")
	out2, _, err := runCmd(t, "connect", "--status", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status after configuring slack: %v", err)
	}
	if !strings.Contains(string(out2), "configured") {
		t.Errorf("slack not reported configured:\n%s", out2)
	}

	// The global output flags apply here like everywhere else: piped output is
	// machine-readable, and --json guarantees it.
	jsonOut, _, err := runCmd(t, "connect", "--status", "--json", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	var view connectStatusView
	if err := json.Unmarshal(jsonOut, &view); err != nil {
		t.Fatalf("status --json is not JSON: %v\n%s", err, jsonOut)
	}
	if len(view.Sources) == 0 || view.Index == "" {
		t.Errorf("status --json view = %+v, want sources and the index path", view)
	}
	slackConfigured := false
	for _, s := range view.Sources {
		if s.ID == "slack" && s.Configured {
			slackConfigured = true
		}
	}
	if !slackConfigured {
		t.Errorf("status --json does not report slack configured: %+v", view.Sources)
	}

	human, _, err := runCmd(t, "connect", "--status", "--human", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status --human: %v", err)
	}
	if json.Valid(human) {
		t.Errorf("status --human still emitted JSON:\n%s", human)
	}
}

// TestConnectNonInteractive verifies connect refuses to prompt without a
// terminal and points at the scriptable index command.
func TestConnectNonInteractive(t *testing.T) {
	t.Parallel()
	err := runCmdStdin(t, "connect")
	if !errors.Is(err, ErrBadArgs) {
		t.Fatalf("err = %v, want ErrBadArgs", err)
	}
}

// TestConnectUnknownSource verifies an unrecognized source is rejected before
// the terminal check, so it fails clearly even in a script.
func TestConnectUnknownSource(t *testing.T) {
	t.Parallel()
	err := runCmdStdin(t, "connect", "not-a-source")
	if !errors.Is(err, ErrUnknownSource) {
		t.Fatalf("err = %v, want ErrUnknownSource", err)
	}
}

// TestExplainAuthError verifies validation errors map to a specific fix: an auth
// status or Slack's logical error points at the credential guidance, and a
// transport error points at the URL and network.
func TestExplainAuthError(t *testing.T) {
	t.Parallel()
	spec := sourceSpec{authFix: "recreate the token"}
	tests := []struct {
		Name         string
		Err          error
		WantContains string
	}{ // Test 0-8: the status, sign-in, and error mappings.
		{Name: "unauthorized", Err: &httputil.StatusError{Code: 401}, WantContains: "recreate the token"},
		{Name: "forbidden", Err: &httputil.StatusError{Code: 403}, WantContains: "recreate the token"},
		{Name: "notfound", Err: &httputil.StatusError{Code: 404}, WantContains: "404"},
		{Name: "teapot", Err: &httputil.StatusError{Code: 418}, WantContains: "418"},
		{Name: "webpage", Err: &httputil.WebPageError{URL: "https://x.test/a"}, WantContains: "https://x.test/a"},
		{Name: "slack", Err: slack.ErrAPI, WantContains: "recreate the token"},
		{Name: "transport", Err: errors.New("dial tcp: no route to host"), WantContains: "Could not reach"},
		{
			Name: "signin", Err: fmt.Errorf("graph: %w: invalid_grant AADSTS65001", graph.ErrSignIn),
			WantContains: "Microsoft refused the sign-in (invalid_grant AADSTS65001). recreate the token",
		},
		{Name: "timeout", Err: ErrSignInTimeout, WantContains: "within five minutes"},
	}
	for testNum, test := range tests {
		got := explainAuthError(spec, test.Err)
		if !strings.Contains(got, test.WantContains) {
			t.Errorf("test %d (%s): got %q, want contains %q", testNum, test.Name, got, test.WantContains)
		}
	}
}

// TestCollect verifies collection reads a plain value and a secret without
// echoing the secret, and reuses a value already set in the environment.
func TestCollect(t *testing.T) {
	spec := sourceSpec{creds: []credField{
		{env: "WHOTOASK_TEST_URL", label: "URL"},
		{env: "WHOTOASK_TEST_TOKEN", label: "Token", secret: true},
	}}

	t.Setenv("WHOTOASK_TEST_URL", "")
	t.Setenv("WHOTOASK_TEST_TOKEN", "")
	store := secret.NewWith(&testKeychain{data: map[string]string{}})
	var out bytes.Buffer
	ui := prompt.New(strings.NewReader("https://x\ns3cr3t\n"), &out, &out)
	creds, err := collect(ui, store, spec)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if creds["WHOTOASK_TEST_URL"] != "https://x" || creds["WHOTOASK_TEST_TOKEN"] != "s3cr3t" {
		t.Errorf("creds = %v", creds)
	}
	if strings.Contains(out.String(), "s3cr3t") {
		t.Errorf("secret echoed into output: %q", out.String())
	}

	t.Setenv("WHOTOASK_TEST_URL", "https://preset")
	var out2 bytes.Buffer
	ui2 := prompt.New(strings.NewReader("y\nsecret2\n"), &out2, &out2)
	creds2, err := collect(ui2, store, spec)
	if err != nil {
		t.Fatalf("collect reuse: %v", err)
	}
	if creds2["WHOTOASK_TEST_URL"] != "https://preset" || creds2["WHOTOASK_TEST_TOKEN"] != "secret2" {
		t.Errorf("creds2 = %v", creds2)
	}
}

// runCmdStdin executes the root command with a scripted, non-terminal stdin,
// and returns the execution error.
func runCmdStdin(t *testing.T, args ...string) error {
	t.Helper()
	var out, errBuf bytes.Buffer
	root := newRootCmd()
	root.SetIn(strings.NewReader(""))
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs(args)
	return root.Execute()
}

// TestQuietAbortDistinguishesNetworkEOF verifies a clean exit only for a user
// backing out, not for a network error that unwraps to io.EOF. A server
// closing a connection mid-fetch during the first index once slipped through
// as success because both were io.EOF.
func TestQuietAbortDistinguishesNetworkEOF(t *testing.T) {
	t.Parallel()
	// A user ending input, or quitting the menu, is a clean exit.
	if err := quietAbort(prompt.ErrInputClosed); err != nil {
		t.Errorf("end of input should abort cleanly, got %v", err)
	}
	if err := quietAbort(prompt.ErrAborted); err != nil {
		t.Errorf("menu quit should abort cleanly, got %v", err)
	}
	// A network read that failed with io.EOF is a real failure and must survive.
	netErr := &url.Error{Op: "Post", URL: "https://x.example/api", Err: io.EOF}
	if err := quietAbort(fmt.Errorf("jira search: %w", netErr)); err == nil {
		t.Error("a network EOF was swallowed as a clean abort")
	}
	// Nil stays nil.
	if err := quietAbort(nil); err != nil {
		t.Errorf("nil became %v", err)
	}
}

// TestCheckCredsRecordsHost verifies the connect wizard's credential check writes the host it
// contacted to the host log, as one run of the source being connected.
func TestCheckCredsRecordsHost(t *testing.T) {
	t.Setenv(keyring.EnvKey, "")
	t.Setenv(keyring.EnvPassphrase, "")
	fake := &fakeapi.Jira{}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetErr(io.Discard)
	creds := map[string]string{jiraURLEnv: srv.URL, jiraEmailEnv: "ann@example.invalid", jiraTokenEnv: "test"}
	if err := checkCreds(cmd, &options{dataDir: dir}, jiraSpec(), creds); err != nil {
		t.Fatalf("checkCreds: %v", err)
	}
	got, err := engine.NewStore(engine.Dir(dir), nil).LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	var sources, hosts []string
	for _, run := range got.Runs {
		sources = append(sources, run.Source)
		for _, h := range run.Hosts {
			hosts = append(hosts, h.Host)
			if h.Failed {
				t.Errorf("host %s marked failed after an accepted check", h.Host)
			}
		}
	}
	if diff := cmp.Diff([]string{"jira"}, sources); diff != "" {
		t.Errorf("runs mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"127.0.0.1"}, hosts); diff != "" {
		t.Errorf("hosts mismatch (-want +got):\n%s", diff)
	}
}

// testTeamsCompany is a fake Microsoft Teams tenant with one team, one
// channel, and a thread between two people.
func testTeamsCompany() *fakeapi.Graph {
	ago := func(d time.Duration) time.Time { return time.Now().UTC().Add(-d).Truncate(time.Second) }
	return &fakeapi.Graph{
		Tenant: "tenant-1", ClientID: "client-1",
		Users: []fakeapi.GraphUser{
			{ID: "u1", DisplayName: "Ada Lane", Mail: "ada@example.com", UserPrincipalName: "ada@example.com"},
			{ID: "u2", DisplayName: "Bo Reyes", Mail: "bo@example.com", UserPrincipalName: "bo@example.com"},
		},
		Teams: []fakeapi.GraphTeam{{ID: "team-pay", DisplayName: "Payments", Channels: []fakeapi.GraphChannel{{
			ID: "c-general", DisplayName: "General", Description: "Card settlement",
			Messages: []fakeapi.GraphMessage{{
				ID: "r1", Created: ago(48 * time.Hour), FromUserID: "u1", Subject: "Ledger cutover",
				HTML: "<p>The <b>ledger</b> cutover is Friday</p>",
				Replies: []fakeapi.GraphMessage{
					{ID: "x1", Created: ago(47 * time.Hour), FromUserID: "u2", HTML: "Reconciliation job is ready"},
				},
			}},
		}}}},
	}
}

// testBrowser stands in for the system browser: it loads url and follows the
// sign-in's redirect back to the loopback listener.
func testBrowser(url string) error {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("browser landed on HTTP %d", resp.StatusCode)
	}
	return nil
}

// TestConnectTeams drives the Microsoft Teams wizard against the fake: the two
// typed ids, a browser sign-in back to the loopback listener, the check, the
// keychain save, and the first index. The keychain ends up holding all three
// values, the first index remembers conversations, and nothing the run prints
// holds a token.
func TestConnectTeams(t *testing.T) {
	fake := testTeamsCompany()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	for _, e := range []string{keyring.EnvKey, keyring.EnvPassphrase, teamsTenantEnv, teamsClientIDEnv, teamsRefreshEnv} {
		t.Setenv(e, "")
	}
	t.Setenv(teamsAuthorityEnv, srv.URL)
	t.Setenv(graphURLEnv, srv.URL)
	dir := t.TempDir()
	kc := &testKeychain{data: map[string]string{}}
	opts := &options{dataDir: dir, keychain: secret.NewWith(kc), pol: policy.Default()}
	var out, errOut bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	// Tenant, client id, keep in the keychain, index now, no private channels,
	// remember conversations.
	ui := prompt.New(strings.NewReader("tenant-1\nclient-1\ny\ny\nn\ny\n"), &out, &out)
	l := &teamsLoopback{open: testBrowser, after: time.After}
	if err := runConnect(cmd, opts, ui, teamsSpecWith(l)); err != nil {
		t.Fatalf("runConnect: %v\n%s\n%s", err, out.String(), errOut.String())
	}
	refresh := kc.data[teamsRefreshEnv]
	want := map[string]string{teamsTenantEnv: "tenant-1", teamsClientIDEnv: "client-1", teamsRefreshEnv: refresh}
	if diff := cmp.Diff(want, kc.data); diff != "" || refresh == "" {
		t.Errorf("keychain mismatch (-want +got):\n%s", diff)
	}
	s, err := graph.NewSignIn("tenant-1", "client-1", graph.WithAuthority(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(context.Background(), refresh); err != nil {
		t.Errorf("the stored sign-in does not work: %v", err)
	}
	printed := out.String() + errOut.String()
	if regexp.MustCompile(`(refresh|access)-\d+`).MatchString(printed) {
		t.Errorf("a token reached the output:\n%s", printed)
	}
	if strings.Contains(printed, "export "+teamsRefreshEnv) {
		t.Errorf("an export line for the sign-in was printed:\n%s", printed)
	}
	if !strings.Contains(printed, "Microsoft Teams indexed.") {
		t.Errorf("the first index did not finish:\n%s", printed)
	}
	if got := fake.Calls("/authorize"); got != 1 {
		t.Errorf("authorize calls = %d, want 1", got)
	}
	st := engine.NewStore(engine.Dir(dir), nil)
	eps, err := st.LoadEpisodes()
	if err != nil {
		t.Fatal(err)
	}
	if eps.Len() == 0 {
		t.Error("the first index remembered no conversations")
	}
	inv, err := st.LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"--episodes=true"}, inv["teams"]["standard"].Flags); diff != "" {
		t.Errorf("flags recorded for a refresh mismatch (-want +got):\n%s", diff)
	}
	if _, err := os.Stat(engine.Dir(dir).State()); err != nil {
		t.Errorf("the first index saved no read positions: %v", err)
	}
	hosts, err := st.LoadHosts()
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, run := range hosts.Runs {
		sources = append(sources, run.Source)
	}
	if diff := cmp.Diff([]string{"teams", "teams"}, sources); diff != "" {
		t.Errorf("host runs mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsStepsListEveryScope verifies the admin steps name each permission
// the sign-in asks for, so consent covers the whole request.
func TestTeamsStepsListEveryScope(t *testing.T) {
	t.Parallel()
	listed := strings.Fields(strings.Join(teamsSpec().steps, "\n"))
	for _, scope := range strings.Fields(graph.Scopes) {
		if !slices.Contains(listed, scope) {
			t.Errorf("the steps do not list %s", scope)
		}
	}
	if diff := cmp.Diff([]string{"     a  b  c  d", "     e"}, scopeLines("a b c d e")); diff != "" {
		t.Errorf("scope lines mismatch (-want +got):\n%s", diff)
	}
}

// TestFirstIndexFlags verifies each source's prompts end as the index command's
// own flags, which is what a refresh replays.
func TestFirstIndexFlags(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Want      error
		ID        string
		In        string
		WantFlags []string
	}{{ // Test 0: Slack with private channels and conversations.
		ID: "slack", In: "y\ny\n", WantFlags: []string{"--episodes=true", "--include-private=true"},
	}, { // Test 1: Teams with neither.
		ID: "teams", In: "n\nn\n",
	}, { // Test 2: One GitHub repository.
		ID: "github", In: "acme/pay\n",
		WantFlags: []string{"--episodes=true", "--github-emails=true", "--repo", "acme/pay"},
	}, { // Test 3: A GitHub organization.
		ID: "github", In: "\nacme\n",
		WantFlags: []string{"--episodes=true", "--github-emails=true", "--github-org=acme"},
	}, { // Test 4: GitHub with neither.
		ID: "github", In: "\n\n", Want: ErrBadArgs,
	}, { // Test 5: Two Jira projects.
		ID: "jira", In: "PAY OPS\n",
		WantFlags: []string{"--episodes=true", "--jira-project", "PAY", "--jira-project", "OPS"},
	}, { // Test 6: Every Confluence space.
		ID: "confluence", In: "\n",
	}, { // Test 7: PagerDuty asks nothing.
		ID: "pagerduty", WantFlags: []string{"--episodes=true"},
	}, { // Test 8: An org chart file.
		ID: "org-csv", In: "people.csv\n", WantFlags: []string{"--file=people.csv"},
	}, { // Test 9: CODEOWNERS with no path.
		ID: "codeowners", In: "\n", Want: ErrBadArgs,
	}, { // Test 10: Two repositories.
		ID: "git", In: "/a /b\n", WantFlags: []string{"--repo-path", "/a", "--repo-path", "/b"},
	}, { // Test 11: Git with no repository.
		ID: "git", In: "\n", Want: ErrBadArgs,
	}, { // Test 12: A source connect does not know.
		ID: "nope", Want: ErrUnknownSource,
	}, { // Test 13: A billing export.
		ID: "matters", In: "time.csv\n", WantFlags: []string{"--file=time.csv"},
	}, { // Test 14: The org chart from Microsoft Graph needs no scope.
		ID: "graph",
	}, { // Test 15: A file whose name holds a space, typed as it is.
		ID: "org-csv", In: "/src/our people.csv\n", WantFlags: []string{"--file=/src/our people.csv"},
	}, { // Test 16: The same file as a shell would take it.
		ID: "org-csv", In: "'/src/our people.csv'\n", WantFlags: []string{"--file=/src/our people.csv"},
	}, { // Test 17: Repositories in the home directory and with a space.
		ID: "git", In: "~/src/billing \"/src/my repo\"\n",
		WantFlags: []string{"--repo-path", filepath.Join(home, "src/billing"), "--repo-path", "/src/my repo"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var args engine.IndexArgs
			fs := pflag.NewFlagSet("connect", pflag.ContinueOnError)
			engine.RegisterIndexFlags(fs, &args)
			ui := prompt.New(strings.NewReader(test.In), io.Discard, io.Discard)
			err := firstIndexFlags(&options{pol: policy.Default()}, ui, test.ID, fs)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if test.Want != nil {
				return
			}
			if diff := cmp.Diff(test.WantFlags, engine.ReplayFlags(fs), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("flags mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestConnectIndexesEverySource checks that every source connect offers can go on to
// its first index, given an answer to each prompt, and that the command it names for
// later passes the source's own check of its flags.
func TestConnectIndexesEverySource(t *testing.T) {
	t.Parallel()
	for _, spec := range connectSpecs() {
		var args engine.IndexArgs
		fs := pflag.NewFlagSet("connect", pflag.ContinueOnError)
		engine.RegisterIndexFlags(fs, &args)
		ui := prompt.New(strings.NewReader("a/b\na/b\n"), io.Discard, io.Discard)
		opts := &options{pol: policy.Default().WithoutPrivateChannels()}
		if err := firstIndexFlags(opts, ui, spec.id, fs); err != nil {
			t.Errorf("%s: first index: %v", spec.id, err)
		}
		needsScope := slices.Contains([]string{"org-csv", "matters", "codeowners", "git", "github"}, spec.id)
		if later := laterIndex(spec); needsScope != (len(strings.Fields(later)) > 4) {
			t.Errorf("%s: later command %q, want its required flags: %v", spec.id, later, needsScope)
		}
	}
}

// TestCollectBlankOptional checks that a value marked optional may be left blank, as
// the Graph base URL's prompt says, and that the source then counts as configured.
func TestCollectBlankOptional(t *testing.T) {
	t.Setenv(graphTokenEnv, "")
	t.Setenv(graphURLEnv, "")
	store := secret.NewWith(&testKeychain{data: map[string]string{}})
	ui := prompt.New(strings.NewReader("token\n\n"), io.Discard, io.Discard)
	creds, err := collect(ui, store, graphSpec())
	if err != nil {
		t.Fatalf("a blank Graph base URL was refused: %v", err)
	}
	if diff := cmp.Diff(map[string]string{graphTokenEnv: "token"}, creds); diff != "" {
		t.Errorf("credentials mismatch (-want +got):\n%s", diff)
	}
	t.Setenv(graphTokenEnv, "token")
	if !credsSet(graphSpec()) {
		t.Error("Graph counts as not configured with only its token set")
	}
}

// TestSplitPaths checks that paths typed at a prompt are read as a shell would read
// them, and that a quote which is part of a name stays part of it.
func TestSplitPaths(t *testing.T) {
	t.Setenv("HOME", "/home/ann")
	tests := []struct {
		Line string
		Want []string
	}{{ // Test 0: Nothing typed.
		Line: "  ",
	}, { // Test 1: Two plain paths.
		Line: "/a  /b", Want: []string{"/a", "/b"},
	}, { // Test 2: The home directory, alone and as a prefix.
		Line: "~ ~/src/billing", Want: []string{"/home/ann", "/home/ann/src/billing"},
	}, { // Test 3: Somebody else's home and a ~ inside a name.
		Line: "~bob/src /a~b", Want: []string{"~bob/src", "/a~b"},
	}, { // Test 4: Quotes of both kinds.
		Line: `"/src/my repo" '~/our repo' /c`, Want: []string{"/src/my repo", "/home/ann/our repo", "/c"},
	}, { // Test 5: A path dragged into a terminal.
		Line: `/src/my\ repo\'s\ \(old\) /c`, Want: []string{"/src/my repo's (old)", "/c"},
	}, { // Test 6: An apostrophe in a name.
		Line: "/src/ann's /src/bob's", Want: []string{"/src/ann's", "/src/bob's"},
	}, { // Test 7: A quote that never closes.
		Line: "'tis /b", Want: []string{"'tis", "/b"},
	}}
	for testNum, test := range tests {
		if diff := cmp.Diff(test.Want, splitPaths(test.Line)); diff != "" {
			t.Errorf("test %d: splitPaths(%q) mismatch (-want +got):\n%s", testNum, test.Line, diff)
		}
	}
}

// TestConnectThenRefresh verifies a source added through connect is one a
// refresh knows, and a second file connected later leaves the first in place.
func TestConnectThenRefresh(t *testing.T) {
	src, dir := t.TempDir(), t.TempDir()
	opts := &options{dataDir: dir, keychain: secret.NewWith(&testKeychain{data: map[string]string{}}),
		pol: policy.Default()}
	for i, person := range []string{"Ada Lane,ada@example.com", "Bo Reyes,bo@example.com"} {
		file := filepath.Join(src, fmt.Sprintf("org%d.csv", i))
		if err := os.WriteFile(file, []byte("name,email\n"+person+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetErr(io.Discard)
		ui := prompt.New(strings.NewReader("y\n"+file+"\n"), io.Discard, io.Discard)
		if err := runConnect(cmd, opts, ui, sourceSpec{id: "org-csv", title: "Org chart"}); err != nil {
			t.Fatalf("connect %s: %v", file, err)
		}
	}
	out, errOut, err := runCmd(t, "refresh", "--data-dir", dir)
	if err != nil {
		t.Fatalf("refresh: %v\n%s\n%s", err, out, errOut)
	}
	ix, err := opts.loadIndex(&cobra.Command{})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ix.Graph.People); n != 2 {
		t.Errorf("people = %d, want both files' 2", n)
	}
}

// TestTokenSteps verifies connect prints the shared help word for word: the
// lead, the page to open, every step numbered, and the note, with a Server
// site's own steps in place of the Cloud ones.
func TestTokenSteps(t *testing.T) {
	t.Parallel()
	for _, h := range tokenhelp.All() {
		spec, ok := specByID(h.Source)
		if !ok {
			t.Fatalf("connect has no source %q", h.Source)
		}
		if (spec.server != nil) != (h.Server != nil) {
			t.Fatalf("%s: the wizard and the help disagree on a Server site", h.Source)
		}
		checkSteps(t, spec, h)
		if h.Server != nil {
			checkSteps(t, *spec.server, *h.Server)
		}
	}
}

// checkSteps reports any words of h that spec's steps leave out.
func checkSteps(t *testing.T, spec sourceSpec, h tokenhelp.Help) {
	t.Helper()
	printed := strings.Join(spec.steps, "\n")
	want := []string{h.Lead, h.Link, h.Note}
	for i, s := range h.Steps {
		want = append(want, fmt.Sprintf("%d. %s", i+1, s.Text))
	}
	for _, words := range want {
		if !strings.Contains(printed, words) {
			t.Errorf("%s: the steps leave out %q:\n%s", h.Source, words, printed)
		}
	}
}

// TestConnectServer verifies connect sets up a Jira site the company runs
// itself: it shows the Server steps, asks for no email, signs in with the token
// alone, and records the run so a refresh reads the site as a Server too.
func TestConnectServer(t *testing.T) {
	for _, e := range []string{jiraURLEnv, jiraEmailEnv, jiraTokenEnv} {
		t.Setenv(e, "")
	}
	srv := (&fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{{
		Key: "KAFKA-1", Summary: "consumer group rebalance storm", AssigneeEmail: "amaki@apache.invalid",
		ProjectKey: "KAFKA", ProjectName: "Kafka", Updated: "2026-06-20T09:30:00.000+0000",
	}}}).Server()
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	keys := &testKeychain{data: map[string]string{}}
	opts := &options{dataDir: dir, keychain: secret.NewWith(keys), pol: policy.Default()}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.SetErr(io.Discard)
	var shown strings.Builder
	ui := prompt.New(strings.NewReader("y\n"+srv.URL+"\npat\ny\ny\nKAFKA\n"), &shown, &shown)
	if err := runConnect(cmd, opts, ui, jiraSpec()); err != nil {
		t.Fatalf("connect: %v\n%s", err, shown.String())
	}
	if !strings.Contains(shown.String(), "Open Personal Access Tokens") ||
		strings.Contains(shown.String(), "id.atlassian.com") || strings.Contains(shown.String(), "email") {
		t.Errorf("the wizard did not show the Server steps alone:\n%s", shown.String())
	}
	if diff := cmp.Diff(map[string]string{jiraURLEnv: srv.URL, jiraTokenEnv: "pat"}, keys.data); diff != "" {
		t.Errorf("saved mismatch (-want +got):\n%s", diff)
	}
	runs, err := engine.NewStore(engine.Dir(dir), nil).LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	for scope, run := range runs["jira"] {
		if !slices.Contains(run.Flags, "--jira-server=true") {
			t.Errorf("scope %q replays %v, want --jira-server", scope, run.Flags)
		}
	}
	if len(runs["jira"]) != 1 {
		t.Errorf("runs = %v, want one for jira", runs)
	}
}

// TestCredsSetServer verifies a Jira site with no email counts as configured
// only off Atlassian's cloud, where every call needs the email.
func TestCredsSetServer(t *testing.T) {
	tests := []struct {
		Site string
		Want bool
	}{{ // Test 0: A company's own site.
		Site: "https://jira.company.com", Want: true,
	}, { // Test 1: A cloud site.
		Site: "https://acme.atlassian.net",
	}, { // Test 2: No site.
		Site: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Setenv(jiraURLEnv, test.Site)
			t.Setenv(jiraEmailEnv, "")
			t.Setenv(jiraTokenEnv, "pat")
			if got := credsSet(jiraSpec()); got != test.Want {
				t.Errorf("credsSet = %v, want %v", got, test.Want)
			}
		})
	}
}

// TestCollectSite verifies the wizard tidies a typed site address, says so, and
// warns about a cloud address on a site said to be the company's own.
func TestCollectSite(t *testing.T) {
	for _, e := range []string{jiraURLEnv, jiraEmailEnv, jiraTokenEnv} {
		t.Setenv(e, "")
	}
	tests := []struct {
		Spec      sourceSpec
		In        string
		WantURL   string
		WantShown string
		WantWarn  bool
	}{{ // Test 0: A pasted cloud page is cut back to its site.
		Spec: jiraSpec(), In: "acme.atlassian.net/jira/software\nann@example.invalid\ntoken\n",
		WantURL: "https://acme.atlassian.net", WantShown: "Using https://acme.atlassian.net",
	}, { // Test 1: A company's own site keeps its path.
		Spec: *jiraSpec().server, In: "https://company.com/jira/\ntoken\n",
		WantURL: "https://company.com/jira", WantShown: "Using https://company.com/jira",
	}, { // Test 2: A cloud address on the company's own site gets the warning.
		Spec: *jiraSpec().server, In: "https://acme.atlassian.net\ntoken\n",
		WantURL: "https://acme.atlassian.net", WantWarn: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			var shown strings.Builder
			ui := prompt.New(strings.NewReader(test.In), &shown, &shown)
			store := secret.NewWith(&testKeychain{data: map[string]string{}})
			creds, err := collect(ui, store, test.Spec)
			if err != nil {
				t.Fatal(err)
			}
			if creds[jiraURLEnv] != test.WantURL {
				t.Errorf("address = %q, want %q", creds[jiraURLEnv], test.WantURL)
			}
			if !strings.Contains(shown.String(), test.WantShown) {
				t.Errorf("the wizard did not say %q:\n%s", test.WantShown, shown.String())
			}
			if got := strings.Contains(shown.String(), "are Cloud sites"); got != test.WantWarn {
				t.Errorf("warned = %v, want %v:\n%s", got, test.WantWarn, shown.String())
			}
		})
	}
}

// TestExplainAuthErrorOutage verifies connect blames the source, and not the token,
// when the server is in trouble or out of patience, and still blames the token when
// the server refuses it.
func TestExplainAuthErrorOutage(t *testing.T) {
	t.Parallel()
	const unchecked = " Try again later. Your token wasn't checked."
	server := jiraSpec().server
	tests := []struct {
		Code       int
		WantResult string
	}{{ // Test 0: A server error.
		Code: http.StatusServiceUnavailable, WantResult: "Jira had a problem on its end (HTTP 503)." + unchecked,
	}, { // Test 1: Another server error.
		Code: http.StatusInternalServerError, WantResult: "Jira had a problem on its end (HTTP 500)." + unchecked,
	}, { // Test 2: A spent rate limit.
		Code: http.StatusTooManyRequests, WantResult: "Jira asked WhoToAsk to slow down." + unchecked,
	}, { // Test 3: A refused token.
		Code: http.StatusUnauthorized, WantResult: server.authFix,
	}, { // Test 4: A token without the access it needs.
		Code: http.StatusForbidden, WantResult: server.authFix,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(test.Code)
			}))
			t.Cleanup(srv.Close)
			err := server.validate(context.Background(), map[string]string{jiraURLEnv: srv.URL, jiraTokenEnv: "t"})
			if got := explainAuthError(*server, err); got != test.WantResult {
				t.Errorf("got %q from %v, want %q", got, err, test.WantResult)
			}
		})
	}
}
