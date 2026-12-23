package cmd

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestDirectoryLists verifies the directory command prints what is indexed,
// narrows to a section, and rejects an unknown one. It also closes the loop on
// the ask hint that points a confused user here.
func TestDirectoryLists(t *testing.T) {
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatalf("index: %v", err)
	}

	stdout, _, err := runCmd(t, "directory", "--data-dir", dir)
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if !strings.Contains(string(stdout), `"people"`) {
		t.Errorf("directory output = %s, want a people section", stdout)
	}

	stdout, _, err = runCmd(t, "directory", "--data-dir", dir, "topics")
	if err != nil {
		t.Fatalf("directory topics: %v", err)
	}
	// Only the topics section, so the channels section key is absent (the topic
	// rows carry a people count of their own, which is not the people section).
	if !strings.Contains(string(stdout), `"topics"`) || strings.Contains(string(stdout), `"channels"`) {
		t.Errorf("directory topics = %s, want only the topics section", stdout)
	}

	if _, _, err := runCmd(t, "directory", "--data-dir", dir, "nope"); err == nil {
		t.Error("an unknown directory section did not error")
	}
}

// TestDirectoryPeopleRowKeys verifies every people row the directory command
// prints, alone or with the other sections, holds exactly who the person is and
// where they sit, and nothing about what they are on record for, while the
// topics section still lists the subjects. The one person in the sample holds
// both subjects alone, and that stays off the row.
func TestDirectoryPeopleRowKeys(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatalf("index: %v", err)
	}
	tests := []struct {
		Args       []string
		WantPeople int
		WantTopics int
	}{{ // Test 0: The whole directory.
		Args: []string{"directory", "--json"}, WantPeople: 1, WantTopics: 2,
	}, { // Test 1: The people section alone.
		Args: []string{"directory", "people", "--json"}, WantPeople: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			out, _, err := runCmd(t, append(test.Args, "--data-dir", dir)...)
			if err != nil {
				t.Fatalf("%v: %v", test.Args, err)
			}
			var got struct {
				People []map[string]any `json:"people"`
				Topics []map[string]any `json:"topics"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("decode: %v\n%s", err, out)
			}
			if diff := cmp.Diff(test.WantPeople, len(got.People)); diff != "" {
				t.Errorf("people mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantTopics, len(got.Topics)); diff != "" {
				t.Errorf("topics mismatch (-want +got):\n%s", diff)
			}
			want := []string{"email", "id", "name", "team", "title"}
			for _, row := range got.People {
				if diff := cmp.Diff(want, slices.Sorted(maps.Keys(row))); diff != "" {
					t.Errorf("people row keys mismatch (-want +got):\n%s", diff)
				}
			}
		})
	}
}

// TestDirectoryTeamRowKeys verifies the team rows the directory command prints
// name the team and its size and nothing about what it works on, since a team
// is a list of people and never an area. The sample's one person carries two
// subjects, and neither reaches the Billing row.
func TestDirectoryTeamRowKeys(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatalf("index: %v", err)
	}
	out, _, err := runCmd(t, "directory", "teams", "--json", "--data-dir", dir)
	if err != nil {
		t.Fatalf("directory teams: %v", err)
	}
	var got struct {
		Teams []map[string]any `json:"teams"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(got.Teams) != 1 || got.Teams[0]["name"] != "Billing" {
		t.Fatalf("teams = %v, want the one Billing row", got.Teams)
	}
	want := []string{"name", "people"}
	if diff := cmp.Diff(want, slices.Sorted(maps.Keys(got.Teams[0]))); diff != "" {
		t.Errorf("team row keys mismatch (-want +got):\n%s", diff)
	}
}

// TestStatusReportsFreshnessAndCounts verifies status prints the counts, the
// per-source sizes, and a build time, so a user can tell what is indexed and how
// stale it is without re-indexing.
func TestStatusReportsFreshnessAndCounts(t *testing.T) {
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatalf("index: %v", err)
	}

	stdout, _, err := runCmd(t, "status", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, want := range []string{`"people"`, `"sources"`, `"org-csv"`, `"built_at"`, `"read_at"`} {
		if !strings.Contains(string(stdout), want) {
			t.Errorf("status output missing %s: %s", want, stdout)
		}
	}
}

// TestStatusCountsSubjectsApartFromMinedWords verifies the two are reported
// separately rather than summed into one "topics" figure.
//
// They are not the same thing and differ by orders of magnitude. A subject is
// something a source stated: a label, a component, a directory. A word is mined
// from prose so a question asked in somebody's own vocabulary still matches. On
// a real issue tracker the mined words outnumber the stated subjects four
// hundred to one, and a single total made the index look like it understood four
// hundred times more than it did.
func TestStatusCountsSubjectsApartFromMinedWords(t *testing.T) {
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv); err != nil {
		t.Fatalf("index: %v", err)
	}
	stdout, _, err := runCmd(t, "status", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got["subjects"]; !ok {
		t.Error(`status has no "subjects" count`)
	}
	if _, ok := got["words"]; !ok {
		t.Error(`status has no "words" count`)
	}
	if _, ok := got["topics"]; ok {
		t.Error(`status still reports a combined "topics" count, which conflates the two`)
	}
}
