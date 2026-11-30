package resolve

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// person returns a person record holding one subject, open or closed.
func person(name, topic string, account model.AccountStatus) connector.Record {
	return connector.Record{
		Kind: connector.KindPerson, Name: name, Email: name + "@x.com", PersonID: "slack:" + name,
		Topics: []string{topic, topic}, RecentTopics: []string{topic, topic},
		Source: "slack", Account: account,
	}
}

// TestRiskCountsActiveBeforeTheCut checks the active and closed counts come
// from everyone on record, not the five experts a finding keeps, and that the
// people kept for coverage are the active ones even when they fall outside
// those five.
func TestRiskCountsActiveBeforeTheCut(t *testing.T) {
	t.Parallel()
	var recs []connector.Record
	// Six closed accounts hold more of billing than the one person still here.
	for i := range 6 {
		r := person(fmt.Sprintf("gone%d", i), "billing", model.AccountDeactivated)
		r.Topics = append(r.Topics, "billing", "billing")
		recs = append(recs, r)
	}
	recs = append(recs, person("here", "billing", model.AccountActive))
	ix := index.New()
	ix.Build(recs)
	ix.Canonicalize()

	var billing TopicRisk
	for _, r := range Risk(ix, 0) {
		if r.Topic == "billing" {
			billing = r
		}
	}
	if billing.Topic == "" {
		t.Fatal("billing was not scored")
	}
	if billing.Active != 1 || billing.Closed != 6 {
		t.Errorf("billing active %d closed %d, want 1 and 6", billing.Active, billing.Closed)
	}
	if len(billing.Experts) != expertsShown {
		t.Errorf("billing keeps %d experts, want %d", len(billing.Experts), expertsShown)
	}
	got := make([]string, 0, len(billing.Cover))
	for _, e := range billing.Cover {
		got = append(got, e.Name)
	}
	if diff := cmp.Diff([]string{"here"}, got); diff != "" {
		t.Errorf("cover mismatch (-want +got):\n%s", diff)
	}
}

// TestHeadingOf checks each count of active people maps to its heading.
func TestHeadingOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult Heading
		In         int
	}{{ // Test 0: Nobody active.
		In: 0, WantResult: HeadingNone,
	}, { // Test 1: One.
		In: 1, WantResult: HeadingOne,
	}, { // Test 2: Two.
		In: 2, WantResult: HeadingTwo,
	}, { // Test 3: Three.
		In: 3, WantResult: HeadingMore,
	}, { // Test 4: Many.
		In: 40, WantResult: HeadingMore,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := HeadingOf(TopicRisk{Active: test.In}); got != test.WantResult {
				t.Errorf("HeadingOf(%d) = %q, want %q", test.In, got, test.WantResult)
			}
		})
	}
}

// TestAreaKey checks a folder path names the subject of its last folder.
func TestAreaKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         string
	}{{ // Test 0: A subject.
		In: "billing", WantResult: "billing",
	}, { // Test 1: A folder path keeps its last folder only.
		In: "services/payments", WantResult: "payments",
	}, { // Test 2: Slashes and spaces at the ends are dropped.
		In: " /services/payments/ ", WantResult: "payments",
	}, { // Test 3: Canonicalized the way the index names subjects.
		In: "K8s", WantResult: "kubernetes",
	}, { // Test 4: Nothing left names nothing.
		In: "/", WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, AreaKey(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCoverage checks an area gathers its subjects by name, folded name, and
// folder, files them under headings, orders them, and counts them so the
// counts add up to the subjects listed.
func TestCoverage(t *testing.T) {
	t.Parallel()
	ann := RiskExpert{ID: "ann", Name: "Ann"}
	bo := RiskExpert{ID: "bo", Name: "Bo"}
	all := []TopicRisk{
		{Topic: "payments", Active: 2, Cover: []RiskExpert{ann, bo}},
		{Topic: "refunds", Active: 0, Closed: 2},
		{Topic: "ledger", Active: 1, Closed: 1, Cover: []RiskExpert{bo}, Includes: []string{"ledgers"}},
		{Topic: "billing", Active: 4},
		{Topic: "search", Active: 1, Cover: []RiskExpert{ann}},
	}
	tests := []struct {
		WantResult Area
		In         []string
	}{{ // Test 0: Subjects, a folded name, a folder, a repeat, and a miss.
		In: []string{"billing", "ledgers", "services/payments", "refunds", "payments", "nosuch"},
		WantResult: Area{
			Names:     []string{"billing", "ledgers", "services/payments", "refunds", "payments", "nosuch"},
			Unmatched: []string{"nosuch"},
			Counts:    AreaCounts{None: 1, One: 1, Two: 1, More: 1},
			Subjects: []AreaSubject{
				{Subject: "refunds", Heading: HeadingNone, Closed: 2},
				{Subject: "ledger", Heading: HeadingOne, Closed: 1, Active: []AreaPerson{{ID: "bo", Name: "Bo"}}},
				{Subject: "payments", Heading: HeadingTwo, Active: []AreaPerson{
					{ID: "ann", Name: "Ann"}, {ID: "bo", Name: "Bo"},
				}},
				{Subject: "billing", Heading: HeadingMore},
			},
		},
	}, { // Test 1: Nothing matches.
		In: []string{"nosuch"},
		WantResult: Area{
			Names: []string{"nosuch"}, Unmatched: []string{"nosuch"}, Subjects: []AreaSubject{},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Coverage(all, test.In)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			c := got.Counts
			if sum := c.None + c.One + c.Two + c.More; sum != len(got.Subjects) {
				t.Errorf("counts add to %d, subjects listed %d", sum, len(got.Subjects))
			}
		})
	}
}
