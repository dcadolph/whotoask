package engine

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/slack"
)

// testDoer answers every request with one error.
type testDoer struct {
	// err is the answer.
	err error
}

// Do returns the error the way an http.Client does, naming the whole request.
func (d testDoer) Do(req *http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: d.err}
}

// TestExplainOutage verifies the app's sentence and the command line's for each
// way a source gives no usable answer, and that neither holds the request.
func TestExplainOutage(t *testing.T) {
	t.Parallel()
	const (
		company = "couldn't reach jira.company.com. Check the site address and your connection. " +
			"If it only opens on your company's VPN, connect to that first."
		cert = "couldn't make a secure connection to jira.company.com. " +
			"Its certificate isn't trusted on this computer. Ask your IT team."
		site = "https://jira.company.com"
	)
	dial := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	tests := []struct {
		Source   string
		Site     string
		In       error
		WantApp  string
		WantCLI  string
		WantKind FailureKind
	}{{ // Test 0: A refused connection.
		Source: "Jira", Site: site, In: dial(syscall.ECONNREFUSED), WantKind: KindUnreachable,
		WantApp: company, WantCLI: "Jira: " + company + " (connection refused)",
	}, { // Test 1: A name that does not exist.
		Source: "Jira", Site: site, In: dial(&net.DNSError{Err: "no such host", IsNotFound: true}),
		WantKind: KindUnreachable, WantApp: company, WantCLI: "Jira: " + company + " (no such host)",
	}, { // Test 2: A timeout.
		Source: "Jira", Site: site, In: context.DeadlineExceeded, WantKind: KindUnreachable,
		WantApp: company, WantCLI: "Jira: " + company + " (timed out)",
	}, { // Test 3: No route.
		Source: "Jira", Site: site, In: dial(syscall.EHOSTUNREACH), WantKind: KindUnreachable,
		WantApp: company, WantCLI: "Jira: " + company + " (no route to host)",
	}, { // Test 4: A dropped connection.
		Source: "Jira", Site: site, In: io.EOF, WantKind: KindUnreachable,
		WantApp: company, WantCLI: "Jira: " + company + " (connection dropped)",
	}, { // Test 5: A cloud site is behind no VPN.
		Source: "Confluence", Site: "https://acme.atlassian.net", In: io.EOF, WantKind: KindUnreachable,
		WantApp: "couldn't reach acme.atlassian.net. Check the site address and your connection.",
		WantCLI: "Confluence: couldn't reach acme.atlassian.net. Check the site address and your connection. " +
			"(connection dropped)",
	}, { // Test 6: A fixed address has nothing to check but the connection.
		Source: "Slack", Site: "https://slack.com", In: io.EOF, WantKind: KindUnreachable,
		WantApp: "couldn't reach slack.com. Check your connection.",
		WantCLI: "Slack: couldn't reach slack.com. Check your connection. (connection dropped)",
	}, { // Test 7: A port shows only when it is not the usual one.
		Source: "PagerDuty", Site: "https://pd.example:8443", In: io.EOF, WantKind: KindUnreachable,
		WantApp: "couldn't reach pd.example:8443. Check your connection.",
		WantCLI: "PagerDuty: couldn't reach pd.example:8443. Check your connection. (connection dropped)",
	}, { // Test 8: The usual port stays out.
		Source: "GitHub", Site: "https://api.github.com:443", In: io.EOF, WantKind: KindUnreachable,
		WantApp: "couldn't reach api.github.com. Check your connection.",
		WantCLI: "GitHub: couldn't reach api.github.com. Check your connection. (connection dropped)",
	}, { // Test 9: An untrusted certificate is its own line and has no kind.
		Source: "Jira", Site: site, In: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}},
		WantApp: cert, WantCLI: "Jira: " + cert + " (x509: certificate signed by unknown authority)",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := httputil.GetJSON(context.Background(), testDoer{err: test.In}, 0,
				test.Site+"/rest/api/2/search?jql=project+in+PAY", nil)
			got := ExplainSourceError(test.Source, fmt.Errorf("jira search: %w", err))
			if diff := cmp.Diff(test.WantApp, got.Error()); diff != "" {
				t.Errorf("app text (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantCLI, Detail(got)); diff != "" {
				t.Errorf("command line text (-want +got):\n%s", diff)
			}
			var conn *ConnFailure
			if !errors.As(got, &conn) || conn.Kind != test.WantKind {
				t.Errorf("failure = %+v, want kind %q", conn, test.WantKind)
			}
			for _, text := range []string{got.Error(), Detail(got), err.Error()} {
				if strings.Contains(text, "http") || strings.Contains(text, "Get") || strings.Contains(text, "?") {
					t.Errorf("%q shows the request", text)
				}
			}
			if !errors.Is(got, test.In) {
				t.Errorf("%v does not wrap %v", got, test.In)
			}
		})
	}
}

