package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/fakeapi"
	ihttputil "github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// hostAt is the clock the host log tests start from.
var hostAt = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Not modified, simplifies testing.

// jiraRun returns one run of jira at at that contacted hosts, none failed.
func jiraRun(at time.Time, hosts ...string) HostRun {
	run := HostRun{Source: "jira", At: at}
	for _, h := range hosts {
		run.Hosts = append(run.Hosts, HostContact{Host: h})
	}
	return run
}

// TestHostSetContacts verifies how the replies one run heard from each host decide whether
// the host failed.
func TestHostSetContacts(t *testing.T) {
	t.Parallel()
	const (
		ok      = ihttputil.Answered
		refused = ihttputil.Refused
		gone    = ihttputil.Unreached
		stopped = ihttputil.Stopped
	)
	tests := []struct {
		Replies      map[string][]ihttputil.Reply
		WantContacts []HostContact
	}{{  // Test 0: Nothing heard gives no contacts.
	}, { // Test 1: Answered is not failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {ok}},
		WantContacts: []HostContact{{Host: "a.test"}},
	}, { // Test 2: Refused only is failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {refused, refused}},
		WantContacts: []HostContact{{Host: "a.test", Failed: true}},
	}, { // Test 3: Unreached only is failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {gone}},
		WantContacts: []HostContact{{Host: "a.test", Failed: true}},
	}, { // Test 4: Stopped only is recorded and not failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {stopped}},
		WantContacts: []HostContact{{Host: "a.test"}},
	}, { // Test 5: Refused then answered is not failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {refused, ok}},
		WantContacts: []HostContact{{Host: "a.test"}},
	}, { // Test 6: Answered then refused is not failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {ok, refused}},
		WantContacts: []HostContact{{Host: "a.test"}},
	}, { // Test 7: Stopped then unreached is failed.
		Replies:      map[string][]ihttputil.Reply{"a.test": {stopped, gone}},
		WantContacts: []HostContact{{Host: "a.test", Failed: true}},
	}, { // Test 8: Two hosts come back ordered by name, each once however many requests it had.
		Replies: map[string][]ihttputil.Reply{
			"zeta.test": {ok, ok, ok}, "alpha.test": {refused, refused, gone, refused},
		},
		WantContacts: []HostContact{{Host: "alpha.test", Failed: true}, {Host: "zeta.test"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			set := &hostSet{}
			for host, replies := range test.Replies {
				for _, r := range replies {
					set.Contacted(host, r)
				}
			}
			if diff := cmp.Diff(test.WantContacts, set.contacts(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("contacts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHostSetConcurrent verifies one set heard from many goroutines at once keeps each host
// once. Run under -race it also proves the set takes its lock.
func TestHostSetConcurrent(t *testing.T) {
	t.Parallel()
	set := &hostSet{}
	hosts := []string{"a.test", "b.test", "c.test"}
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set.Contacted(hosts[i%len(hosts)], ihttputil.Answered)
		}()
	}
	wg.Wait()
	want := []HostContact{{Host: "a.test"}, {Host: "b.test"}, {Host: "c.test"}}
	if diff := cmp.Diff(want, set.contacts()); diff != "" {
		t.Errorf("contacts mismatch (-want +got):\n%s", diff)
	}
}

// TestHostLogRoundTrip verifies a host log loads back as it was written, plain or sealed, and
// that a sealed log read with no key fails as encrypted rather than as empty.
func TestHostLogRoundTrip(t *testing.T) {
	t.Parallel()
	key := testKeyCodec(t)
	tests := []struct {
		Codec     vault.Codec
		LoadCodec vault.Codec
		Missing   bool
		Want      error
	}{{  // Test 0: Plain in, plain out, equal.
	}, { // Test 1: Sealed under the test key loads back equal under it.
		Codec: key, LoadCodec: key,
	}, { // Test 2: Sealed loaded with no codec fails matching vault.ErrEncrypted.
		Codec: key, Want: vault.ErrEncrypted,
	}, { // Test 3: A missing file loads as an empty log with no error.
		Missing: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			written := &HostLog{Runs: []HostRun{
				jiraRun(hostAt, "acme.atlassian.net"),
				{Source: "github", At: hostAt, Hosts: []HostContact{{Host: "api.github.com", Failed: true}}},
			}}
			if !test.Missing {
				if err := writeHosts(dir.Hosts(), written, test.Codec); err != nil {
					t.Fatalf("writeHosts: %v", err)
				}
			}
			got, err := NewStore(dir, test.LoadCodec).LoadHosts()
			if !errors.Is(err, test.Want) {
				t.Fatalf("LoadHosts error = %v, want %v", err, test.Want)
			}
			if err != nil {
				return
			}
			want := written
			if test.Missing {
				want = &HostLog{}
			}
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("log mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRecordHostsKeepsNewestPerSource verifies the log keeps the newest MaxHostRuns runs of
// each source by the order they were written, and that a run with no host writes nothing.
func TestRecordHostsKeepsNewestPerSource(t *testing.T) {
	t.Parallel()
	chicago := time.FixedZone("CST", -6*60*60)
	// Jira runs 0 through 34 with a github run after jira 2 and after jira 20. The newest 30 of
	// jira are 5 through 34, and both github runs stay where they were written. The counts are
	// written out rather than read from MaxHostRuns, so a change to the bound fails here.
	var many, wantMany []HostRun
	for i := range 35 {
		run := jiraRun(hostAt.Add(time.Duration(i)*time.Minute), "acme.atlassian.net")
		many = append(many, run)
		if i >= 5 {
			wantMany = append(wantMany, run)
		}
		if i == 2 || i == 20 {
			gh := HostRun{Source: "github", At: run.At, Hosts: []HostContact{{Host: "api.github.com"}}}
			many = append(many, gh)
			wantMany = append(wantMany, gh)
		}
	}
	tests := []struct {
		Runs       []HostRun
		WantRuns   []HostRun
		WantNoFile bool
	}{{ // Test 0: One run is kept as written, with At turned to UTC to the second.
		Runs:     []HostRun{jiraRun(hostAt.In(chicago).Add(400*time.Millisecond), "acme.atlassian.net")},
		WantRuns: []HostRun{jiraRun(hostAt, "acme.atlassian.net")},
	}, { // Test 1: Runs past the cap keep the newest of jira and both of github, in written order.
		Runs: many, WantRuns: wantMany,
	}, { // Test 2: A run written with an earlier At than the one before it still counts as newest.
		Runs: append(append([]HostRun(nil), many...), jiraRun(hostAt.Add(-time.Hour), "late.test")),
		WantRuns: func() []HostRun {
			var out []HostRun
			for _, run := range wantMany {
				if run.Source == "jira" && run.At.Equal(hostAt.Add(5*time.Minute)) {
					continue
				}
				out = append(out, run)
			}
			return append(out, jiraRun(hostAt.Add(-time.Hour), "late.test"))
		}(),
	}, { // Test 3: A run with no hosts writes no file and no lock.
		Runs: []HostRun{{Source: "jira", At: hostAt}}, WantNoFile: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			st := NewStore(dir, nil)
			for _, run := range test.Runs {
				if err := st.RecordHosts(run); err != nil {
					t.Fatalf("RecordHosts: %v", err)
				}
			}
			for _, p := range []string{dir.Hosts(), dir.Hosts() + util.LockSuffix} {
				if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) != test.WantNoFile {
					t.Errorf("stat %s = %v, want missing %t", p, err, test.WantNoFile)
				}
			}
			got, err := st.LoadHosts()
			if err != nil {
				t.Fatalf("LoadHosts: %v", err)
			}
			if diff := cmp.Diff(test.WantRuns, got.Runs, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("runs mismatch (-want +got):\n%s", diff)
			}
			for _, run := range got.Runs {
				if run.At.Location() != time.UTC || run.At.Nanosecond() != 0 {
					t.Errorf("run at %v is not UTC to the second", run.At)
				}
			}
		})
	}
}

// TestRecordHostsConcurrent verifies two stores over one directory, as a command line run and
// the app would hold them, recording at once keep every run.
func TestRecordHostsConcurrent(t *testing.T) {
	t.Parallel()
	dir := Dir(t.TempDir())
	stores := []*Store{NewStore(dir, nil), NewStore(dir, nil)}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			source := "jira"
			if i%2 == 1 {
				source = "github"
			}
			run := HostRun{Source: source, At: hostAt, Hosts: []HostContact{{Host: source + ".test"}}}
			errs <- stores[i%2].RecordHosts(run)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("RecordHosts: %v", err)
		}
	}
	got, err := stores[0].LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	counts := map[string]int{}
	for _, run := range got.Runs {
		counts[run.Source]++
	}
	if diff := cmp.Diff(map[string]int{"jira": 8, "github": 8}, counts); diff != "" {
		t.Errorf("runs per source mismatch (-want +got):\n%s", diff)
	}
}

// TestHostLogContacted verifies the status view of the log: one entry per host and source,
// set by the newest run that contacted it, ordered by host then source.
func TestHostLogContacted(t *testing.T) {
	t.Parallel()
	later := hostAt.Add(time.Hour)
	tests := []struct {
		Runs          []HostRun
		WantContacted []ContactedHost
	}{{ // Test 0: An empty log gives a non-nil empty list.
		WantContacted: []ContactedHost{},
	}, { // Test 1: The newest run that contacted a host sets its LastAt and Failed.
		Runs: []HostRun{
			{Source: "jira", At: hostAt, Hosts: []HostContact{{Host: "a.test", Failed: true}}},
			jiraRun(later, "a.test"),
		},
		WantContacted: []ContactedHost{{Host: "a.test", Source: "jira", LastAt: later}},
	}, { // Test 2: One host under two sources is two entries.
		Runs: []HostRun{
			jiraRun(hostAt, "a.test"),
			{Source: "confluence", At: later, Hosts: []HostContact{{Host: "a.test", Failed: true}}},
		},
		WantContacted: []ContactedHost{
			{Host: "a.test", Source: "confluence", LastAt: later, Failed: true},
			{Host: "a.test", Source: "jira", LastAt: hostAt},
		},
	}, { // Test 3: Entries are ordered by host, then source.
		Runs: []HostRun{
			jiraRun(hostAt, "z.test", "b.test"),
			{Source: "github", At: hostAt, Hosts: []HostContact{{Host: "b.test"}}},
			jiraRun(hostAt, "a.test"),
		},
		WantContacted: []ContactedHost{
			{Host: "a.test", Source: "jira", LastAt: hostAt},
			{Host: "b.test", Source: "github", LastAt: hostAt},
			{Host: "b.test", Source: "jira", LastAt: hostAt},
			{Host: "z.test", Source: "jira", LastAt: hostAt},
		},
	}, { // Test 4: A host missing from the newest run keeps the time of the last run that had it.
		Runs: []HostRun{jiraRun(hostAt, "a.test", "b.test"), jiraRun(later, "a.test")},
		WantContacted: []ContactedHost{
			{Host: "a.test", Source: "jira", LastAt: later},
			{Host: "b.test", Source: "jira", LastAt: hostAt},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := (&HostLog{Runs: test.Runs}).Contacted()
			if got == nil {
				t.Fatal("Contacted returned nil")
			}
			if diff := cmp.Diff(test.WantContacted, got); diff != "" {
				t.Errorf("contacted mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// jiraIndexer returns an indexer over dir at the clock now that reads token as the Jira token.
func jiraIndexer(dir Dir, now time.Time, token string) *Indexer {
	return &Indexer{
		Dir: dir, Log: io.Discard, Policy: policy.Default(), Now: func() time.Time { return now },
		Creds: func(env string) string {
			if env == JiraTokenEnv {
				return token
			}
			return ""
		},
	}
}

// indexJira runs one Jira Server index at site through x, of project KAFKA unless extra
// names what to read.
func indexJira(ctx context.Context, x *Indexer, site string, extra ...string) error {
	args := append([]string{"--jira-server", "--jira-url=" + site}, extra...)
	if len(extra) == 0 {
		args = append(args, "--jira-project", "KAFKA")
	}
	parsed, _, err := parseIndexFlags("jira", args, "test flags", false)
	if err != nil {
		return err
	}
	return x.Index(ctx, parsed.Request)
}

// countingProxy serves a proxy to target that counts the requests it passes on.
func countingProxy(t *testing.T, target string) (string, *atomic.Int64) {
	t.Helper()
	to, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		r.URL.Scheme, r.URL.Host, r.Host = to.Scheme, to.Host, to.Host
		r.RequestURI = ""
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &n
}

// TestIndexRecordsHostOncePerRun verifies an index and a later refresh each record one run
// that names the host once, although each run sent it several requests.
func TestIndexRecordsHostOncePerRun(t *testing.T) {
	t.Parallel()
	site, requests := countingProxy(t, authJira(t))
	dir := Dir(t.TempDir())
	later := hostAt.Add(6 * time.Hour)
	x := jiraIndexer(dir, hostAt, "good")
	if err := indexJira(context.Background(), x, site); err != nil {
		t.Fatalf("Index: %v", err)
	}
	first := requests.Load()
	if err := NewStore(dir, nil).SaveInvocations(Invocations{"jira": {"project:KAFKA": {Flags: []string{
		"--jira-server=true", "--jira-url=" + site, "--jira-project", "KAFKA",
	}}}}); err != nil {
		t.Fatal(err)
	}
	x.Now = func() time.Time { return later }
	if _, err := x.Refresh(context.Background(), nil, later); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if first < 2 || requests.Load()-first < 2 {
		t.Fatalf("runs sent %d and %d requests, want several each", first, requests.Load()-first)
	}
	got, err := NewStore(dir, nil).LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	want := []HostRun{jiraRun(hostAt, "127.0.0.1"), jiraRun(later, "127.0.0.1")}
	if diff := cmp.Diff(want, got.Runs); diff != "" {
		t.Errorf("runs mismatch (-want +got):\n%s", diff)
	}
}

// TestIndexRecordsFailedHost verifies a run whose every request to a host was refused or went
// unanswered marks the host failed, and a run that got an answer does not.
func TestIndexRecordsFailedHost(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Site       func(t *testing.T) string
		Token      string
		Want       error
		WantErr    bool
		WantFailed bool
	}{{ // Test 0: The good token is not failed.
		Site: authJira, Token: "good",
	}, { // Test 1: A wrong token, so every request gets 401, is failed and fails as ErrAuth.
		Site: authJira, Token: "wrong", Want: ErrAuth, WantErr: true, WantFailed: true,
	}, { // Test 2: A server closed before the run, so nothing answers, is failed.
		Site: func(*testing.T) string {
			gone := httptest.NewServer(http.NotFoundHandler())
			gone.Close()
			return gone.URL
		},
		Token: "good", WantErr: true, WantFailed: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			err := indexJira(context.Background(), jiraIndexer(dir, hostAt, test.Token), test.Site(t))
			if (err != nil) != test.WantErr || (test.Want != nil && !errors.Is(err, test.Want)) {
				t.Fatalf("Index error = %v, want %v (any error %t)", err, test.Want, test.WantErr)
			}
			got, err := NewStore(dir, nil).LoadHosts()
			if err != nil {
				t.Fatalf("LoadHosts: %v", err)
			}
			want := []HostRun{{Source: "jira", At: hostAt, Hosts: []HostContact{
				{Host: "127.0.0.1", Failed: test.WantFailed},
			}}}
			if diff := cmp.Diff(want, got.Runs); diff != "" {
				t.Errorf("runs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHostLogHoldsNoPathQueryOrToken verifies the log holds the host and nothing else from the
// request: no token, project, query word, path, query string, or port.
func TestHostLogHoldsNoPathQueryOrToken(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{{
		Key: "KAFKA-1", Summary: "plantedword rebalance", AssigneeEmail: "amaki@apache.invalid",
		ProjectKey: "KAFKA", ProjectName: "Kafka", Updated: "2026-06-20T09:30:00.000+0000",
	}}}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	dir := Dir(t.TempDir())
	x := jiraIndexer(dir, hostAt, "tok-planted-123")
	if err := indexJira(context.Background(), x, srv.URL+"/",
		"--jira-jql=project = KAFKA AND text ~ plantedword"); err != nil {
		t.Fatalf("Index: %v", err)
	}
	raw, err := os.ReadFile(dir.Hosts())
	if err != nil {
		t.Fatalf("read host log: %v", err)
	}
	for _, planted := range []string{"tok-planted-123", "KAFKA", "plantedword", "jql", "/", "?", port} {
		if strings.Contains(string(raw), planted) {
			t.Errorf("host log holds %q: %s", planted, raw)
		}
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	allowed := map[string]bool{"runs": true, "source": true, "at": true, "hosts": true, "host": true, "failed": true}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, inner := range v {
				if !allowed[k] {
					t.Errorf("host log holds key %q", k)
				}
				walk(inner)
			}
		case []any:
			for _, inner := range v {
				walk(inner)
			}
		}
	}
	walk(doc)
	var got HostLog
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode log: %v", err)
	}
	if diff := cmp.Diff(HostLog{Runs: []HostRun{jiraRun(hostAt, "127.0.0.1")}}, got); diff != "" {
		t.Errorf("log mismatch (-want +got):\n%s", diff)
	}
}

// TestIndexCanceledRecordsHost verifies a run canceled while a host stalls records the host,
// not failed, since the cancel is not the host's fault.
func TestIndexCanceledRecordsHost(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(arrived) })
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-arrived
		cancel()
	}()
	dir := Dir(t.TempDir())
	if err := indexJira(ctx, jiraIndexer(dir, hostAt, "good"), srv.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("Index error = %v, want %v", err, context.Canceled)
	}
	got, err := NewStore(dir, nil).LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	if diff := cmp.Diff([]HostRun{jiraRun(hostAt, "127.0.0.1")}, got.Runs); diff != "" {
		t.Errorf("runs mismatch (-want +got):\n%s", diff)
	}
}

// TestConcurrentIndexRunsKeepBothRuns verifies two indexers on one directory running at once
// each land their own run in the log.
func TestConcurrentIndexRunsKeepBothRuns(t *testing.T) {
	t.Parallel()
	site := authJira(t)
	dir := Dir(t.TempDir())
	var wg sync.WaitGroup
	for _, s := range []string{site, strings.Replace(site, "127.0.0.1", "localhost", 1)} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = indexJira(context.Background(), jiraIndexer(dir, hostAt, "good"), s) //nolint:errcheck // Only the log counts here.
		}()
	}
	wg.Wait()
	got, err := NewStore(dir, nil).LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	var hosts []string
	for _, run := range got.Runs {
		for _, h := range run.Hosts {
			hosts = append(hosts, h.Host)
		}
	}
	want := []string{"127.0.0.1", "localhost"}
	if diff := cmp.Diff(want, hosts, cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
		t.Errorf("hosts mismatch (-want +got):\n%s", diff)
	}
	if len(got.Runs) != 2 {
		t.Errorf("log holds %d runs, want 2", len(got.Runs))
	}
}
