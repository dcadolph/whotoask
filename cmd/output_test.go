package cmd

import (
	"strings"
	"testing"
)

// TestJSONHumanContradiction verifies asking for JSON and human output in one
// run is an error instead of one flag silently winning.
func TestJSONHumanContradiction(t *testing.T) {
	t.Parallel()
	if _, _, err := runCmd(t, "--json", "--human", "version"); err == nil {
		t.Fatal("--json --human: want error, got nil")
	} else if !strings.Contains(err.Error(), "--human") {
		t.Errorf("error = %v, want it to name the contradiction", err)
	}
	if _, _, err := runCmd(t, "--pretty", "--human", "version"); err == nil {
		t.Fatal("--pretty --human: want error, got nil")
	}
	if _, _, err := runCmd(t, "--json", "version"); err != nil {
		t.Errorf("--json alone: %v", err)
	}
	if _, _, err := runCmd(t, "--human", "version"); err != nil {
		t.Errorf("--human alone: %v", err)
	}
}

// TestEmptyListsPrintAsLists checks that a command with nothing to list prints an empty
// JSON list, which a script can walk, and not null.
func TestEmptyListsPrintAsLists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	runSteps(t, dir, []cmdStep{
		{Args: []string{"index", "--source", "org-csv", "--file", csv}},
		{Args: []string{"fact", "list", "--json"}, WantOut: "[]"},
		{Args: []string{"identity", "--json"}, WantOut: `"people":[]`},
		{Args: []string{"identity", "nobody", "--json"}, WantOut: `"people":[]`},
		{Args: []string{"identity", "--unlinked", "--json"}, WantOut: `"owners":[]`},
	})
}
