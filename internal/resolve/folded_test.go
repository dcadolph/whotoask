package resolve

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// movedFolderIndex holds one subject under two names, the way a folder renamed
// from billing-service to billing leaves it: Mia made two changes before the
// move, and Bob made one before it and twenty since. owner is written into
// CODEOWNERS for the old name.
func movedFolderIndex(owner string) *index.Index {
	now := time.Now()
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "git", Name: "Mia Half", Email: "mia@x.com",
			Topics: slices.Repeat([]string{"billing-service"}, 2), Time: day(99),
			DirectTopics: slices.Repeat([]string{"billing-service"}, 2),
			TopicTimes:   connector.TopicTimes{"billing-service": day(99)}},
		{Kind: connector.KindPerson, Source: "git", Name: "Bob Ray", Email: "bob@x.com",
			Topics:       append(slices.Repeat([]string{"billing"}, 20), "billing-service"),
			DirectTopics: append(slices.Repeat([]string{"billing"}, 20), "billing-service"),
			RecentTopics: slices.Repeat([]string{"billing"}, 20), Time: day(5),
			TopicTimes: connector.TopicTimes{"billing": day(5), "billing-service": day(200)}},
		{Kind: connector.KindPerson, Source: "codeowners", Name: "Owner", Email: owner,
			Topics: []string{"billing-service"}},
	})
	ix.Canonicalize()
	return ix
}

// TestFoldedSubjectReadsAllItsNames checks a subject that goes by two names is
// judged on the work under both: its lead is who did most of that work, and
// nobody who changed it lately under one name is said to have stopped.
func TestFoldedSubjectReadsAllItsNames(t *testing.T) {
	t.Parallel()
	ix := movedFolderIndex("mia@x.com")
	risks := Risk(ix, 0)
	if len(risks) != 1 || !slices.Equal(risks[0].Includes, []string{"billing"}) {
		t.Fatalf("risks = %+v, want billing-service alone with billing folded in", risks)
	}
	r := risks[0]
	if r.Lead != "Bob Ray" || r.LeadQuiet() {
		t.Errorf("lead = %q, quiet %t; want Bob Ray, who changed it five days ago", r.Lead, r.LeadQuiet())
	}
	for _, p := range r.People {
		if p.Quiet {
			t.Errorf("%s is marked quiet with work inside the window", p.Name)
		}
	}
	if imp := Departure(ix, "bob@x.com"); !slices.Equal(imp.Top, []string{"billing-service"}) {
		t.Errorf("Bob leads %v, want billing-service", imp.Top)
	}
}

// TestFoldedSubjectOwnership checks the owner of record is held to the same
// work the lead is scored on, whichever of the subject's names it sits under.
func TestFoldedSubjectOwnership(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Owner string
		Want  string
	}{ // Test 0: The owner leads the subject, mostly under its other name.
		{Owner: "bob@x.com", Want: StandingHeld},
		// Test 1: The owner did two changes to the lead's twenty-one.
		{Owner: "mia@x.com", Want: standingTrailing},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			areas := OwnedAreas(movedFolderIndex(test.Owner))
			if len(areas) != 1 || areas[0].Actual != "Bob Ray" || areas[0].Standing != test.Want {
				t.Errorf("areas = %+v, want one led by Bob Ray and %q", areas, test.Want)
			}
		})
	}
}

// TestOnlyActivePersonHoldsTheSubjectAlone checks the departure view names the
// one person still active on a subject however many have left it.
func TestOnlyActivePersonHoldsTheSubjectAlone(t *testing.T) {
	t.Parallel()
	for _, closed := range []int{2, 4, 6} {
		t.Run(fmt.Sprintf("%d closed", closed), func(t *testing.T) {
			t.Parallel()
			recs := []connector.Record{{Kind: connector.KindPerson, Source: "slack", Name: "Dana Fox",
				Email: "dana@x.com", Topics: []string{"billing"}, Account: model.AccountActive}}
			for i := range closed {
				recs = append(recs, connector.Record{Kind: connector.KindPerson, Source: "slack",
					Name: fmt.Sprintf("Gone %d", i), Email: fmt.Sprintf("gone%d@x.com", i),
					Topics: slices.Repeat([]string{"billing"}, 3), Account: model.AccountDeactivated})
			}
			ix := index.New()
			ix.Build(recs)
			ix.Canonicalize()
			if got := Departure(ix, "dana@x.com").Sole; !slices.Equal(got, []string{"billing"}) {
				t.Errorf("Dana holds %v alone, want billing", got)
			}
		})
	}
}

// TestQuietLeadOutsideTheLargestHolders checks a lead who is not among the
// largest holders, because everyone larger touches everything, still reads as
// quiet when their work has stopped.
func TestQuietLeadOutsideTheLargestHolders(t *testing.T) {
	t.Parallel()
	now := time.Now()
	recs := []connector.Record{{Kind: connector.KindPerson, Source: "git", Name: "Ann Vale", Email: "ann@x.com",
		Topics: slices.Repeat([]string{"billing"}, 12), Time: now.AddDate(0, 0, -200)}}
	for i := range expertsShown {
		// Each sweeper outweighs Ann on billing and does far more elsewhere.
		sweep := slices.Repeat([]string{"billing"}, 20)
		for j := range 200 {
			sweep = append(sweep, strings.Repeat("a", i+1)+fmt.Sprintf("rea%d", j))
		}
		recs = append(recs, connector.Record{Kind: connector.KindPerson, Source: "git",
			Name: fmt.Sprintf("Sweeper %d", i), Email: fmt.Sprintf("s%d@x.com", i), Topics: sweep, Time: now})
	}
	ix := index.New()
	ix.Build(recs)
	ix.Canonicalize()
	for _, r := range Risk(ix, 0) {
		if r.Topic != "billing" {
			continue
		}
		if r.Lead != "Ann Vale" || slices.ContainsFunc(r.Experts, func(e RiskExpert) bool { return e.Name == r.Lead }) {
			t.Fatalf("lead = %q, experts = %+v; want Ann leading from outside the list", r.Lead, r.Experts)
		}
		if !r.LeadQuiet() {
			t.Error("the lead stopped 200 days ago and does not read as quiet")
		}
		return
	}
	t.Fatal("billing was not scored")
}
