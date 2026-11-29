package cmd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// departuresFixture builds an index of the named people and returns it with
// each person's canonical identifier by name.
func departuresFixture(t *testing.T, names ...string) (*index.Index, map[string]string) {
	t.Helper()
	recs := make([]connector.Record, 0, len(names))
	for _, n := range names {
		email := strings.ToLower(strings.ReplaceAll(n, " ", ".")) + "@corp.com"
		recs = append(recs, connector.Record{Kind: connector.KindPerson, Name: n, Email: email, Source: "t"})
	}
	ix := index.New()
	ix.Build(recs)
	ix.Canonicalize()
	ids := make(map[string]string, len(names))
	for id, p := range ix.Graph.People {
		ids[p.Name] = string(id)
	}
	for _, n := range names {
		if ids[n] == "" {
			t.Fatalf("no person indexed for %s", n)
		}
	}
	return ix, ids
}

// TestAssessDeparturesByName checks the departure file lists everyone who
// leads a subject, ordered by name, with nobody chosen or ordered by how much
// rests on them.
func TestAssessDeparturesByName(t *testing.T) {
	t.Parallel()
	names := []string{
		"Zoe Ward", "Amir Khan", "Mia Lopez", "Ben Ford", "Cara Diaz", "Dev Rao",
		"Eli Moss", "Fay Chen", "Gus Hart", "Ivy Long", "Jon Park", "Kim Soto",
	}
	ix, ids := departuresFixture(t, names...)
	expert := func(n string) resolve.RiskExpert { return resolve.RiskExpert{ID: ids[n], Name: n} }

	// Zoe Ward holds the most subjects alone and would have led a ranking.
	// Amir Khan only leads one subject that Mia Lopez is also on record for.
	findings := []resolve.TopicRisk{
		{Topic: "billing", Weight: 3, Experts: []resolve.RiskExpert{expert("Zoe Ward")}},
		{Topic: "ledger", Weight: 2, Experts: []resolve.RiskExpert{expert("Zoe Ward")}},
		{Topic: "payouts", Weight: 1, Experts: []resolve.RiskExpert{expert("Zoe Ward")}},
		{
			Topic: "search", Weight: 1, LeadID: ids["Amir Khan"],
			Experts: []resolve.RiskExpert{expert("Amir Khan"), expert("Mia Lopez")},
		},
	}
	// Ten more people with one subject each, so the old cap of ten would cut.
	for i, n := range names[3:] {
		findings = append(findings, resolve.TopicRisk{
			Topic: fmt.Sprintf("topic-%02d", i), Weight: 1, Experts: []resolve.RiskExpert{expert(n)},
		})
	}

	got := assessDepartures(ix, findings, nil)
	gotNames := make([]string, 0, len(got))
	for _, d := range got {
		gotNames = append(gotNames, d.Name)
	}
	wantNames := []string{
		"Amir Khan", "Ben Ford", "Cara Diaz", "Dev Rao", "Eli Moss", "Fay Chen",
		"Gus Hart", "Ivy Long", "Jon Park", "Kim Soto", "Zoe Ward",
	}
	if diff := cmp.Diff(wantNames, gotNames); diff != "" {
		t.Errorf("departure order mismatch (-want +got):\n%s", diff)
	}
	last := got[len(got)-1]
	if diff := cmp.Diff([]string{"billing", "ledger", "payouts"}, last.Sole, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("subjects within one person stay heaviest first (-want +got):\n%s", diff)
	}
}

// TestAssessQuestionsWording checks the departure questions ask about the
// record, never about successors or retention, and that a person with no sole
// subject who sorts first by name does not stop the questions.
func TestAssessQuestionsWording(t *testing.T) {
	t.Parallel()
	departures := []resolve.DepartureImpact{
		{Name: "Amir Khan", Top: []string{"search"}},
		{Name: "Ben Ford", Sole: []string{"billing"}},
		{Name: "Cara Diaz", Top: []string{"ledger"}},
		{Name: "Dev Rao", Sole: []string{"payouts", "refunds"}},
	}
	got := assessQuestions(resolve.OwnershipReport{}, departures, nil)
	want := []string{
		"Ben Ford is the only active person on record for billing. Is that known to " +
			"management, and does anyone else work on it outside what this record shows?",
		"Dev Rao is the only active person on record for payouts, refunds. Is that known to " +
			"management, and does anyone else work on it outside what this record shows?",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("questions mismatch (-want +got):\n%s", diff)
	}
	for _, q := range got {
		for _, banned := range []string{"successor", "retention"} {
			if strings.Contains(strings.ToLower(q), banned) {
				t.Errorf("question says %q: %s", banned, q)
			}
		}
	}
}

// TestWriteSummaryDeparturesSoleOnly checks the summary section under "one
// person is the whole record" names only people who are, by name.
func TestWriteSummaryDeparturesSoleOnly(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         []resolve.DepartureImpact
	}{{ // Test 0: Lead-only people are left to the file.
		In: []resolve.DepartureImpact{
			{Name: "Amir Khan", Top: []string{"search"}},
			{Name: "Ben Ford", Sole: []string{"billing"}, Top: []string{"ledger"}},
		},
		WantResult: "\n## Where one person is the whole record\n\n" +
			"- Ben Ford: only active person on record for billing, and the lead on record for ledger\n",
	}, { // Test 1: Nobody sole writes no section.
		In:         []resolve.DepartureImpact{{Name: "Amir Khan", Top: []string{"search"}}},
		WantResult: "",
	}, { // Test 2: More than the summary lists points to the file.
		In: []resolve.DepartureImpact{
			{Name: "A", Sole: []string{"a"}}, {Name: "B", Sole: []string{"b"}},
			{Name: "C", Sole: []string{"c"}}, {Name: "D", Sole: []string{"d"}},
			{Name: "E", Sole: []string{"e"}}, {Name: "F", Top: []string{"f"}},
			{Name: "G", Sole: []string{"g"}},
		},
		WantResult: "\n## Where one person is the whole record\n\n" +
			"- A: only active person on record for a\n- B: only active person on record for b\n" +
			"- C: only active person on record for c\n- D: only active person on record for d\n" +
			"- E: only active person on record for e\n- and 1 more in departures.json\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			writeSummaryDepartures(&b, test.In, nil)
			if diff := cmp.Diff(test.WantResult, b.String()); diff != "" {
				t.Errorf("summary mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
