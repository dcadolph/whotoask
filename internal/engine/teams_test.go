package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/vault"
)

// teamsTestRedirect is the loopback redirect the test sign-ins use.
const teamsTestRedirect = "http://localhost:8400"

// teamsFake serves a small Microsoft Teams company and returns the fake and the
// credentials a signed-in person holds for it: tenant, client id, a refresh
// token the fake issued, and the fake as both the authority and the Graph root.
func teamsFake(t *testing.T) (*fakeapi.Graph, map[string]string) {
	t.Helper()
	ago := func(d time.Duration) time.Time { return time.Now().UTC().Add(-d).Truncate(time.Second) }
	fake := &fakeapi.Graph{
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
	srv := fake.Server()
	t.Cleanup(srv.Close)
	return fake, map[string]string{
		TeamsTenantEnv:       fake.Tenant,
		TeamsClientIDEnv:     fake.ClientID,
		TeamsRefreshTokenEnv: teamsSignIn(t, srv.URL, fake.Tenant, fake.ClientID),
		TeamsAuthorityEnv:    srv.URL,
		GraphURLEnv:          srv.URL,
	}
}

// teamsSignIn runs the authorization code flow against the fake at authority,
// standing in for the browser, and returns the refresh token it issued.
func teamsSignIn(t *testing.T, authority, tenant, clientID string) string {
	t.Helper()
	s, err := graph.NewSignIn(tenant, clientID, graph.WithAuthority(authority))
	if err != nil {
		t.Fatal(err)
	}
	authURL, _, verifier, err := s.AuthorizeURL(teamsTestRedirect)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, authURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := s.Exchange(context.Background(), back.Query().Get("code"), verifier, teamsTestRedirect)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	return tokens.Refresh
}

// teamsIndexer returns an indexer over a fresh directory that reads creds and
// runs at the time clock points to.
func teamsIndexer(t *testing.T, creds map[string]string, clock *time.Time, log *bytes.Buffer) *Indexer {
	t.Helper()
	return &Indexer{
		Dir: Dir(t.TempDir()), Log: log, Policy: policy.Default(),
		Now:   func() time.Time { return *clock },
		Creds: func(env string) string { return creds[env] },
	}
}

// TestRefreshHoldsTeamsForADay verifies a refresh reads Microsoft Teams at most
// once a day after a run that succeeded, never holds a scope whose last try
// failed, and never holds an index run a person started.
func TestRefreshHoldsTeamsForADay(t *testing.T) {
	t.Parallel()
	then := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		Run      Run
		After    time.Duration
		Index    bool
		WantRead bool
	}{{ // Test 0: 23 hours after a run that succeeded, the refresh holds it.
		Run: Run{RanAt: then, AttemptedAt: then}, After: 23 * time.Hour,
	}, { // Test 1: 25 hours after, the refresh reads it.
		Run: Run{RanAt: then, AttemptedAt: then}, After: 25 * time.Hour, WantRead: true,
	}, { // Test 2: An hour after a failed try, the refresh reads it.
		Run:   Run{RanAt: then.Add(-2 * time.Hour), AttemptedAt: then, Error: "boom"},
		After: time.Hour, WantRead: true,
	}, { // Test 3: An index an hour after a run that succeeded reads it.
		Run: Run{RanAt: then, AttemptedAt: then}, After: time.Hour, Index: true, WantRead: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake, creds := teamsFake(t)
			signIns := fake.Calls("/token")
			clock := then.Add(test.After)
			var log bytes.Buffer
			x := teamsIndexer(t, creds, &clock, &log)
			run := test.Run
			run.Flags = []string{}
			store := NewStore(x.Dir, nil)
			if err := store.SaveInvocations(Invocations{"teams": {"standard": run}}); err != nil {
				t.Fatal(err)
			}
			var results []RefreshResult
			var err error
			if test.Index {
				err = x.Index(context.Background(), IndexRequest{Source: "teams"})
			} else {
				results, err = x.Refresh(context.Background(), nil, clock)
			}
			if err != nil {
				t.Fatalf("run: %v\n%s", err, log.String())
			}
			read := fake.Calls("/token") > signIns
			if diff := cmp.Diff(test.WantRead, read); diff != "" {
				t.Errorf("read mismatch (-want +got):\n%s\n%s", diff, log.String())
			}
			held := strings.Contains(log.String(), "teams: read less than a day ago, not read again. "+
				"Microsoft allows one check a day. Index reads it now.")
			if held == test.WantRead {
				t.Errorf("held line logged = %v, want %v:\n%s", held, !test.WantRead, log.String())
			}
			if test.Index {
				return
			}
			got, err := store.LoadInvocations()
			if err != nil {
				t.Fatal(err)
			}
			wantRun, wantResults := run, 0
			if test.WantRead {
				wantRun.RanAt, wantRun.AttemptedAt, wantRun.Error = clock, clock, ""
				wantRun.Found = got["teams"]["standard"].Found
				wantResults = 1
			}
			if diff := cmp.Diff(wantRun, got["teams"]["standard"]); diff != "" {
				t.Errorf("recorded run mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(wantResults, len(results)); diff != "" {
				t.Errorf("result count mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTeamsNeedsThreeCreds verifies the teams source refuses to build unless
// the tenant, the client id, and the sign-in are all set, and names all three.
func TestTeamsNeedsThreeCreds(t *testing.T) {
	t.Parallel()
	all := map[string]string{
		TeamsTenantEnv: "tenant-1", TeamsClientIDEnv: "client-1", TeamsRefreshTokenEnv: "refresh-1",
	}
	without := func(name string) map[string]string {
		c := map[string]string{}
		for k, v := range all {
			if k != name {
				c[k] = v
			}
		}
		return c
	}
	tests := []struct {
		Creds map[string]string
		Want  error
	}{{ // Test 0: Nothing set.
		Creds: nil, Want: ErrBadArgs,
	}, { // Test 1: No tenant.
		Creds: without(TeamsTenantEnv), Want: ErrBadArgs,
	}, { // Test 2: No client id.
		Creds: without(TeamsClientIDEnv), Want: ErrBadArgs,
	}, { // Test 3: No sign-in.
		Creds: without(TeamsRefreshTokenEnv), Want: ErrBadArgs,
	}, { // Test 4: All three build.
		Creds: all,
	}, { // Test 5: A tenant that could rewrite the sign-in URL is refused.
		Creds: map[string]string{
			TeamsTenantEnv: "a/b", TeamsClientIDEnv: "client-1", TeamsRefreshTokenEnv: "refresh-1",
		},
		Want: graph.ErrSignIn,
	}}
	spec, ok := SourceByName("teams")
	if !ok {
		t.Fatal("teams is not registered")
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			src, err := spec.New(SourceOptions{Creds: test.Creds})
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if err != nil {
				if errors.Is(test.Want, ErrBadArgs) {
					for _, name := range []string{TeamsTenantEnv, TeamsClientIDEnv, TeamsRefreshTokenEnv} {
						if !strings.Contains(err.Error(), name) {
							t.Errorf("message %q does not name %s", err, name)
						}
					}
				}
				return
			}
			if _, ok := src.(*connector.Teams); !ok {
				t.Errorf("source is %T, want *connector.Teams", src)
			}
		})
	}
}

// TestTeamsPrivateDeniedByPolicy verifies private and shared Teams channels are
// refused when the policy denies private channels, before any request is sent,
// and allowed when it does not.
func TestTeamsPrivateDeniedByPolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Policy         policy.Policy
		IncludePrivate bool
		Want           error
	}{{ // Test 0: Private channels under a policy that denies them.
		Policy: policy.Default().WithoutPrivateChannels(), IncludePrivate: true, Want: ErrBadArgs,
	}, { // Test 1: Private channels under a policy that allows them.
		Policy: policy.Default(), IncludePrivate: true,
	}, { // Test 2: Standard channels need no policy answer.
		Policy: policy.Default().WithoutPrivateChannels(),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake, creds := teamsFake(t)
			signIns := fake.Calls("/token")
			clock := time.Now()
			var log bytes.Buffer
			x := teamsIndexer(t, creds, &clock, &log)
			x.Policy = test.Policy
			req := IndexRequest{Source: "teams"}
			req.IncludePrivate = test.IncludePrivate
			err := x.Index(context.Background(), req)
			if !errors.Is(err, test.Want) {
				t.Fatalf("Index = %v, want %v\n%s", err, test.Want, log.String())
			}
			if test.Want == nil {
				return
			}
			if !strings.Contains(err.Error(), "private-channel ingest is disabled by policy") {
				t.Errorf("message %q does not name the policy", err)
			}
			if got := fake.Calls("/token"); got != signIns {
				t.Errorf("a refused run sent %d sign-in requests", got-signIns)
			}
		})
	}
}

// TestTeamsArchiveNeedsKey verifies keeping the words of Teams conversations is
// refused with no index key, before any request is sent, and allowed with one,
// and that the kept words reach disk only sealed under that key.
func TestTeamsArchiveNeedsKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Keyed bool
		Want  error
	}{{ // Test 0: No key.
		Want: ErrBadArgs,
	}, { // Test 1: A key.
		Keyed: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake, creds := teamsFake(t)
			signIns := fake.Calls("/token")
			clock := time.Now()
			var log bytes.Buffer
			x := teamsIndexer(t, creds, &clock, &log)
			var c vault.Codec
			if test.Keyed {
				c = testKeyCodec(t)
				x.Codec = func() (vault.Codec, error) { return c, nil }
			}
			req := IndexRequest{Source: "teams"}
			req.Archive = true
			err := x.Index(context.Background(), req)
			if !errors.Is(err, test.Want) {
				t.Fatalf("Index = %v, want %v\n%s", err, test.Want, log.String())
			}
			read := fake.Calls("/token") > signIns
			if read != (test.Want == nil) {
				t.Errorf("read = %v, want %v", read, test.Want == nil)
			}
			raw, err := os.ReadFile(x.Dir.Episodes())
			if !test.Keyed {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("episodes file read = %v, want it absent", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("read episodes: %v", err)
			}
			for _, words := range []string{"ledger", "Ledger", "Reconciliation", "Friday"} {
				if bytes.Contains(raw, []byte(words)) {
					t.Errorf("episodes file holds %q unsealed", words)
				}
			}
			store, err := NewStore(x.Dir, c).LoadEpisodes()
			if err != nil {
				t.Fatalf("load episodes: %v", err)
			}
			ep, ok := store.Episode("teams:c-general:r1")
			if !ok {
				t.Fatalf("thread not stored")
			}
			if got := ep.ArchiveText(); !strings.Contains(got, "Reconciliation job is ready") {
				t.Errorf("archive = %q, want the reply kept under the key", got)
			}
		})
	}
}

