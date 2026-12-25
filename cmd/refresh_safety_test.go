package cmd

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Two days Jira issues were last updated on, the second after the first read.
const (
	firstRead  = "2026-06-20T09:30:00.000+0000"
	secondRead = "2026-06-22T09:30:00.000+0000"
)

// labeledIssue is one Jira issue labeled label and assigned to email.
func labeledIssue(key, email, label, updated string) fakeapi.JiraIssue {
	return fakeapi.JiraIssue{
		Key: key, Summary: label + " work", AssigneeEmail: email, ProjectKey: "K", ProjectName: "K",
		Labels: []string{label}, Updated: updated, ReporterEmail: "bob.marsh@x.com",
		Description: "long " + label + " text", StatusName: "Done", StatusCategory: "done", ResolutionDate: updated,
		CommentAuthorEmails: []string{"bob.marsh@x.com", email},
	}
}

// indexJiraAt returns the arguments that index project K of the Jira Server at
// site into dir.
func indexJiraAt(site, dir string, more ...string) []string {
	return append([]string{
		"index", "--source", "jira", "--jira-server", "--jira-url", site, "--jira-project", "K", "--data-dir", dir,
	}, more...)
}

// cmdOK runs one command, fails the test when it fails, and returns what it printed.
func cmdOK(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, err := runCmd(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, errOut)
	}
	return string(out) + string(errOut)
}

// writeInput writes content to name in a fresh directory and returns its path.
func writeInput(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// heldJira returns the records dir holds from Jira.
func heldJira(t *testing.T, dir string) []connector.Record {
	t.Helper()
	raw, err := os.ReadFile(engine.Dir(dir).Sources())
	if err != nil {
		t.Fatal(err)
	}
	var side struct {
		Sources map[string][]connector.Record `json:"sources"`
	}
	if err := json.Unmarshal(raw, &side); err != nil {
		t.Fatal(err)
	}
	return side.Sources["jira"]
}

// jiraTopicCount counts how often dir holds topic for amaki, who every issue of these
// tests that repeats is assigned to.
func jiraTopicCount(t *testing.T, dir, topic string) int {
	t.Helper()
	n := 0
	for _, rec := range heldJira(t, dir) {
		if !strings.Contains(rec.PersonID+rec.Email+rec.Name, "amaki") {
			continue
		}
		for _, top := range rec.Topics {
			if top == topic {
				n++
			}
		}
	}
	return n
}

// holdSearches returns a server that forwards to target and, once it is told to,
// holds every Jira search until n of them wait.
func holdSearches(t *testing.T, target string, n int) (site string, hold func()) {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	var mu sync.Mutex
	on, waiting, gate := false, 0, make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		held := on && strings.Contains(r.URL.Path, "/search")
		if held {
			if waiting++; waiting == n {
				close(gate)
			}
		}
		mu.Unlock()
		if held {
			select {
			case <-gate:
			case <-time.After(5 * time.Second):
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() { mu.Lock(); on = true; mu.Unlock() }
}

// TestReadOfNothingKeepsTheSource verifies a full merged read that finds nothing is
// refused, by an index and by a refresh, unless --allow-shrink says it is right.
func TestReadOfNothingKeepsTheSource(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{
		labeledIssue("K-1", "amaki@x.com", "billing", firstRead), labeledIssue("K-2", "brao@x.com", "kafka", firstRead),
	}}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	const header = "name,email,topics\n"
	a := writeInput(t, "a.csv", header+"Jane Roe,jane@x.com,billing\n")
	b := writeInput(t, "b.csv", header+"Bo Lee,bo@x.com,kafka\n")
	dir := t.TempDir()
	cmdOK(t, indexJiraAt(srv.URL, dir)...)
	cmdOK(t, "index", "--merge", "--file", a, "--data-dir", dir)
	cmdOK(t, "index", "--merge", "--file", b, "--data-dir", dir)
	people, jira := heldNames(t, dir, "org-csv"), heldNames(t, dir, "jira")

	fake.Issues = nil
	if err := os.WriteFile(a, []byte(header), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		indexJiraAt(srv.URL, dir, "--merge", "--full"),
		{"index", "--merge", "--file", a, "--data-dir", dir},
	} {
		_, _, err := runCmd(t, args...)
		if !errors.Is(err, ErrNoRecords) {
			t.Errorf("%v = %v, want %v", args, err, ErrNoRecords)
		} else if said := ErrorText(err); !strings.Contains(said, "--allow-shrink") {
			t.Errorf("%v said %q, want it to name --allow-shrink", args, said)
		}
	}
	if _, errOut, err := runCmd(t, "refresh", "--data-dir", dir); err == nil {
		t.Errorf("a refresh over an empty file reported success:\n%s", errOut)
	}
	if diff := cmp.Diff(people, heldNames(t, dir, "org-csv")); diff != "" {
		t.Errorf("people held from both files (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(jira, heldNames(t, dir, "jira")); diff != "" || len(jira) == 0 {
		t.Errorf("people held from Jira (-want +got):\n%s", diff)
	}
	cmdOK(t, "index", "--merge", "--allow-shrink", "--file", a, "--data-dir", dir)
	if diff := cmp.Diff([]string{"Bo Lee"}, heldNames(t, dir, "org-csv")); diff != "" {
		t.Errorf("people held once the empty file is accepted (-want +got):\n%s", diff)
	}
}

// TestOverlappingRefreshesCountOnce verifies two refreshes that read the same new
// issue at the same time put it in the index once.
func TestOverlappingRefreshesCountOnce(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{
		labeledIssue("K-1", "amaki@x.com", "kafka", firstRead),
	}}
	jira := fake.Server()
	t.Cleanup(jira.Close)
	site, hold := holdSearches(t, jira.URL, 2)
	dir := t.TempDir()
	cmdOK(t, indexJiraAt(site, dir)...)
	want := jiraTopicCount(t, dir, "kafka")
	fake.Issues = append(fake.Issues, labeledIssue("K-2", "amaki@x.com", "billing", secondRead))
	hold()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, errOut, err := runCmd(t, "refresh", "--data-dir", dir); err != nil {
				t.Errorf("refresh: %v\n%s", err, errOut)
			}
		})
	}
	wg.Wait()
	if got := jiraTopicCount(t, dir, "billing"); want == 0 || got != want {
		t.Errorf("one billing issue is counted %d times, want %d as for one kafka issue", got, want)
	}
}