// TestExplainServerTrouble verifies a server error and a spent rate limit read as
// the source's own trouble, whichever client reported them.
func TestExplainServerTrouble(t *testing.T) {
	t.Parallel()
	down := &httputil.StatusError{Code: http.StatusServiceUnavailable, URL: "https://jira.company.com/rest"}
	tests := []struct {
		In         error
		WantResult string
	}{{ // Test 0: A server error.
		In:         fmt.Errorf("jira search: %w", down),
		WantResult: "Jira had a problem on its end (HTTP 503). Try again later.",
	}, { // Test 1: The shared rate limit.
		In: httputil.ErrRateLimited, WantResult: "Jira asked WhoToAsk to slow down. Try again later.",
	}, { // Test 2: A client's own rate limit.
		In:         fmt.Errorf("slack users.list: %w", slack.ErrRateLimited),
		WantResult: "Jira asked WhoToAsk to slow down. Try again later.",
	}, { // Test 3: A 429 no client retried.
		In:         &httputil.StatusError{Code: http.StatusTooManyRequests},
		WantResult: "Jira asked WhoToAsk to slow down. Try again later.",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := ExplainSourceError("Jira", test.In)
			if got.Error() != test.WantResult || Detail(got) != test.WantResult {
				t.Errorf("got %q and %q, want %q", got, Detail(got), test.WantResult)
			}
			if !errors.Is(got, test.In) {
				t.Errorf("%v does not wrap %v", got, test.In)
			}
		})
	}
}

// TestExplainLeavesOthers verifies a canceled request and a refused handshake are
// not reported as a host that cannot be reached.
func TestExplainLeavesOthers(t *testing.T) {
	t.Parallel()
	for testNum, in := range []error{
		context.Canceled, // Test 0: A person stopped the run.
		&net.OpError{Op: "remote error", Err: tls.AlertError(40)}, // Test 1: The host answered and refused.
	} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := httputil.GetJSON(context.Background(), testDoer{err: in}, 0, "https://jira.company.com/a?b=c", nil)
			got := ExplainSourceError("Jira", err)
			var conn *ConnFailure
			if errors.As(got, &conn) || !errors.Is(got, in) {
				t.Errorf("got %v, want it left as it was", got)
			}
			if strings.Contains(got.Error(), "https") {
				t.Errorf("%q shows the request", got)
			}
		})
	}
}

// TestExplainRealConnections verifies the types real connections fail with: a
// closed port, a certificate nobody vouched for, and an answer cut off partway.
func TestExplainRealConnections(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)
	cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "{")
	}))
	t.Cleanup(cut.Close)
	tests := []struct {
		URL       string
		WantStart string
		WantKind  FailureKind
	}{{ // Test 0: A closed port.
		URL: closed.URL, WantStart: "couldn't reach 127.0.0.1:", WantKind: KindUnreachable,
	}, { // Test 1: A self-signed certificate.
		URL: untrusted.URL, WantStart: "couldn't make a secure connection to 127.0.0.1:",
	}, { // Test 2: An answer cut off partway.
		URL: cut.URL, WantStart: "couldn't reach 127.0.0.1:", WantKind: KindUnreachable,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := httputil.GetJSON(context.Background(), httputil.NewClient(5*time.Second), 0, test.URL+"/a?b=c", nil)
			got := ExplainSourceError("Jira", err)
			var conn *ConnFailure
			if !errors.As(got, &conn) || conn.Kind != test.WantKind || !strings.HasPrefix(got.Error(), test.WantStart) {
				t.Errorf("got %v from %v, want kind %q and %q", got, err, test.WantKind, test.WantStart)
			}
		})
	}
}