// TestTeamsSavesRenewedSignIn verifies a run hands the renewed refresh token to
// SaveCred, and a sign-in the environment supplies is used, never written back,
// and named once in the log.
func TestTeamsSavesRenewedSignIn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		SaveErr   error
		WantLog   string
		WantSaved bool
	}{{ // Test 0: The renewed sign-in is saved.
		WantSaved: true,
	}, { // Test 1: The environment holds the sign-in.
		SaveErr: ErrCredFromEnv,
		WantLog: "teams: the sign-in comes from the environment and is not renewed. Sign in again within 90 days.",
	}, { // Test 2: The keychain refuses, and the run goes on with a warning.
		SaveErr: errors.New("keychain locked"),
		WantLog: "warning: teams: could not save the renewed sign-in: keychain locked",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, creds := teamsFake(t)
			clock := time.Now()
			var log bytes.Buffer
			x := teamsIndexer(t, creds, &clock, &log)
			saved := map[string]string{}
			x.SaveCred = func(name, value string) error {
				if test.SaveErr != nil {
					return test.SaveErr
				}
				saved[name] = value
				return nil
			}
			if err := x.Index(context.Background(), IndexRequest{Source: "teams"}); err != nil {
				t.Fatalf("Index: %v\n%s", err, log.String())
			}
			renewed, ok := saved[TeamsRefreshTokenEnv]
			if ok != test.WantSaved || (ok && renewed == creds[TeamsRefreshTokenEnv]) {
				t.Errorf("saved = %v, want a renewed sign-in saved %v", saved, test.WantSaved)
			}
			if test.WantLog != "" && strings.Count(log.String(), test.WantLog) != 1 {
				t.Errorf("log does not hold %q once:\n%s", test.WantLog, log.String())
			}
			if strings.Contains(log.String(), creds[TeamsRefreshTokenEnv]) {
				t.Error("the log holds the refresh token")
			}
		})
	}
}

