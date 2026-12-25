package resolve

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
)

// TestPlaceLeadsDiscountsBreadth verifies the place model's whole reason to
// exist: a sweeper with more raw work in a directory ranks below the focused
// owner, identities fold to their canonical person, and quiet directories are
// dropped.
func TestPlaceLeadsDiscountsBreadth(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Owner", Email: "owner@x.com",
			Topics: []string{"billing"}, Source: "git"},
		{Kind: connector.KindPerson, Name: "Sweeper", Email: "sweep@x.com",
			Topics: []string{"billing"}, Source: "git"},
	})
	ix.Canonicalize()

	dirWork := map[string]map[string]float64{
		"billing": {"owner@x.com": 30, "sweep@x.com": 40},
		"quiet":   {"owner@x.com": 1},
	}
	totals := map[string]float64{"owner@x.com": 35, "sweep@x.com": 900}

	places := PlaceLeads(ix, dirWork, totals, 10, 3)
	if len(places) != 1 || places[0].Dir != "billing" {
		t.Fatalf("places = %+v, want billing alone; quiet is below the floor", places)
	}
	holders := places[0].Holders
	if len(holders) != 2 || holders[0].Name != "Owner" {
		t.Errorf("holders = %+v, want Owner first: 40 commits from someone with 900 "+
			"everywhere is less ownership than 30 from someone with 35", holders)
	}
	if holders[0].ID == "" {
		t.Error("holder has no canonical id")
	}
}

// TestFuseRanksKeepsOrphanSignal verifies a person only one ranking can see
// still surfaces, which is the property review-only approvers depend on.
func TestFuseRanksKeepsOrphanSignal(t *testing.T) {
	t.Parallel()
	got := FuseRanks(3,
		[]string{"CommitHeavy", "CommitMid", "CommitLow"},
		[]string{"ReviewOnly", "CommitHeavy"},
	)
	if got[0] != "CommitHeavy" {
		t.Errorf("fused[0] = %q, want the person both signals agree on", got[0])
	}
	found := false
	for _, n := range got {
		if n == "ReviewOnly" {
			found = true
		}
	}
	if !found {
		t.Errorf("fused = %v; the review-only person was crowded out", got)
	}
}

// TestAddReviewCredit verifies review participation lands on the places a
// pull request changed rather than on the words of its title, and that a
// reviewer who never commits can therefore hold a directory.
func TestAddReviewCredit(t *testing.T) {
	t.Parallel()
	dirWork := map[string]map[string]float64{
		"pkg/scheduler": {"author@x.com": 20},
	}
	totals := map[string]float64{"author@x.com": 400}
	acme := func(n int) connector.PullRef {
		return connector.PullRef{Repo: "acme/platform", Number: n}
	}
	pullDirs := map[connector.PullRef][]string{
		acme(7): {"pkg/scheduler"}, acme(9): {"pkg/other"},
	}
	pullPeople := map[connector.PullRef][]string{
		acme(7): {"reviewer-only"}, acme(8): {"nobody"},
	}

	AddReviewCredit(dirWork, totals, pullDirs, pullPeople)

	got := dirWork["pkg/scheduler"]["github:reviewer-only"]
	if got != reviewWeight {
		t.Errorf("scheduler review credit = %v, want %v", got, reviewWeight)
	}
	if totals["github:reviewer-only"] != reviewWeight {
		t.Errorf("reviewer breadth = %v, want it counted", totals["github:reviewer-only"])
	}
	if _, ok := dirWork["pkg/other"]["github:nobody"]; ok {
		t.Error("a pull request with no recorded participants credited somebody")
	}
	if dirWork["pkg/scheduler"]["author@x.com"] != 20 {
		t.Error("existing commit work was disturbed")
	}
}

