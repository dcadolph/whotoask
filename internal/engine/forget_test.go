package engine

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestForgetVotes checks that a purge clears the votes cast on every purged
// identity and leaves every other vote, never lets a blank identity act as a
// filter that matches everything, and never creates a feedback file.
func TestForgetVotes(t *testing.T) {
	t.Parallel()
	seeded := []feedback.Entry{
		{Query: "billing", Person: "bob@corp.com", Vote: feedback.Helpful},
		{Query: "billing", Person: "SLACK:U2", Vote: feedback.NotHelpful},
		{Query: "billing", Person: "zed@corp.com", Vote: feedback.Helpful},
		{Query: "billing", Channel: "payments", Vote: feedback.Helpful},
	}
	everyone := []string{"bob@corp.com", "SLACK:U2", "zed@corp.com", "#payments"}
	tests := []struct {
		PurgeIDs  []model.ID
		WantKept  []string
		WantCount int
		Seed      bool
		WantFile  bool
	}{{ // Test 0: Votes on every purged identity go, matched regardless of case.
		Seed: true, PurgeIDs: []model.ID{"bob@corp.com", "slack:u2"},
		WantCount: 2, WantKept: []string{"zed@corp.com", "#payments"}, WantFile: true,
	}, { // Test 1: A blank identity never clears the votes on anybody else.
		Seed: true, PurgeIDs: []model.ID{"", "  "},
		WantCount: 0, WantKept: everyone, WantFile: true,
	}, { // Test 2: An identity nobody voted on removes nothing.
		Seed: true, PurgeIDs: []model.ID{"amy@corp.com"},
		WantCount: 0, WantKept: everyone, WantFile: true,
	}, { // Test 3: With no feedback file, none is created.
		Seed: false, PurgeIDs: []model.ID{"bob@corp.com"},
		WantCount: 0, WantKept: nil, WantFile: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			st := NewStore(Dir(t.TempDir()), nil)
			if test.Seed {
				store, err := st.LoadFeedback()
				if err != nil {
					t.Fatalf("load: %v", err)
				}
				for _, e := range seeded {
					if err := store.Add(e); err != nil {
						t.Fatalf("add: %v", err)
					}
				}
			}
			got, err := st.ForgetVotes(test.PurgeIDs)
			if err != nil {
				t.Fatalf("ForgetVotes: %v", err)
			}
			if got != test.WantCount {
				t.Errorf("removed = %d, want %d", got, test.WantCount)
			}
			_, statErr := os.Stat(st.Dir().Feedback())
			if gotFile := statErr == nil; gotFile != test.WantFile {
				t.Fatalf("feedback file exists = %v, want %v", gotFile, test.WantFile)
			}
			store, err := st.LoadFeedback()
			if err != nil {
				t.Fatalf("reload: %v", err)
			}
			var kept []string
			for _, e := range store.All() {
				if e.Channel != "" {
					kept = append(kept, "#"+e.Channel)
					continue
				}
				kept = append(kept, e.Person)
			}
			if diff := cmp.Diff(test.WantKept, kept, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("kept votes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestForgetPersonClearsSelf verifies the shared purge takes the person out of
// the index, lists them, and clears the record tied to the user when it was
// them, while a purge of somebody else leaves the tie. Sample data refuses it.
func TestForgetPersonClearsSelf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want     error
		Forget   string
		Sample   bool
		WantSelf bool
		WantTie  SelfTie
	}{{ // Test 0: Forgetting the tied person clears the tie.
		Forget: "jane@x.com", WantSelf: true,
	}, { // Test 1: Forgetting somebody else leaves the tie.
		Forget:  "ann@x.com",
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"github"}, At: selfAt},
	}, { // Test 2: Sample data refuses the purge and the tie stays.
		Forget: "jane@x.com", Sample: true, Want: ErrSample,
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"github"}, At: selfAt},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			st := NewStore(Dir(t.TempDir()), nil)
			if err := st.SaveIndex(newSelfIndex()); err != nil {
				t.Fatalf("SaveIndex: %v", err)
			}
			if err := st.SaveSelf(&SelfRecord{
				Sources: map[string]SelfEntry{"github": {Person: "jane@x.com", At: selfAt}},
			}); err != nil {
				t.Fatalf("SaveSelf: %v", err)
			}
			if test.Sample {
				if err := st.SaveSample(selfAt); err != nil {
					t.Fatalf("SaveSample: %v", err)
				}
			}
			ix, err := st.LoadIndex()
			if err != nil {
				t.Fatalf("LoadIndex: %v", err)
			}
			if err := st.LoadSources(ix); err != nil {
				t.Fatalf("LoadSources: %v", err)
			}
			rep, err := st.ForgetPerson(ix, ix.FindPerson(test.Forget), nil)
			if !errors.Is(err, test.Want) {
				t.Fatalf("ForgetPerson error = %v, want %v", err, test.Want)
			}
			if rep.Self != test.WantSelf {
				t.Errorf("Self = %v, want %v", rep.Self, test.WantSelf)
			}
			after, err := st.LoadIndex()
			if err != nil {
				t.Fatalf("LoadIndex: %v", err)
			}
			if gone := after.FindPerson(test.Forget) == nil; gone != (test.Want == nil) {
				t.Errorf("person gone = %v, want %v", gone, test.Want == nil)
			}
			rec, err := st.LoadSelf()
			if err != nil {
				t.Fatalf("LoadSelf: %v", err)
			}
			if diff := cmp.Diff(test.WantTie, rec.Tie(after), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("tie mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