// TestTeamsSignInErrorIsExplained verifies a refused Microsoft sign-in comes
// back as an auth error that names Microsoft's code and both ways to sign in
// again, and holds nothing else Microsoft sent.
func TestTeamsSignInErrorIsExplained(t *testing.T) {
	t.Parallel()
	_, creds := teamsFake(t)
	creds[TeamsRefreshTokenEnv] = "refresh-never-issued"
	clock := time.Now()
	var log bytes.Buffer
	x := teamsIndexer(t, creds, &clock, &log)
	err := x.Index(context.Background(), IndexRequest{Source: "teams"})
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("Index = %v, want ErrAuth", err)
	}
	want := "source rejected the request: Microsoft refused the Teams sign-in (invalid_grant AADSTS70000). " +
		"Sign in again with whotoask connect teams, or with Sign In on the Microsoft Teams card"
	if diff := cmp.Diff(want, err.Error()); diff != "" {
		t.Errorf("message mismatch (-want +got):\n%s", diff)
	}
}

// TestExplainSignInErrorFix verifies the fix fits why Microsoft refused, and
// that the code stays the only thing in parentheses, which the Mac app reads.
func TestExplainSignInErrorFix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Code    string
		WantFix string
	}{{ // Test 0: An unknown directory.
		Code: "invalid_request AADSTS90002", WantFix: "no organization by that directory ID",
	}, { // Test 1: An unknown app.
		Code: "unauthorized_client AADSTS700016", WantFix: "no app by that application ID",
	}, { // Test 2: No admin consent.
		Code: "invalid_grant AADSTS65001", WantFix: "An admin has to grant consent",
	}, { // Test 3: A sign-in that ran out.
		Code: "invalid_grant AADSTS700082", WantFix: "Sign in again with whotoask connect teams",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := explainSignInError(fmt.Errorf("%w: %s", graph.ErrSignIn, test.Code)).Error()
			if !strings.Contains(got, "("+test.Code+"). ") || !strings.Contains(got, test.WantFix) {
				t.Errorf("message = %q, want the code and %q", got, test.WantFix)
			}
			if strings.Count(got, ")") != 1 {
				t.Errorf("message = %q, want one closing parenthesis", got)
			}
		})
	}
}