// TestRefreshRecordsUnreachable verifies a source that cannot be reached is saved
// with its kind and host, that a try a person asked for counts only when it is the
// first, that another kind of failure starts the count again, and that only a
// success clears a mark.
func TestRefreshRecordsUnreachable(t *testing.T) {
	t.Parallel()
	good := authJira(t)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	host := strings.TrimPrefix(down.URL, "http://")
	site, token := down.URL, "good"
	dir := Dir(t.TempDir())
	store := NewStore(dir, nil)
	then := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	flags := []string{"--jira-server=true", "--jira-project", "KAFKA"}
	if err := store.SaveInvocations(Invocations{
		"jira": {"project:KAFKA": {Flags: flags, RanAt: then, AttemptedAt: then}},
	}); err != nil {
		t.Fatal(err)
	}
	log := &strings.Builder{}
	clock := then
	x := &Indexer{
		Dir: dir, Log: log, Policy: policy.Default(), Now: func() time.Time { return clock },
		Creds: func(name string) string {
			if name == JiraURLEnv {
				return site
			}
			return token
		},
	}
	type outcome struct {
		// Kind, Host, OnItsOwn, and Misses are the saved fields under test.
		Kind     FailureKind
		Host     string
		OnItsOwn bool
		Misses   int
		// Marked is the saved mark, false when none is saved.
		Marked bool
	}
	steps := []struct {
		Site, Token string
		OnItsOwn    bool
		WantResult  outcome
	}{ // Step 0 to 6: Two tries on its own, a rejected token, one more, one a person asked for, a success, one more.
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 1, false}},
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 2, false}},
		{Site: good, Token: "wrong", OnItsOwn: true, WantResult: outcome{OnItsOwn: true, Marked: true}},
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 1, true}},
		{Site: down.URL, Token: "good", WantResult: outcome{KindUnreachable, host, false, 1, true}},
		{Site: good, Token: "good", OnItsOwn: true},
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 1, false}},
	}
	for stepNum, step := range steps {
		site, token, x.Try = step.Site, step.Token, Try{OnItsOwn: step.OnItsOwn}
		clock = clock.Add(time.Hour)
		_, _ = x.Refresh(context.Background(), nil, clock)
		inv, err := store.LoadInvocations()
		if err != nil {
			t.Fatal(err)
		}
		run := inv["jira"]["project:KAFKA"]
		got := outcome{run.Kind, run.Host, run.OnItsOwn, run.Misses, run.Marked != nil && *run.Marked}
		if diff := cmp.Diff(step.WantResult, got); diff != "" {
			t.Errorf("step %d (-want +got):\n%s", stepNum, diff)
		}
	}
	if strings.Contains(log.String(), "connection refused") || strings.Contains(log.String(), "http") {
		t.Errorf("the app's log shows more than the sentence:\n%s", log)
	}
	log.Reset()
	site, x.Causes = down.URL, true
	_, _ = x.Refresh(context.Background(), nil, clock)
	if !strings.Contains(log.String(), "(connection refused)") || strings.Contains(log.String(), "http") {
		t.Errorf("the command line's log does not end with the cause alone:\n%s", log)
	}
}

