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
// with its kind and host, that only tries nobody asked for are counted, and that
// another kind of failure or a success clears them.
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
	}
	steps := []struct {
		Site, Token string
		OnItsOwn    bool
		WantResult  outcome
	}{ // Step 0 to 5: Two tries on its own, one a person asked for, a rejected token, one more, then a success.
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 1}},
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 2}},
		{Site: down.URL, Token: "good", WantResult: outcome{KindUnreachable, host, false, 2}},
		{Site: good, Token: "wrong", OnItsOwn: true, WantResult: outcome{OnItsOwn: true}},
		{Site: down.URL, Token: "good", OnItsOwn: true, WantResult: outcome{KindUnreachable, host, true, 1}},
		{Site: good, Token: "good", OnItsOwn: true},
	}
	for stepNum, step := range steps {
		site, token, x.OnItsOwn = step.Site, step.Token, step.OnItsOwn
		clock = clock.Add(time.Hour)
		_, _ = x.Refresh(context.Background(), nil, clock)
		inv, err := store.LoadInvocations()
		if err != nil {
			t.Fatal(err)
		}
		run := inv["jira"]["project:KAFKA"]
		got := outcome{run.Kind, run.Host, run.OnItsOwn, run.Misses}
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
