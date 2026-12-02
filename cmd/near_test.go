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

// tiedDemo saves the sample company and ties rec to it as the user's own record,
// returning the data directory.
func tiedDemo(t *testing.T, rec *engine.SelfRecord) string {
	t.Helper()
	dir := savedDemo(t)
	if err := engine.NewStore(engine.Dir(dir), nil).SaveSelf(rec); err != nil {
		t.Fatalf("save own record: %v", err)
	}
	return dir
}

// oldNear returns, as decoded JSON, what near printed for id before it took no
// name: the person and the people nearest them, up to limit.
func oldNear(t *testing.T, dir, id string, limit int) any {
	t.Helper()
	ix, err := engine.NewStore(engine.Dir(dir), nil).LoadIndex()
	if err != nil {
		t.Fatalf("load index: %v", err)
	}
	p := ix.FindPerson(id)
	if p == nil {
		t.Fatalf("no person %s in the index", id)
	}
	raw, err := json.Marshal(map[string]any{
		"person": map[string]string{"id": string(p.ID), "name": p.Name, "email": p.Email},
		"near":   ix.Near(p.ID, limit),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// TestNearReadsOnlyYourOwnRecord verifies near answers for the record tied to
// the user exactly as near ID once did, refuses any name, and says how a record
// gets tied when none is.
func TestNearReadsOnlyYourOwnRecord(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	tied := tiedDemo(t, &engine.SelfRecord{Picked: &engine.SelfEntry{Person: demoPerson, At: at}})
	split := tiedDemo(t, &engine.SelfRecord{Sources: map[string]engine.SelfEntry{
		"github": {Person: demoPerson, At: at},
		"jira":   {Person: "bob@example.com", At: at},
	}})
	untied := savedDemo(t)
	tests := []struct {
		Dir         string
		Args        []string
		Want        error
		WantErrText string
		WantLimit   int
	}{{ // Test 0: The tied record, as near ID answered for it.
		Dir: tied, Args: []string{"near", "--json"}, WantLimit: 10,
	}, { // Test 1: The limit still applies.
		Dir: tied, Args: []string{"near", "--limit", "3", "--json"}, WantLimit: 3,
	}, { // Test 2: Anyone else is refused, naming My record.
		Dir: tied, Args: []string{"near", "bob@example.com"}, Want: ErrBadArgs, WantErrText: "My record",
	}, { // Test 3: Naming yourself is refused too, since near takes no name.
		Dir: tied, Args: []string{"near", demoPerson}, Want: ErrBadArgs, WantErrText: "takes no name",
	}, { // Test 4: No tie says how one gets tied.
		Dir: untied, Args: []string{"near"}, Want: ErrNoIdentity,
		WantErrText: "no record is tied to you: index GitHub, Jira, or Confluence",
	}, { // Test 5: Sign-ins naming two people tie nothing and say which.
		Dir: split, Args: []string{"near"}, Want: ErrNoIdentity,
		WantErrText: "your sign-ins to github and jira name different people",
	}, { // Test 6: The conflict no longer points at a pick.
		Dir: split, Args: []string{"near"}, Want: ErrNoIdentity,
		WantErrText: "index each of them with your own sign-in",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			out, _, err := runCmd(t, append(test.Args, "--data-dir", test.Dir)...)
			if test.Want != nil {
				if !errors.Is(err, test.Want) {
					t.Fatalf("err = %v, want %v", err, test.Want)
				}
				if msg := err.Error(); !strings.Contains(msg, test.WantErrText) || strings.Contains(msg, "\n") {
					t.Errorf("err = %q, want one line saying %q", msg, test.WantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("near: %v", err)
			}
			var got any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("decode: %v\n%s", err, out)
			}
			if diff := cmp.Diff(oldNear(t, test.Dir, demoPerson, test.WantLimit), got); diff != "" {
				t.Errorf("near mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
