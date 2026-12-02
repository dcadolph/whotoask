package simorg

import (
	"slices"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/resolve"
)

// Test 0: The big demo company builds at scale with expertise and show names.
func TestBuildBigIndex(t *testing.T) {
	t.Parallel()
	ix := bigIndex(t)
	t.Logf("people=%d channels=%d", len(ix.Graph.People), len(ix.Graph.Channels))

	names := make([]string, 0, 14)
	for _, p := range ix.Graph.People {
		names = append(names, p.Name)
		if len(names) >= 14 {
			break
		}
	}
	t.Logf("sample names: %s", strings.Join(names, ", "))

	risks := resolve.Risk(ix, 8)
	for _, r := range risks {
		exp := ""
		if len(r.Experts) > 0 {
			exp = r.Experts[0].Name
		}
		t.Logf("RISK %-22s level=%-8s bus=%d top=%s", r.Topic, r.Level, r.BusFactor, exp)
	}

	drift := resolve.Ownership(ix).Drift
	t.Logf("ownership drift entries: %d", len(drift))
	for i, d := range drift {
		if i >= 4 {
			break
		}
		t.Logf("DRIFT %-22s declared=%s actual=%s", d.Topic, d.Declared, d.Actual)
	}

	if len(risks) > 0 && len(risks[0].Experts) > 0 {
		imp := resolve.Departure(ix, risks[0].Experts[0].ID)
		t.Logf("DEPARTURE %s sole=%v top=%v", imp.Name, imp.Sole, imp.Top)
	}

	if got := len(ix.Graph.People); got < 200 {
		t.Errorf("people = %d, want >= 200", got)
	}
	if got := len(ix.Graph.Channels); got < 8 {
		t.Errorf("channels = %d, want >= 8", got)
	}
	if len(risks) < 5 {
		t.Errorf("risk topics = %d, want several", len(risks))
	}

	if _, err := BuildBigEpisodes(ix); err != nil {
		t.Fatalf("BuildBigEpisodes: %v", err)
	}
	email, query := BigDemoPerson()
	if email == "" || query == "" {
		t.Errorf("BigDemoPerson returned empty: %q %q", email, query)
	}
	t.Logf("demo person=%s query=%q", email, query)
	found := false
	for _, p := range ix.Graph.People {
		for _, sn := range []string{"Halpert", "Tanner", "Pinkman", "Schrute", "Bachman"} {
			if strings.Contains(p.Name, sn) {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("expected a show surname among the generated people")
	}
}

// TestBigCompanyFullyPopulated holds the big company to being a full one: every
// contributor is on record for some subject, and every empty case left in it is
// one of the planted ones, so an empty row in the sample is always worth a look.
func TestBigCompanyFullyPopulated(t *testing.T) {
	t.Parallel()
	ix := bigIndex(t)
	c := buildCompany(BigSpec())
	g := ix.Graph
	onRecord := resolve.OnRecordPeople(ix)

	var missing, hires []string
	teamsOnRecord := make(map[string]bool)
	for i, p := range c.people {
		id := p.canonical()
		switch {
		case p.newHire:
			hires = append(hires, p.name)
			if onRecord[id] {
				t.Errorf("new hire %s is on record for a subject", p.name)
			}
		case c.manages(i):
		case !onRecord[id]:
			missing = append(missing, p.name)
		}
		if onRecord[id] {
			teamsOnRecord[p.team] = true
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d contributors are on record for nothing: %s", len(missing), strings.Join(missing, ", "))
	}
	if len(hires) != len(newHireTeams) {
		t.Errorf("new hires = %v, want one on each of %v", hires, newHireTeams)
	}
	for _, team := range teams {
		if !teamsOnRecord[team] {
			t.Errorf("team %s has nobody on record", team)
		}
	}

	headings := make(map[resolve.Heading]int)
	for _, r := range resolve.Risk(ix, 0) {
		headings[resolve.HeadingOf(r)]++
	}
	for _, h := range []resolve.Heading{resolve.HeadingNone, resolve.HeadingOne, resolve.HeadingTwo, resolve.HeadingMore} {
		if headings[h] == 0 {
			t.Errorf("no subject has heading %v, got %v", h, headings)
		}
	}

	reports := make(map[string]int)
	for _, p := range g.People {
		if p.ManagerID != "" {
			reports[string(p.ManagerID)]++
		}
	}
	var deactivated, departedManagers, noLink, untitled, long int
	for id, p := range g.People {
		if id.IsTeam() {
			continue
		}
		if p.Deactivated() {
			deactivated++
			if reports[string(id)] > 0 {
				departedManagers++
			}
		}
		if len(p.Links) == 0 {
			noLink++
		}
		if p.Title == "" {
			untitled++
		}
		if p.Name == longName {
			long++
		}
	}
	if deactivated != 5 {
		t.Errorf("deactivated = %d, want 5", deactivated)
	}
	if departedManagers != 1 {
		t.Errorf("departed managers with reports = %d, want 1", departedManagers)
	}
	if noLink > 0 {
		t.Errorf("%d people have no contact link", noLink)
	}
	if untitled != 1 || long != 1 {
		t.Errorf("untitled = %d, long names = %d, want one of each", untitled, long)
	}
	for i, p := range c.people {
		if c.manages(i) && reports[string(p.canonical())] == 0 {
			t.Errorf("%s (%s) has reports in the roster and none in the index", p.name, p.title)
		}
	}
}

// TestBigCompanyRiskNamesTheLead verifies, over every finding in the big
// company, that a subject with five or fewer people named lists exactly the
// people the arithmetic reads, in name order and with its lead among them, and
// that a wider subject lists nobody.
func TestBigCompanyRiskNamesTheLead(t *testing.T) {
	t.Parallel()
	listed, wide := 0, 0
	for _, f := range resolve.Risk(bigIndex(t), 0) {
		if f.Active+f.Closed > 5 {
			wide++
			if len(f.People) > 0 || len(f.Declared) > 0 {
				t.Errorf("%s: %d named, but %d people and %d declared are listed",
					f.Topic, f.Active+f.Closed, len(f.People), len(f.Declared))
			}
			continue
		}
		listed++
		var shown, arithmetic []string
		for _, p := range slices.Concat(f.People, f.Declared) {
			shown = append(shown, p.ID)
		}
		for _, e := range f.Experts {
			arithmetic = append(arithmetic, e.ID)
		}
		slices.Sort(shown)
		slices.Sort(arithmetic)
		if !slices.Equal(shown, arithmetic) {
			t.Errorf("%s: listed %v, want the people the arithmetic reads %v", f.Topic, shown, arithmetic)
		}
		if !slices.IsSortedFunc(f.People, func(a, b resolve.RiskPerson) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}) {
			t.Errorf("%s: people are not in name order: %+v", f.Topic, f.People)
		}
		if f.LeadID != "" && !slices.ContainsFunc(f.People, func(p resolve.RiskPerson) bool {
			return p.ID == f.LeadID
		}) {
			t.Errorf("%s: the lead %s is not among the people listed", f.Topic, f.LeadID)
		}
	}
	if listed == 0 || wide == 0 {
		t.Errorf("saw %d listed and %d wide findings, want some of each", listed, wide)
	}
}
