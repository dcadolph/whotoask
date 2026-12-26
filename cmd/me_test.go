package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/model"
)

// canonicalIn returns the canonical id the index saved in dir holds for id.
func canonicalIn(t *testing.T, dir, id string) string {
	t.Helper()
	ix, err := engine.NewStore(engine.Dir(dir), nil).LoadIndex()
	if err != nil {
		t.Fatalf("load index: %v", err)
	}
	return string(ix.Canonical(model.ID(id)))
}

// TestMeShowsAndPicksYourOwnRecord verifies me shows the record tied to the user and how,
// says how to tie one when none is, and that a pick is taken once and only while no sign-in
// names anyone.
func TestMeShowsAndPicksYourOwnRecord(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	picked := func(t *testing.T) string {
		t.Helper()
		return tiedDemo(t, &engine.SelfRecord{Picked: &engine.SelfEntry{Person: demoPerson, At: at}})
	}
	signedIn := func(t *testing.T) string {
		t.Helper()
		return tiedDemo(t, &engine.SelfRecord{Sources: map[string]engine.SelfEntry{
			"github": {Person: demoPerson, At: at},
		}})
	}
	tests := []struct {
		Dir        func(t *testing.T) string
		Args       []string
		Want       error
		WantPerson string
		WantVia    []string
		// ThenRecall runs recall on the same directory, which must answer for WantPerson.
		ThenRecall bool
	}{{ // Test 0: Nothing tied says how.
		Dir: savedDemo, Args: []string{"me"}, Want: ErrNoIdentity,
	}, { // Test 1: A sign-in shows as its source.
		Dir: signedIn, Args: []string{"me", "--json"}, WantPerson: demoPerson, WantVia: []string{"github"},
	}, { // Test 2: A first pick ties the record.
		Dir: savedDemo, Args: []string{"me", "pick", demoPerson, "--json"},
		WantPerson: demoPerson, WantVia: []string{engine.SelfPicked}, ThenRecall: true,
	}, { // Test 3: A second pick is refused.
		Dir: picked, Args: []string{"me", "pick", "bob@example.com"}, Want: engine.ErrSelfPicked,
	}, { // Test 4: A pick under a sign-in is refused.
		Dir: signedIn, Args: []string{"me", "pick", "bob@example.com"}, Want: engine.ErrSelfTied,
	}, { // Test 5: A pick of nobody is refused.
		Dir: savedDemo, Args: []string{"me", "pick", "nobody@nowhere.test"}, Want: ErrBadArgs,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := test.Dir(t)
			out, _, err := runCmd(t, append(test.Args, "--data-dir", dir)...)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if test.Want != nil {
				return
			}
			var got meView
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("decode: %v\n%s", err, out)
			}
			want := meView{Person: canonicalIn(t, dir, test.WantPerson), Name: got.Name, Via: test.WantVia}
			if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("me mismatch (-want +got):\n%s", diff)
			}
			if got.Name == "" {
				t.Errorf("me named no one: %s", out)
			}
			if !test.ThenRecall {
				return
			}
			out, _, err = runCmd(t, "recall", "payment webhook retries", "--json", "--data-dir", dir)
			if err != nil {
				t.Fatalf("recall after the pick: %v", err)
			}
			var ans struct {
				// Person is whose conversations recall read.
				Person string `json:"person"`
			}
			if err := json.Unmarshal(out, &ans); err != nil {
				t.Fatalf("decode recall: %v\n%s", err, out)
			}
			if diff := cmp.Diff(want.Person, ans.Person); diff != "" {
				t.Errorf("recall person mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSecondPickNamesTheWayBack checks that a refused second pick names the command that
// takes the first one back.
func TestSecondPickNamesTheWayBack(t *testing.T) {
	t.Parallel()
	dir := savedDemo(t)
	runSteps(t, dir, []cmdStep{{Args: []string{"me", "pick", demoPerson}}})
	_, _, err := runCmd(t, "me", "pick", "bob@example.com", "--data-dir", dir)
	if !errors.Is(err, engine.ErrSelfPicked) || !strings.Contains(err.Error(), "whotoask wipe") {
		t.Errorf("err = %v, want it to name whotoask wipe", err)
	}
}