// TestLoadInvocationsFrom521 verifies a refresh record saved by 5.2.1 reads as a
// failure with no kind.
func TestLoadInvocationsFrom521(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const saved = `{"jira":{"project:A":{"flags":["--jira-project","A"],"ran_at":"2026-12-20T12:00:00Z",` +
		`"attempted_at":"2026-12-21T12:00:00Z","error":"jira search: Get \"https://x.test/?a=b\": EOF"}}}`
	if err := os.WriteFile(filepath.Join(dir, "refresh.json"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	inv, err := NewStore(Dir(dir), nil).LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	run := inv["jira"]["project:A"]
	if run.Error == "" || run.Kind != "" || run.OnItsOwn || run.Misses != 0 {
		t.Errorf("run = %+v, want a failure with no kind", run)
	}
}

// TestRunMarks verifies when a source is shown as failed: what puts a mark up, that
// only a success takes it down, and how each try counts toward the next one.
func TestRunMarks(t *testing.T) {
	t.Parallel()
	worked := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	own, person := Try{OnItsOwn: true}, Try{}
	offline := Try{Offline: true}
	yes := true
	away := error(&ConnFailure{Kind: KindUnreachable, Host: "x.test", text: "couldn't reach x.test"})
	refused := errors.New("token rejected")
	untrusted := error(&ConnFailure{Host: "x.test", text: "not trusted"})
	down, busy := error(&Outage{Kind: KindOutage, text: "down"}), error(&Outage{Kind: KindRateLimit, text: "busy"})
	no := false
	type step struct {
		// After is how long after the source worked the try ran.
		After time.Duration
		// Err is how the try ended, nil for a success.
		Err error
		// Try is who started it and with what network.
		Try Try
	}
	tests := []struct {
		Start       Run
		Steps       []step
		At          time.Duration
		WantWaiting bool
		WantMisses  int
	}{{ // Test 0: The app's own miss waits until a day after the source worked.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, away, own}}, At: 24*time.Hour - time.Second,
		WantWaiting: true, WantMisses: 1,
	}, { // Test 1: A day after it worked it is marked, with no try in between.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, away, own}}, At: 24 * time.Hour, WantMisses: 1,
	}, { // Test 2: A person's miss marks at once, and the app's own miss after it keeps the mark.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, away, person}, {2 * time.Hour, away, own}},
		At: 2 * time.Hour, WantMisses: 2,
	}, { // Test 3: A rejected token, then an unreachable site.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, refused, own}, {2 * time.Hour, away, own}},
		At: 2 * time.Hour, WantMisses: 1,
	}, { // Test 4: An untrusted certificate marks at once and starts no early try.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, untrusted, own}}, At: time.Hour,
	}, { // Test 5: Three presses count as one miss.
		Start: Run{RanAt: worked}, Steps: []step{{1, away, person}, {2, away, person}, {3, away, person}}, At: 3,
		WantMisses: 1,
	}, { // Test 6: A press after two misses of the app's own leaves the count alone.
		Start: Run{RanAt: worked}, Steps: []step{{1, away, own}, {2, away, own}, {3, away, person}}, At: 3,
		WantMisses: 2,
	}, { // Test 7: A press with no network waits.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, away, offline}}, At: time.Hour,
		WantWaiting: true, WantMisses: 1,
	}, { // Test 8: It puts up no new mark however long ago the source worked.
		Start: Run{RanAt: worked}, Steps: []step{{30 * time.Hour, away, offline}}, At: 31 * time.Hour,
		WantWaiting: true, WantMisses: 1,
	}, { // Test 9: The next try that has a network marks it then.
		Start: Run{RanAt: worked}, Steps: []step{{30 * time.Hour, away, offline}, {31 * time.Hour, away, own}},
		At: 31 * time.Hour, WantMisses: 2,
	}, { // Test 10: A mark already there stays with no network.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, refused, own}, {2 * time.Hour, away, offline}},
		At: 2 * time.Hour, WantMisses: 1,
	}, { // Test 11: So does one that came up because a day ran out.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, away, own}, {25 * time.Hour, away, offline}},
		At: 25 * time.Hour, WantMisses: 1,
	}, { // Test 12: A source that never worked is marked with no network.
		Steps: []step{{time.Hour, away, offline}}, At: time.Hour, WantMisses: 1,
	}, { // Test 13: A rejected token with no network is still marked.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, refused, offline}}, At: time.Hour,
	}, { // Test 14: A success clears the mark, and the next miss waits.
		Start: Run{RanAt: worked},
		Steps: []step{{time.Hour, refused, own}, {2 * time.Hour, nil, own}, {3 * time.Hour, away, own}},
		At:    3 * time.Hour, WantWaiting: true, WantMisses: 1,
	}, { // Test 15: A 5.2.2 record of the app's own miss waits.
		Start: Run{RanAt: worked, Error: "x", Kind: KindUnreachable, OnItsOwn: true, Misses: 1}, At: time.Hour,
		WantWaiting: true, WantMisses: 1,
	}, { // Test 16: A 5.2.2 record of a press is marked.
		Start: Run{RanAt: worked, Error: "x", Kind: KindUnreachable}, At: time.Hour,
	}, { // Test 17: The app's own miss after it keeps that mark.
		Start: Run{RanAt: worked, Error: "x", Kind: KindUnreachable}, Steps: []step{{time.Hour, away, own}},
		At: time.Hour, WantMisses: 1,
	}, { // Test 18: A 5.2.1 record has no kind and is marked.
		Start: Run{RanAt: worked, Error: "x"}, At: time.Hour,
	}, { // Test 19: A saved mark holds on its own.
		Start: Run{RanAt: worked, Error: "x", Kind: KindUnreachable, OnItsOwn: true, Marked: &yes}, At: time.Hour,
	}, { // Test 20: A source that works is not waiting.
		Start: Run{RanAt: worked}, At: 48 * time.Hour,
	}, { // Test 21: A server error and then a spent rate limit wait, and both count.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, down, own}, {2 * time.Hour, busy, own}},
		At: 2 * time.Hour, WantWaiting: true, WantMisses: 2,
	}, { // Test 22: They are marked a day after the source worked.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, down, own}}, At: 24 * time.Hour, WantMisses: 1,
	}, { // Test 23: A person's try marks a server error at once, whatever the network looked like.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, down, offline}}, At: time.Hour, WantMisses: 1,
	}, { // Test 24: The count carries on from an unreachable host to a server error.
		Start: Run{RanAt: worked}, Steps: []step{{1, away, own}, {2, away, own}, {3, down, own}}, At: 3,
		WantWaiting: true, WantMisses: 3,
	}, { // Test 25: A rejected token, then a server error.
		Start: Run{RanAt: worked}, Steps: []step{{time.Hour, refused, own}, {2 * time.Hour, down, own}},
		At: 2 * time.Hour, WantMisses: 1,
	}, { // Test 26: A source that never worked is marked by a server error.
		Steps: []step{{time.Hour, down, own}}, At: time.Hour, WantMisses: 1,
	}, { // Test 27: A server error 5.2.3 saved has no kind and is marked.
		Start: Run{RanAt: worked, Error: "x", OnItsOwn: true, Marked: &yes}, At: time.Hour,
	}, { // Test 28: A 5.2.3 record that waits still waits.
		Start: Run{RanAt: worked, Error: "x", Kind: KindUnreachable, Misses: 1, Marked: &no}, At: time.Hour,
		WantWaiting: true, WantMisses: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			store := NewStore(Dir(t.TempDir()), nil)
			if err := store.SaveInvocations(Invocations{"jira": {"a": test.Start}}); err != nil {
				t.Fatal(err)
			}
			for _, s := range test.Steps {
				if err := store.RecordAttempt("jira", "a", worked.Add(s.After), s.Err, s.Try); err != nil {
					t.Fatal(err)
				}
			}
			inv, err := store.LoadInvocations()
			if err != nil {
				t.Fatal(err)
			}
			run := inv["jira"]["a"]
			if got := run.Waiting(worked.Add(test.At)); got != test.WantWaiting || run.Misses != test.WantMisses {
				t.Errorf("waiting = %t with %d misses, want %t with %d: %+v",
					got, run.Misses, test.WantWaiting, test.WantMisses, run)
			}
		})
	}
}

// TestRecordIndexFailure verifies a failed index run is saved on every recorded scope
// of its source when it would stop them too, and on none when it would not.
func TestRecordIndexFailure(t *testing.T) {
	t.Parallel()
	worked := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	away := error(&ConnFailure{Kind: KindUnreachable, Host: "x.test", text: "couldn't reach x.test"})
	marked, unmarked := true, false
	base := Run{Flags: []string{"--a"}, RanAt: worked, AttemptedAt: worked}
	missed := base
	missed.AttemptedAt, missed.Error = worked.Add(time.Hour), "couldn't reach x.test"
	missed.Kind, missed.Host, missed.Misses, missed.Marked = KindUnreachable, "x.test", 1, &marked
	rejected := missed
	rejected.Kind, rejected.Host, rejected.Misses = "", "", 0
	down := rejected
	down.Kind, down.Misses = KindOutage, 1
	offline := missed
	offline.Offline, offline.Marked = true, &unmarked
	tests := []struct {
		Source     string
		Err        error
		Offline    bool
		WantResult Run
	}{{ // Test 0: Unreachable.
		Source: "jira", Err: fmt.Errorf("wrapped: %w", away), WantResult: missed,
	}, { // Test 1: Unreachable with no network.
		Source: "jira", Err: away, Offline: true, WantResult: offline,
	}, { // Test 2: Another failure.
		Source: "jira", Err: errors.New("token rejected"), WantResult: base,
	}, { // Test 3: A source with no record.
		Source: "slack", Err: away, WantResult: base,
	}, { // Test 4: A failure that stops the whole source.
		Source: "jira", Err: fmt.Errorf("wrapped: %w", &wholeSource{err: errors.New("token rejected")}),
		WantResult: rejected,
	}, { // Test 5: A server error.
		Source: "jira", Err: &Outage{Kind: KindOutage, text: "down"}, WantResult: down,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			store := NewStore(Dir(t.TempDir()), nil)
			if err := store.SaveInvocations(Invocations{"jira": {"a": base, "b": base}}); err != nil {
				t.Fatal(err)
			}
			if err := store.RecordIndexFailure(test.Source, worked.Add(time.Hour), test.Err, test.Offline); err != nil {
				t.Fatal(err)
			}
			got, err := store.LoadInvocations()
			if err != nil {
				t.Fatal(err)
			}
			test.WantResult.Error = got["jira"]["a"].Error
			if diff := cmp.Diff(Invocations{"jira": {"a": test.WantResult, "b": test.WantResult}}, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
	empty := NewStore(Dir(t.TempDir()), nil)
	if err := empty.RecordIndexFailure("jira", worked, away, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(empty.Dir().Refresh()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a miss with nothing recorded wrote a file: %v", err)
	}
}

// TestStopsSource verifies which failures would stop every run of a source, and
// which are only about what one run asked for.
func TestStopsSource(t *testing.T) {
	t.Parallel()
	status := func(code int) error { return fmt.Errorf("get: %w", &httputil.StatusError{Code: code}) }
	api := func(code string) error { return fmt.Errorf("slack users.list: %w: %s", slack.ErrAPI, code) }
	conn := func(err error) error {
		return httputil.GetJSON(context.Background(), testDoer{err: err}, 0, "https://jira.company.com/a", nil)
	}
	tests := []struct {
		Source     string
		In         error
		WantResult bool
		WantKind   FailureKind
	}{ // Test 0 to 5: What a status says about the source.
		{Source: "jira", In: status(http.StatusUnauthorized), WantResult: true},
		{Source: "jira", In: status(http.StatusForbidden)},
		{Source: "jira", In: status(http.StatusNotFound)},
		{Source: "jira", In: status(http.StatusBadRequest)},
		{Source: "jira", In: status(http.StatusBadGateway), WantResult: true, WantKind: KindOutage},
		{Source: "jira", In: status(http.StatusTooManyRequests), WantResult: true, WantKind: KindRateLimit},
		// Test 6 to 10: What Slack's own codes say.
		{Source: "slack", In: api("invalid_auth"), WantResult: true},
		{Source: "slack", In: api("token_revoked"), WantResult: true},
		{Source: "slack", In: api("missing_scope"), WantResult: true},
		{Source: "slack", In: api("channel_not_found")},
		{Source: "slack", In: slack.ErrRateLimited, WantResult: true, WantKind: KindRateLimit},
		// Test 11 to 16: A sign-in, a web page, two connections, a bad request, and a local file.
		{Source: "teams", In: fmt.Errorf("graph: %w: invalid_grant", graph.ErrSignIn), WantResult: true},
		{Source: "jira", In: &httputil.WebPageError{URL: "https://x.test/a"}, WantResult: true},
		{Source: "jira", In: conn(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), WantResult: true},
		{Source: "jira", In: conn(io.EOF), WantResult: true, WantKind: KindUnreachable},
		{Source: "jira", In: ErrBadArgs},
		{Source: "org-csv", In: os.ErrNotExist},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			spec, ok := SourceByName(test.Source)
			if !ok {
				t.Fatalf("no source %q", test.Source)
			}
			got := fmt.Errorf("index: %w", explainFetchError(spec, test.In))
			if kind, _ := kindOf(got); stopsSource(got) != test.WantResult || kind != test.WantKind {
				t.Errorf("stops = %t with kind %q, want %t with %q: %v",
					stopsSource(got), kind, test.WantResult, test.WantKind, got)
			}
		})
	}
}