// TestAddReviewCreditJoinsAcrossRepositories pins the two halves of the join
// that a bare pull request number got wrong.
//
// A number is unique within a repository and not across a set of them, so
// indexing two repositories that both have a pull request 5 once credited one
// repository's reviewers into the other's directories, and which one won
// depended on the order concurrent workers finished in. The reference now
// carries the repository. A clone with no remote cannot supply one, so it
// falls back to the number, but only where that number belongs to a single
// repository.
func TestAddReviewCreditJoinsAcrossRepositories(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name       string
		PullDirs   map[connector.PullRef][]string
		PullPeople map[connector.PullRef][]string
		Dir        string
		Who        string
		WantCredit float64
	}{{ // Test 0: Two repositories share a number and stay apart.
		Name: "same number in two repositories",
		PullDirs: map[connector.PullRef][]string{
			{Repo: "acme/a", Number: 5}: {"a/svc"},
		},
		PullPeople: map[connector.PullRef][]string{
			{Repo: "acme/b", Number: 5}: {"b-reviewer"},
		},
		Dir: "a/svc", Who: "github:b-reviewer", WantCredit: 0,
	}, { // Test 1: A clone with no remote still joins on an unambiguous number.
		Name: "clone with no remote",
		PullDirs: map[connector.PullRef][]string{
			{Number: 5}: {"a/svc"},
		},
		PullPeople: map[connector.PullRef][]string{
			{Repo: "acme/a", Number: 5}: {"a-reviewer"},
		},
		Dir: "a/svc", Who: "github:a-reviewer", WantCredit: reviewWeight,
	}, { // Test 2: An anonymous clone never guesses between two claimants.
		Name: "ambiguous number from an anonymous clone",
		PullDirs: map[connector.PullRef][]string{
			{Number: 5}: {"a/svc"},
		},
		PullPeople: map[connector.PullRef][]string{
			{Repo: "acme/a", Number: 5}: {"a-reviewer"},
			{Repo: "acme/b", Number: 5}: {"b-reviewer"},
		},
		Dir: "a/svc", Who: "github:a-reviewer", WantCredit: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			dirWork := map[string]map[string]float64{test.Dir: {"author@x.com": 20}}
			totals := map[string]float64{"author@x.com": 400}
			AddReviewCredit(dirWork, totals, test.PullDirs, test.PullPeople)
			if got := dirWork[test.Dir][test.Who]; got != test.WantCredit {
				t.Errorf("%s credit for %s = %v, want %v",
					test.Dir, test.Who, got, test.WantCredit)
			}
		})
	}
}

// busPlaces builds two places: held, where one focused person does nearly all
// the work beside one wide-ranging helper, and crowd, where five people share
// it equally and the list is cut to three.
func busPlaces(t *testing.T) []Place {
	t.Helper()
	ix := index.New()
	recs := []connector.Record{
		{Kind: connector.KindPerson, Name: "Sole", Email: "sole@x.com",
			Topics: []string{"held"}, Source: "git"},
	}
	crowdWork := map[string]float64{}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		recs = append(recs, connector.Record{Kind: connector.KindPerson, Name: n,
			Email: n + "@x.com", Topics: []string{"crowd"}, Source: "git"})
		crowdWork[n+"@x.com"] = 20
	}
	ix.Build(recs)
	ix.Canonicalize()

	dirWork := map[string]map[string]float64{
		"held":  {"sole@x.com": 95, "a@x.com": 5},
		"crowd": crowdWork,
	}
	totals := map[string]float64{"sole@x.com": 100}
	for e, w := range crowdWork {
		totals[e] = w
	}
	totals["a@x.com"] = 25
	return PlaceLeads(ix, dirWork, totals, 10, 3)
}