// TestFailedRunCountsOnce verifies a run that fails part way never has its work
// counted again by the runs after it.
func TestFailedRunCountsOnce(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (site, dir string, want int) {
		t.Helper()
		fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{
			labeledIssue("K-1", "amaki@x.com", "kafka", firstRead),
		}}
		srv := fake.Server()
		t.Cleanup(srv.Close)
		dir = t.TempDir()
		cmdOK(t, indexJiraAt(srv.URL, dir, "--episodes")...)
		if want = jiraTopicCount(t, dir, "kafka"); want == 0 {
			t.Fatal("the first read holds nothing to compare with")
		}
		fake.Issues = append(fake.Issues, labeledIssue("K-2", "amaki@x.com", "billing", secondRead))
		return srv.URL, dir, want
	}

	t.Run("conversations damaged", func(t *testing.T) {
		t.Parallel()
		_, dir, want := setup(t)
		eps := engine.Dir(dir).Episodes()
		good, err := os.ReadFile(eps)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(eps, good[:20], 0o600); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, _, err := runCmd(t, "refresh", "--data-dir", dir); err == nil {
				t.Fatal("a refresh over damaged conversations worked")
			}
		}
		if err := os.WriteFile(eps, good, 0o600); err != nil {
			t.Fatal(err)
		}
		cmdOK(t, "refresh", "--data-dir", dir)
		if got := jiraTopicCount(t, dir, "billing"); got != want {
			t.Errorf("one billing issue is counted %d times, want %d", got, want)
		}
	})

	t.Run("changes file in a folder that is not there", func(t *testing.T) {
		t.Parallel()
		site, dir, want := setup(t)
		missing := filepath.Join(t.TempDir(), "no", "changes.json")
		if err := os.WriteFile(filepath.Dir(missing), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		args := indexJiraAt(site, dir, "--episodes", "--merge")
		if _, _, err := runCmd(t, append(args, "--changes-file", missing)...); err == nil {
			t.Fatal("a changes file that cannot be written was no error")
		}
		cmdOK(t, append(args, "--changes-file", filepath.Join(t.TempDir(), "changes.json"))...)
		if got := jiraTopicCount(t, dir, "billing"); got != want {
			t.Errorf("one billing issue is counted %d times, want %d", got, want)
		}
	})
}

// TestWipeDuringRefreshStaysWiped verifies a refresh that was reading when the data
// was wiped writes nothing back, for the source it was on or the ones after it.
func TestWipeDuringRefreshStaysWiped(t *testing.T) {
	t.Parallel()
	for _, full := range []bool{false, true} {
		fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{
			labeledIssue("K-1", "amaki@x.com", "kafka", firstRead),
		}}
		jira := fake.Server()
		t.Cleanup(jira.Close)
		site, hold := holdSearches(t, jira.URL, 2)
		dir := filepath.Join(t.TempDir(), "data")
		cmdOK(t, indexJiraAt(site, dir)...)
		cmdOK(t, "index", "--merge", "--source", "matters", "--data-dir", dir, "--file",
			writeInput(t, "m.csv", "name,email,matter,hours\nJane Roe,jane@x.com,Billing dispute,4\n"))
		if full {
			// With no positions the refresh reads everything again.
			if err := os.Remove(engine.Dir(dir).State()); err != nil {
				t.Fatal(err)
			}
		}
		hold()
		done := make(chan error, 1)
		go func() {
			_, _, err := runCmd(t, "refresh", "--data-dir", dir)
			done <- err
		}()
		time.Sleep(200 * time.Millisecond)
		cmdOK(t, "wipe", "--yes", "--data-dir", dir)
		if res, err := http.Get(site + "/search"); err == nil {
			_ = res.Body.Close()
		}
		if err := <-done; !errors.Is(err, engine.ErrCleared) {
			t.Errorf("full %v: refresh = %v, want %v", full, err, engine.ErrCleared)
		}
		if left, err := os.ReadDir(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("full %v: after the wipe the directory holds %v, %v", full, left, err)
		}
	}
}

