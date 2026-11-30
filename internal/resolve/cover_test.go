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
