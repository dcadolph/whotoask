package resolve

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestAlsoOnRecord checks the subject-side cover list: only subjects resting
// mainly on one person appear, the others on record are listed by name with no
// score, the person it rests on is never among them, and a team is never
// counted as a person.
func TestAlsoOnRecord(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Graph.Topics = map[model.ID]*model.Topic{
		"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
		"billing": {ID: "billing", Name: "billing", Curated: true},
	}
	ix.Graph.People = map[model.ID]*model.Person{
		"ada@x.com": {ID: "ada@x.com", Name: "Ada", Topics: map[model.ID]float64{"ledger": 40}},
		"zed@x.com": {ID: "zed@x.com", Name: "Zed", Topics: map[model.ID]float64{"ledger": 1}},
		"bo@x.com": {
			ID: "bo@x.com", Name: "Bo", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"ledger": 1},
		},
		"codeowners:acme/ledger": {
			ID: "codeowners:acme/ledger", Name: "@acme/ledger",
			Topics: map[model.ID]float64{"ledger": 1},
		},
		"cy@x.com": {ID: "cy@x.com", Name: "Cy", Topics: map[model.ID]float64{"billing": 5}},
		"di@x.com": {ID: "di@x.com", Name: "Di", Topics: map[model.ID]float64{"billing": 5}},
	}
	ix.Canonicalize()

	tests := []struct {
		WantResult []SubjectCover
		In         []TopicRisk
	}{{ // Test 0: A critical subject lists the others by name, holder left out.
		In: []TopicRisk{{
			Topic: "ledger", Level: "critical", Lead: "Ada", LeadID: "ada@x.com",
			Experts: []RiskExpert{{ID: "ada@x.com", Name: "Ada", Share: 0.9}},
		}},
		WantResult: []SubjectCover{{
			Subject: "ledger", RestsOn: "Ada", RestsOnID: "ada@x.com",
			AlsoOnRecord: []CoverPerson{
				{ID: "bo@x.com", Name: "Bo", Deactivated: true},
				{ID: "zed@x.com", Name: "Zed"},
			},
		}},
	}, { // Test 1: A subject spread across people is not listed.
		In: []TopicRisk{{
			Topic: "billing", Level: "ok",
			Experts: []RiskExpert{{ID: "cy@x.com", Name: "Cy"}, {ID: "di@x.com", Name: "Di"}},
		}},
		WantResult: []SubjectCover{},
	}, { // Test 2: Without a lead, the largest holder is who it rests on.
		In: []TopicRisk{{
			Topic: "ledger", Level: "critical",
			Experts: []RiskExpert{{ID: "ada@x.com", Name: "Ada"}},
		}},
		WantResult: []SubjectCover{{
			Subject: "ledger", RestsOn: "Ada", RestsOnID: "ada@x.com",
			AlsoOnRecord: []CoverPerson{
				{ID: "bo@x.com", Name: "Bo", Deactivated: true},
				{ID: "zed@x.com", Name: "Zed"},
			},
		}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := AlsoOnRecord(ix, test.In)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAlsoOnRecordFor checks the person form of the cover list: every subject
// named is listed in the order given whatever its level, the person is never
// among the others, the others are sorted by name with no score, and a team is
// never counted as a person.
func TestAlsoOnRecordFor(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Graph.Topics = map[model.ID]*model.Topic{
		"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
		"billing": {ID: "billing", Name: "billing", Curated: true},
		"audit":   {ID: "audit", Name: "audit", Curated: true},
	}
	ix.Graph.People = map[model.ID]*model.Person{
		"ada@x.com": {
			ID: "ada@x.com", Name: "Ada",
			Topics: map[model.ID]float64{"ledger": 40, "billing": 9, "audit": 3},
		},
		"zed@x.com": {ID: "zed@x.com", Name: "Zed", Topics: map[model.ID]float64{"ledger": 30}},
		"cy@x.com":  {ID: "cy@x.com", Name: "cy", Topics: map[model.ID]float64{"ledger": 1, "billing": 8}},
		"bo@x.com": {
			ID: "bo@x.com", Name: "Bo", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"billing": 1},
		},
		"codeowners:acme/ledger": {
			ID: "codeowners:acme/ledger", Name: "@acme/ledger",
			Topics: map[model.ID]float64{"ledger": 1, "audit": 1},
		},
	}
	ix.Canonicalize()

	tests := []struct {
		WantResult []SubjectCover
		ID         string
		In         []string
	}{{ // Test 0: Others listed by name whatever their weight, the person and the team left out.
		ID: "ada@x.com", In: []string{"ledger"},
		WantResult: []SubjectCover{{
			Subject: "ledger", RestsOn: "Ada", RestsOnID: "ada@x.com",
			AlsoOnRecord: []CoverPerson{{ID: "cy@x.com", Name: "cy"}, {ID: "zed@x.com", Name: "Zed"}},
		}},
	}, { // Test 1: Subjects come in the order given, and a deactivated person is marked.
		ID: "ada@x.com", In: []string{"ledger", "billing"},
		WantResult: []SubjectCover{{
			Subject: "ledger", RestsOn: "Ada", RestsOnID: "ada@x.com",
			AlsoOnRecord: []CoverPerson{{ID: "cy@x.com", Name: "cy"}, {ID: "zed@x.com", Name: "Zed"}},
		}, {
			Subject: "billing", RestsOn: "Ada", RestsOnID: "ada@x.com",
			AlsoOnRecord: []CoverPerson{{ID: "bo@x.com", Name: "Bo", Deactivated: true}, {ID: "cy@x.com", Name: "cy"}},
		}},
	}, { // Test 2: A subject only a team shares lists nobody else.
		ID: "ada@x.com", In: []string{"audit"},
		WantResult: []SubjectCover{{Subject: "audit", RestsOn: "Ada", RestsOnID: "ada@x.com"}},
	}, { // Test 3: A subject nobody holds lists nobody.
		ID: "ada@x.com", In: []string{"nothing"},
		WantResult: []SubjectCover{{Subject: "nothing", RestsOn: "Ada", RestsOnID: "ada@x.com"}},
	}, { // Test 4: No subjects, no rows.
		ID: "ada@x.com", WantResult: []SubjectCover{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := AlsoOnRecordFor(ix, test.ID, test.In)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// newHeldIndex builds a small index where Ada holds three subjects, Cy two, a closed account
// one, and a team of record two, and where Ada manages Zed, cy, Bo, and the team.
func newHeldIndex() *index.Index {
	ix := index.New()
	ix.Graph.Topics = map[model.ID]*model.Topic{
		"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
		"billing": {ID: "billing", Name: "billing", Curated: true},
		"audit":   {ID: "audit", Name: "audit", Curated: true},
	}
	ix.Graph.People = map[model.ID]*model.Person{
		"ada@x.com": {
			ID: "ada@x.com", Name: "Ada", ManagerID: "ada@x.com",
			Topics: map[model.ID]float64{"ledger": 40, "billing": 9, "audit": 3},
		},
		"zed@x.com": {ID: "zed@x.com", Name: "Zed", ManagerID: "ada@x.com"},
		"cy@x.com": {
			ID: "cy@x.com", Name: "cy", ManagerID: "ada@x.com",
			Topics: map[model.ID]float64{"ledger": 1, "billing": 8},
		},
		"bo@x.com": {
			ID: "bo@x.com", Name: "Bo", Account: model.AccountDeactivated, ManagerID: "ada@x.com",
			Topics: map[model.ID]float64{"billing": 1},
		},
		"codeowners:acme/ledger": {
			ID: "codeowners:acme/ledger", Name: "@acme/ledger", ManagerID: "ada@x.com",
			Topics: map[model.ID]float64{"ledger": 1, "audit": 1},
		},
	}
	ix.Canonicalize()
	return ix
}

// TestHeldFor checks the subjects a person is on record for: every one skip does not name, in
// name order, each with everyone else on record by name, the person and any team left out.
func TestHeldFor(t *testing.T) {
	t.Parallel()
	ix := newHeldIndex()
	tests := []struct {
		WantResult []HeldSubject
		ID         string
		Skip       []string
	}{{ // Test 0: No skip lists every subject held, by name.
		ID: "ada@x.com",
		WantResult: []HeldSubject{
			{Subject: "audit"},
			{Subject: "billing", AlsoOnRecord: []CoverPerson{
				{ID: "bo@x.com", Name: "Bo", Deactivated: true}, {ID: "cy@x.com", Name: "cy"},
			}},
			{Subject: "ledger", AlsoOnRecord: []CoverPerson{{ID: "cy@x.com", Name: "cy"}}},
		},
	}, { // Test 1: Skipped subjects are left out.
		ID: "ada@x.com", Skip: []string{"ledger", "audit"},
		WantResult: []HeldSubject{{Subject: "billing", AlsoOnRecord: []CoverPerson{
			{ID: "bo@x.com", Name: "Bo", Deactivated: true}, {ID: "cy@x.com", Name: "cy"},
		}}},
	}, { // Test 2: Someone on record for nothing gets an empty list.
		ID: "zed@x.com", WantResult: []HeldSubject{},
	}, { // Test 3: A closed account still holds its subject.
		ID: "bo@x.com",
		WantResult: []HeldSubject{{Subject: "billing", AlsoOnRecord: []CoverPerson{
			{ID: "ada@x.com", Name: "Ada"}, {ID: "cy@x.com", Name: "cy"},
		}}},
	}, { // Test 4: A team of record is not on record for anything.
		ID: "codeowners:acme/ledger", WantResult: []HeldSubject{},
	}, { // Test 5: Someone not in the index holds nothing.
		ID: "nobody@x.com", WantResult: []HeldSubject{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := HeldFor(ix, test.ID, test.Skip)
			if got == nil {
				t.Fatal("HeldFor returned nil, want an empty list")
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestReportsOf checks the people who report to a person: by name, ignoring case, with the
// person themself and any team of record left out, and an empty list for someone with none.
func TestReportsOf(t *testing.T) {
	t.Parallel()
	ix := newHeldIndex()
	tests := []struct {
		WantResult []CoverPerson
		ID         string
	}{{ // Test 0: A manager gets everyone who reports to them, a closed account marked.
		ID: "ada@x.com",
		WantResult: []CoverPerson{
			{ID: "bo@x.com", Name: "Bo", Deactivated: true}, {ID: "cy@x.com", Name: "cy"},
			{ID: "zed@x.com", Name: "Zed"},
		},
	}, { // Test 1: Someone who manages nobody gets an empty list.
		ID: "zed@x.com", WantResult: []CoverPerson{},
	}, { // Test 2: No id gets an empty list.
		ID: "", WantResult: []CoverPerson{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := ReportsOf(ix, test.ID)
			if got == nil {
				t.Fatal("ReportsOf returned nil, want an empty list")
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestOnRecordPeople checks that everyone on record for a subject is marked, a closed account
// among them, and that a team of record and a person who holds nothing are not.
func TestOnRecordPeople(t *testing.T) {
	t.Parallel()
	want := map[model.ID]bool{"ada@x.com": true, "cy@x.com": true, "bo@x.com": true}
	if diff := cmp.Diff(want, OnRecordPeople(newHeldIndex())); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}