// TestSignInCode verifies the code read from a refused sign-in.
func TestSignInCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Err      error
		WantCode string
	}{{ // Test 0: The error value and the AADSTS code.
		Err:      fmt.Errorf("teams tenant: graph: %w: invalid_grant AADSTS65001", graph.ErrSignIn),
		WantCode: "invalid_grant AADSTS65001",
	}, { // Test 1: Not a sign-in error.
		Err: errors.New("boom"), WantCode: "no code",
	}, { // Test 2: A sign-in error with nothing after it.
		Err: graph.ErrSignIn, WantCode: "no code",
	}, { // Test 3: Nil.
		WantCode: "no code",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantCode, SignInCode(test.Err)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestIndexScopeTeams verifies the Teams watermark scope follows the private
// channel flag, so turning it on starts a fresh read, and that Slack's scope
// did not move.
func TestIndexScopeTeams(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Source    string
		In        ScopeInputs
		WantScope string
	}{{ // Test 0: Teams with private channels.
		Source: "teams", In: ScopeInputs{IncludePrivate: true}, WantScope: "all",
	}, { // Test 1: Teams without.
		Source: "teams", WantScope: "standard",
	}, { // Test 2: Slack with private channels.
		Source: "slack", In: ScopeInputs{IncludePrivate: true}, WantScope: "all",
	}, { // Test 3: Slack without.
		Source: "slack", WantScope: "public",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantScope, IndexScope(test.Source, test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
