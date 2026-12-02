package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
)

// recallAt is when every recall test's own record was tied.
var recallAt = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Not modified, simplifies testing.

// pickedDemo saves the sample company with person picked by hand as the user's own record.
func pickedDemo(t *testing.T, person string) string {
	t.Helper()
	return tiedDemo(t, &engine.SelfRecord{Picked: &engine.SelfEntry{Person: person, At: recallAt}})
}

// recallPerson runs recall --json on dir and returns whose record the answer is for and how
// many conversations it holds.
func recallPerson(t *testing.T, dir string, args ...string) (string, int, error) {
	t.Helper()
	out, _, err := runCmd(t, append([]string{"recall", "--json", "--data-dir", dir}, args...)...)
	if err != nil {
		return "", 0, err
	}
	var ans struct {
		// Person is whose conversations recall read.
		Person string `json:"person"`
		// Episodes are the conversations it returned.
		Episodes []json.RawMessage `json:"episodes"`
	}
	if err := json.Unmarshal(out, &ans); err != nil {
		t.Fatalf("decode recall: %v\n%s", err, out)
	}
	return ans.Person, len(ans.Episodes), nil
}

// TestRecallAnswersOnlyForYourOwnRecord verifies recall answers for the record tied to the
// user, whatever the question, says how to tie one when none is, and has no flag to ask as
// anyone else.
func TestRecallAnswersOnlyForYourOwnRecord(t *testing.T) {
	t.Parallel()
	tied := pickedDemo(t, demoPerson)
	tiedBob := pickedDemo(t, "bob@example.com")
	untied := savedDemo(t)
	split := tiedDemo(t, &engine.SelfRecord{Sources: map[string]engine.SelfEntry{
		"github": {Person: demoPerson, At: recallAt},
		"jira":   {Person: "bob@example.com", At: recallAt},
	}})
	tests := []struct {
		Dir          string
		Args         []string
		Want         error
		WantErrText  string
		WantPerson   string
		WantEpisodes bool
	}{{ // Test 0: The tied record answers.
		Dir: tied, Args: []string{"payment webhook retries"},
		WantPerson: canonicalIn(t, tied, demoPerson), WantEpisodes: true,
	}, { // Test 1: The record decides, not the question.
		Dir: tiedBob, Args: []string{"payment webhook retries"},
		WantPerson: canonicalIn(t, tiedBob, "bob@example.com"),
	}, { // Test 2: Nothing tied says how.
		Dir: untied, Args: []string{"payment webhook retries"},
		Want: ErrNoIdentity, WantErrText: "no record is tied to you: index GitHub",
	}, { // Test 3: Conflicting sign-ins say which.
		Dir: split, Args: []string{"payment webhook retries"},
		Want: ErrNoIdentity, WantErrText: "name different people",
	}, { // Test 4: There is no flag to ask as someone else.
		Dir: tied, Args: []string{"payment webhook retries", "--me", "bob@example.com"},
		WantErrText: "unknown flag: --me",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			person, episodes, err := recallPerson(t, test.Dir, test.Args...)
			if test.WantErrText != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErrText) {
					t.Fatalf("err = %v, want it to say %q", err, test.WantErrText)
				}
				if test.Want != nil && !errors.Is(err, test.Want) {
					t.Errorf("err = %v, want %v", err, test.Want)
				}
				return
			}
			if err != nil {
				t.Fatalf("recall: %v", err)
			}
			if diff := cmp.Diff(test.WantPerson, person); diff != "" {
				t.Errorf("person mismatch (-want +got):\n%s", diff)
			}
			if test.WantEpisodes && episodes == 0 {
				t.Error("recall returned no conversations")
			}
		})
	}
}

// TestRecallIgnoresWhoToAskMe verifies the old environment variable no longer names whose
// conversations recall reads. It sets the environment, so it cannot run in parallel.
func TestRecallIgnoresWhoToAskMe(t *testing.T) {
	t.Setenv("WHOTOASK_ME", "bob@example.com")
	dir := pickedDemo(t, demoPerson)
	person, _, err := recallPerson(t, dir, "payment webhook retries")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if diff := cmp.Diff(canonicalIn(t, dir, demoPerson), person); diff != "" {
		t.Errorf("person mismatch (-want +got):\n%s", diff)
	}
}