// TestIndexRebuildsADamagedIndex verifies the advice given for an index that does not
// parse, or that another version wrote, works, and that an index sealed under a key
// this run does not have is still left alone.
func TestIndexRebuildsADamagedIndex(t *testing.T) {
	csv := writeInput(t, "p.csv", "name,email,topics\nJane Roe,jane@x.com,billing\n")
	for name, content := range map[string]string{"damaged": `{"schema":1,"gra`, "other layout": `{"schema":999}`, "empty": ""} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cmdOK(t, "index", "--file", csv, "--data-dir", dir)
			if err := os.WriteFile(engine.Dir(dir).Index(), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := runCmd(t, "index", "--merge", "--file", csv, "--data-dir", dir); err == nil {
				t.Error("a merge over an index that cannot be read worked")
			}
			cmdOK(t, "index", "--file", csv, "--data-dir", dir)
			if diff := cmp.Diff([]string{"Jane Roe"}, heldNames(t, dir, "org-csv")); diff != "" {
				t.Errorf("held after the rebuild (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("sealed", func(t *testing.T) {
		dir := t.TempDir()
		seal := func() {
			t.Helper()
			key, err := keyring.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv(keyring.EnvKey, key)
		}
		seal()
		cmdOK(t, "index", "--file", csv, "--data-dir", dir)
		before, err := os.ReadFile(engine.Dir(dir).Index())
		if err != nil {
			t.Fatal(err)
		}
		seal()
		if _, _, err := runCmd(t, "index", "--file", csv, "--data-dir", dir); !errors.Is(err, vault.ErrCorrupt) {
			t.Errorf("index with another key = %v, want %v", err, vault.ErrCorrupt)
		}
		if after, err := os.ReadFile(engine.Dir(dir).Index()); err != nil || !cmp.Equal(before, after) {
			t.Errorf("an index this key does not open was rewritten: %v", err)
		}
	})
}

// TestLaterJoinForgetsEverywhere verifies a person a later index ties to somebody who
// was forgotten leaves every file, and that no change history names them leaving.
func TestLaterJoinForgetsEverywhere(t *testing.T) {
	fake := &fakeapi.Jira{Issues: []fakeapi.JiraIssue{
		labeledIssue("K-1", "jr77@x.com", "billing", firstRead), labeledIssue("K-2", "amaki@x.com", "kafka", firstRead),
	}}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	t.Setenv("WHOTOASK_JIRA_EMAIL", "me@x.com")
	t.Setenv("WHOTOASK_JIRA_TOKEN", "t")
	org := writeInput(t, "org.csv", "name,email,topics\nJane Roe,jane.roe@x.com,billing\nBob Marsh,bob.marsh@x.com,kafka\n")
	aliases := writeInput(t, "aliases.json", `{"jane.roe@x.com":["jr77@x.com"]}`)
	dir := t.TempDir()
	cmdOK(t, "index", "--file", org, "--data-dir", dir)
	cmdOK(t, "index", "--merge", "--episodes", "--source", "jira", "--jira-url", srv.URL, "--jira-project", "K", "--data-dir", dir)
	cmdOK(t, "fact", "record", "person:jr77@x.com", "answers_questions_about", "service:billing", "--data-dir", dir)
	cmdOK(t, "feedback", "record", "billing retries", "--person", "jr77@x.com", "--helpful", "--data-dir", dir)
	cmdOK(t, "me", "pick", "jr77@x.com", "--data-dir", dir)
	cmdOK(t, "forget", "jane.roe@x.com", "--yes", "--data-dir", dir)
	naming := func() (files []string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "jr77") {
				files = append(files, e.Name())
			}
		}
		return files
	}
	if len(naming()) < 5 {
		t.Fatalf("only %v name the person before the join, too few to prove anything", naming())
	}
	said := cmdOK(t, "index", "--merge", "--file", org, "--aliases", aliases, "--data-dir", dir)
	if left := naming(); len(left) > 0 {
		t.Errorf("%v still name the person after:\n%s", left, said)
	}
	if strings.Contains(said, "jr77") {
		t.Errorf("the run names the person:\n%s", said)
	}
}
