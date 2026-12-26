package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/fakeapi"
)

// runOK runs one command and fails the test when the command fails. It returns
// what the command wrote to stderr.
func runOK(t *testing.T, args ...string) string {
	t.Helper()
	_, errOut, err := runCmd(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, errOut)
	}
	return string(errOut)
}

// tempFile writes content to a file called name in a directory of its own and
// returns its path.
func tempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// filesHolding returns the names of the files in dir that hold needle, in any
// case.
func filesHolding(t *testing.T, dir, needle string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(needle)) {
			out = append(out, e.Name())
		}
	}
	return out
}

// startJiraWith serves a Jira Cloud site holding one billing issue assigned to
// email, with a comment by them and one by bob.marsh@x.com, and returns its
// address.
func startJiraWith(t *testing.T, email string) string {
	t.Helper()
	const at = "2026-06-20T09:30:00.000+0000"
	fake := &fakeapi.Jira{Issues: []fakeapi.JiraIssue{{
		Key: "K-1", Summary: "billing work", Description: "long billing text",
		ProjectKey: "K", ProjectName: "K", Labels: []string{"billing"}, Updated: at,
		AssigneeEmail: email, ReporterEmail: "bob.marsh@x.com",
		CommentAuthorEmails: []string{"bob.marsh@x.com", email},
		StatusName:          "Done", StatusCategory: "done", ResolutionDate: at,
	}}}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	t.Setenv("WHOTOASK_JIRA_EMAIL", "me@x.com")
	t.Setenv("WHOTOASK_JIRA_TOKEN", "t")
	return srv.URL
}

// TestForgetReachesAnEarlierAddress verifies a purge removes what every store
// kept under an address that a later source joined to another one.
func TestForgetReachesAnEarlierAddress(t *testing.T) {
	jira := startJiraWith(t, "janeroe@x.com")
	org := tempFile(t, "org.csv", "name,email,topics\nJane Roe,jane.roe@x.com,billing\n")
	aliases := tempFile(t, "aliases.json", `{"jane.roe@x.com":["janeroe@x.com"]}`)
	dir := t.TempDir()
	runOK(t, "index", "--data-dir", dir, "--episodes", "--source", "jira", "--jira-url", jira, "--jira-project", "K")
	runOK(t, "fact", "record", "--data-dir", dir, "person:janeroe@x.com", "answers_questions_about", "service:billing")
	runOK(t, "feedback", "record", "--data-dir", dir, "billing retries", "--person", "janeroe@x.com", "--helpful")
	runOK(t, "me", "pick", "--data-dir", dir, "janeroe@x.com")
	runOK(t, "index", "--data-dir", dir, "--merge", "--file", org, "--aliases", aliases)
	held := filesHolding(t, dir, "janeroe@x.com")
	for _, name := range []string{"episodes.json", "facts.json", "feedback.json", "self.json"} {
		if !slices.Contains(held, name) {
			t.Fatalf("%s does not hold the earlier address before the purge, so the test proves nothing", name)
		}
	}

	said := runOK(t, "forget", "--data-dir", dir, "--yes", "jane.roe@x.com")
	if left := filesHolding(t, dir, "janeroe@x.com"); len(left) > 0 {
		t.Errorf("the earlier address is still in %v after:\n%s", left, said)
	}
}

// TestForgetClearsNamesOnRecord verifies a purge takes a person out of the change
// log under the bare handle they joined it by, and off the reports whose manager
// column gives their full name, and that the next index of the same file does not
// bring that name back.
func TestForgetClearsNamesOnRecord(t *testing.T) {
	t.Parallel()
	bob := tempFile(t, "bob.csv", "name,email,topics\nBob Marsh,bob.marsh@x.com,kafka\n")
	owners := tempFile(t, "CODEOWNERS", "/billing/ @jane-roe\n")
	org := tempFile(t, "org.csv", "name,email,reports to,topics\n"+
		"Jane Roe,jane.roe@x.com,,billing\nBob Marsh,bob.marsh@x.com,Jane Roe,kafka\n")
	dir := t.TempDir()
	runOK(t, "index", "--data-dir", dir, "--file", bob)
	runOK(t, "index", "--data-dir", dir, "--merge", "--source", "codeowners", "--file", owners)
	runOK(t, "index", "--data-dir", dir, "--merge", "--file", org)
	if len(filesHolding(t, dir, "@jane-roe")) == 0 {
		t.Fatal("no file holds the handle before the purge, so the test proves nothing")
	}

	runOK(t, "forget", "--data-dir", dir, "--yes", "jane.roe@x.com")
	for _, trace := range []string{"jane-roe", "Jane Roe"} {
		if left := filesHolding(t, dir, trace); len(left) > 0 {
			t.Errorf("%q is still in %v after the purge", trace, left)
		}
	}
	runOK(t, "index", "--data-dir", dir, "--merge", "--file", org)
	if left := filesHolding(t, dir, "Jane Roe"); len(left) > 0 {
		t.Errorf("the next index wrote Jane Roe back into %v", left)
	}
}

// TestForgetRemovesLeftoverTemporaryFiles verifies a purge deletes the copy of a
// store that a killed write left beside it, and nothing else in the directory.
func TestForgetRemovesLeftoverTemporaryFiles(t *testing.T) {
	t.Parallel()
	org := tempFile(t, "org.csv", "name,email,topics\nJane Roe,jane.roe@x.com,billing\nBob Marsh,bob.marsh@x.com,kafka\n")
	dir := t.TempDir()
	runOK(t, "index", "--data-dir", dir, "--file", org)
	for _, name := range []string{"index.json.tmp-123", "feedback.json.tmp-7", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("jane.roe@x.com"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	runOK(t, "forget", "--data-dir", dir, "--yes", "jane.roe@x.com")
	want := []string{"notes.txt"}
	if diff := cmp.Diff(want, filesHolding(t, dir, "jane.roe@x.com"), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("files naming the person mismatch (-want +got):\n%s", diff)
	}
}