// TestPlaceLeadsBusCountsEveryHolder verifies the bus factor is counted against
// the discounted holder total and over every holder before the cut. Dividing
// by Work instead puts held's focused person at 30 of 100, under the cut, and
// held's bus becomes two. Counting only the listed holders makes a crowded
// place look like a dominant one.
func TestPlaceLeadsBusCountsEveryHolder(t *testing.T) {
	t.Parallel()
	byDir := map[string]Place{}
	for _, p := range busPlaces(t) {
		byDir[p.Dir] = p
	}

	held, ok := byDir["held"]
	if !ok {
		t.Fatal("held is missing")
	}
	if held.Bus != 1 {
		t.Errorf("held bus = %d, want 1: one person covers the concentration cut", held.Bus)
	}
	if held.People != 2 {
		t.Errorf("held people = %d, want 2", held.People)
	}

	crowd, ok := byDir["crowd"]
	if !ok {
		t.Fatal("crowd is missing")
	}
	if crowd.Bus <= 1 {
		t.Errorf("crowd bus = %d, want more than one: five equal holders is not a "+
			"place resting on one person", crowd.Bus)
	}
	if len(crowd.Holders) != 3 {
		t.Errorf("crowd holders = %d, want the list cut to 3", len(crowd.Holders))
	}
	if crowd.People != 5 {
		t.Errorf("crowd people = %d, want 5 counted before the cut", crowd.People)
	}
}

// TestPlaceHoldersCarryNoNumber verifies a place's holders serialize as who
// they are and nothing else, so no work or share reaches a file beside a name.
func TestPlaceHoldersCarryNoNumber(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(busPlaces(t))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var places []struct {
		Dir     string           `json:"dir"`
		Holders []map[string]any `json:"holders"`
	}
	if err := json.Unmarshal(raw, &places); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := []string{"id", "name"}
	seen := 0
	for _, p := range places {
		for _, h := range p.Holders {
			seen++
			if diff := cmp.Diff(want, slices.Sorted(maps.Keys(h))); diff != "" {
				t.Errorf("%s holder keys mismatch (-want +got):\n%s", p.Dir, diff)
			}
		}
	}
	if seen == 0 {
		t.Error("no holder was found, so nothing was checked")
	}
}

// TestMostFragileRanksExposureNotSize verifies the risk view's ordering. Size
// ranking puts the directories everybody has touched on top, which is exactly
// where a finding cannot be, so fewest holders must win over most work.
func TestMostFragileRanksExposureNotSize(t *testing.T) {
	t.Parallel()
	in := []Place{
		{Dir: "huge", Work: 1000, Bus: 40},
		{Dir: "fragile-small", Work: 20, Bus: 1},
		{Dir: "fragile-big", Work: 300, Bus: 1},
		{Dir: "middling", Work: 100, Bus: 5},
	}
	got := MostFragile(in, 3)
	want := []string{"fragile-big", "fragile-small", "middling"}
	if len(got) != len(want) {
		t.Fatalf("got %d places, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].Dir != w {
			t.Errorf("place %d = %s, want %s (bus ascending, then busiest)", i, got[i].Dir, w)
		}
	}
	if in[0].Dir != "huge" {
		t.Error("MostFragile reordered its input; callers share the slice with the deliverable")
	}
}

// TestPlaceLeadsOrdersNamesakesTheSameEveryRun checks two people with one name
// and equal work in a place are listed in the same order however the tally
// happens to be walked.
func TestPlaceLeadsOrdersNamesakesTheSameEveryRun(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "git", Name: "Kim Lee", Email: "kim@a.com", Topics: []string{"ledger"}},
		{Kind: connector.KindPerson, Source: "git", Name: "Kim Lee", Email: "kim@b.org", Topics: []string{"ledger"}},
	})
	for range 100 {
		places := PlaceLeads(ix, map[string]map[string]float64{"pay": {"kim@a.com": 5, "kim@b.org": 5}},
			map[string]float64{"kim@a.com": 5, "kim@b.org": 5}, 1, 3)
		if got := places[0].Holders[0].ID; got != "kim@a.com" {
			t.Fatalf("first holder = %s, want kim@a.com, the lower id", got)
		}
	}
}
