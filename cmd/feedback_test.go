package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFeedbackTakesTheNameShown checks that a vote on the name an answer shows
// moves that answer, and that a clear by the same name takes the vote back.
func TestFeedbackTakesTheNameShown(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	ask := []string{"ask", "retries", "--human"}
	runSteps(t, dir, []cmdStep{
		{Args: []string{"index", "--source", "org-csv", "--file", csv}},
		{Args: ask, WantOut: "Jane Roe"},
		{Args: []string{"feedback", "record", "retries", "--person", "Jane Roe", "--not-helpful"}},
		{Args: ask, WantOut: "moved by votes"},
		{Args: []string{"feedback", "clear", "--person", "jane roe"}, WantErrOut: "cleared 1 votes"},
	})
}

// TestFeedbackRefusesNobodyAndNamesakes checks that a vote naming nobody in the
// index, or two people, is refused with nothing written.
func TestFeedbackRefusesNobodyAndNamesakes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := filepath.Join(dir, "people.csv")
	rows := "name,email,topics\nKim Lee,kim@x.com,retries\nKim Lee,kim@y.org,kafka\n"
	if err := os.WriteFile(csv, []byte(rows), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Person string
		Want   string
	}{{ // Test 0: Nobody by that name.
		Person: "Jo Park", Want: "no person in the index matches",
	}, { // Test 1: Two people by that name, listed by id.
		Person: "Kim Lee", Want: "kim@y.org",
	}}
	for testNum, test := range tests {
		_, _, err := runCmd(t, "feedback", "record", "retries", "--helpful", "--person", test.Person, "--data-dir", dir)
		if !errors.Is(err, ErrBadArgs) || !strings.Contains(err.Error(), test.Want) {
			t.Errorf("test %d: err = %v, want a refusal that says %q", testNum, err, test.Want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "feedback.json")); err == nil {
		t.Error("a refused vote was written")
	}
}
