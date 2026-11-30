package resolve

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestBuildDirectory verifies the directory lists people, channels, teams,
// and topics with counts, sorted for browsing.
func TestBuildDirectory(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "zoe@x.com", Name: "Zoe Lang",
		Title: "Engineer", Team: "Billing", Org: "Payments",
		Topics: []string{"billing", "retries"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Email: "al@x.com", Name: "Al Ono",
		Team: "Billing", Org: "Payments", Topics: []string{"billing"}, Source: "t",
	}, {
		Kind: connector.KindChannel, Name: "pay-help", Title: "billing questions",
		Members: []string{"zoe@x.com"}, Source: "t",
	}})

	d := BuildDirectory(ix)

	if len(d.People) != 2 || d.People[0].Name != "Al Ono" || d.People[1].Name != "Zoe Lang" {
		t.Errorf("people = %+v, want Al then Zoe by name", d.People)
	}
	if d.People[1].Team != "Billing" || d.People[1].Org != "Payments" || d.People[1].Title != "Engineer" {
		t.Errorf("zoe row = %+v", d.People[1])
	}
	if len(d.Channels) != 1 || d.Channels[0].Name != "pay-help" || d.Channels[0].Members != 1 {
		t.Errorf("channels = %+v", d.Channels)
	}
	if len(d.Teams) != 1 || d.Teams[0].Name != "Billing" ||
		d.Teams[0].People != 2 || d.Teams[0].Org != "Payments" {
		t.Errorf("teams = %+v", d.Teams)
	}
	// A subject row says who holds the most of it, so the list answers without
	// another click, and how many still work on it, so a subject several people
	// know and nobody touches is visible rather than hidden behind a headcount.
	want := []DirectoryTopic{
		{Name: "billing", People: 2, Lead: "Al Ono"},
		{Name: "retries", People: 1, Lead: "Zoe Lang"},
	}
	if diff := cmp.Diff(want, d.Topics); diff != "" {
		t.Errorf("topics mismatch (-want +got):\n%s", diff)
	}
}

// TestDirectoryPeopleRowsHoldNoSubjects checks a people row says who someone is
// and nothing about what they are on record for: its JSON holds exactly the
// keys below, so a subject list beside a name cannot come back unnoticed.
func TestDirectoryPeopleRowsHoldNoSubjects(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "zoe@x.com", Name: "Zoe Lang",
		Title: "Engineer", Team: "Billing", Org: "Payments",
		Topics: []string{"billing", "retries"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Email: "al@x.com", Name: "Al Ono",
		Topics: []string{"billing"}, Source: "t",
	}})
	rows := make(map[string]DirectoryPerson)
	for _, p := range BuildDirectory(ix).People {
		rows[p.ID] = p
	}
	tests := []struct {
		ID       string
		WantKeys []string
	}{{ // Test 0: A full row names the person, their title, team, and org.
		ID:       "zoe@x.com",
		WantKeys: []string{"alone", "email", "id", "name", "org", "team", "title"},
	}, { // Test 1: A bare row holds only who the person is.
		ID:       "al@x.com",
		WantKeys: []string{"email", "id", "name"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			row, ok := rows[test.ID]
			if !ok {
				t.Fatalf("no people row for %s", test.ID)
			}
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if diff := cmp.Diff(test.WantKeys, slices.Sorted(maps.Keys(got))); diff != "" {
				t.Errorf("people row keys mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDirectoryMarksWhoHoldsSomethingAlone checks each person carries the two
// readings that make an organization chart worth drawing: what nobody else
// holds, and what they have stopped touching.
//
// Reporting lines are the part every company already has. Whether a seat is the
// only one holding something is the part nobody can see, and it is what turns
// the chart from a directory into a risk view.
func TestDirectoryMarksWhoHoldsSomethingAlone(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Graph.Topics = map[model.ID]*model.Topic{
		"billing": {ID: "billing", Name: "billing", Curated: true},
		"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
	}
	ix.Graph.People = map[model.ID]*model.Person{
		"ada@x.com": {
			ID: "ada@x.com", Name: "Ada",
			// Ada alone holds ledger, and has stopped working on it.
			Topics: map[model.ID]float64{"billing": 5, "ledger": 4},
			Recent: map[model.ID]float64{"billing": 2},
		},
		"bo@x.com": {
			ID: "bo@x.com", Name: "Bo",
			Topics: map[model.ID]float64{"billing": 3, "search": 2},
			Recent: map[model.ID]float64{"billing": 3, "search": 2},
		},
		// Cy's account is closed, so Cy is no cover for Bo on search.
		"cy@x.com": {
			ID: "cy@x.com", Name: "Cy", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"search": 4},
		},
	}
	ix.Graph.Topics["search"] = &model.Topic{ID: "search", Name: "search", Curated: true}
	ix.Canonicalize()

	d := BuildDirectory(ix)
	byName := make(map[string]DirectoryPerson, len(d.People))
	for _, p := range d.People {
		byName[p.Name] = p
	}
	ada, bo := byName["Ada"], byName["Bo"]
	if diff := cmp.Diff([]string{"ledger"}, ada.Alone, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Ada alone (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"ledger"}, ada.Quiet, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Ada quiet (-want +got):\n%s", diff)
	}
	// Two people hold billing, so neither holds it alone. The only other
	// holder of search is deactivated, so Bo holds search alone and Cy does not.
	if diff := cmp.Diff([]string{"search"}, bo.Alone, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Bo alone (-want +got):\n%s", diff)
	}
	if cy := byName["Cy"]; len(cy.Alone) != 0 {
		t.Errorf("Cy alone = %v, want nothing: Bo is still active on search", cy.Alone)
	}
	if len(bo.Quiet) != 0 {
		t.Errorf("Bo quiet = %v, want nothing: Bo is still working on billing", bo.Quiet)
	}
}

// TestDirectoryRoutesSquadsToTeams covers the CODEOWNERS group owner: a
// @org/team handle is a team on the teams list, carrying the areas it was
// declared over, and never a person on the people list.
func TestDirectoryRoutesSquadsToTeams(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "zoe@x.com", Name: "Zoe Lang",
		Topics: []string{"billing"}, Source: "git",
	}, {
		Kind: connector.KindPerson, Name: "@grafana/alerting-squad",
		PersonID: "codeowners:grafana/alerting-squad",
		Topics:   []string{"alerting", "silences"}, Source: "codeowners", Weight: 1,
	}})

	d := BuildDirectory(ix)

	for _, p := range d.People {
		if strings.Contains(p.Name, "/") {
			t.Errorf("squad %q listed as a person", p.Name)
		}
	}
	var squad *DirectoryTeam
	for i := range d.Teams {
		if d.Teams[i].Name == "@grafana/alerting-squad" {
			squad = &d.Teams[i]
		}
	}
	if squad == nil {
		t.Fatalf("squad missing from teams: %+v", d.Teams)
		return
	}
	if squad.People != 0 || !squad.Group {
		t.Errorf("squad = %+v, want a group with membership 0 for unknown", *squad)
	}
	for _, topic := range d.Topics {
		if topic.Name == "alerting" || topic.Name == "silences" {
			t.Errorf("topic %q counted the squad as a person: %+v", topic.Name, topic)
		}
	}
	if len(squad.Topics) == 0 {
		t.Errorf("squad row carries no areas: %+v", squad)
	}
}

// TestDirectoryQuietAndActiveNeedEvidence checks the directory reads recency
// by the same rule as risk: a person whose sources never said what was recent
// is not called quiet, and a deactivated person is never counted as active.
func TestDirectoryQuietAndActiveNeedEvidence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantQuiet  []string
		WantActive int
		Person     *model.Person
	}{{ // Test 0: No recent record claims nothing either way.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4},
		},
		WantQuiet: nil, WantActive: 0,
	}, { // Test 1: Recent elsewhere and not here reads as quiet here.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4, "billing": 2},
			Recent: map[model.ID]float64{"billing": 1},
		},
		WantQuiet: []string{"ledger"}, WantActive: 0,
	}, { // Test 2: Recent here reads as active.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4},
			Recent: map[model.ID]float64{"ledger": 1},
		},
		WantQuiet: nil, WantActive: 1,
	}, { // Test 3: A deactivated person is quiet and never active.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"ledger": 4},
			Recent: map[model.ID]float64{"ledger": 1},
		},
		WantQuiet: []string{"ledger"}, WantActive: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := index.New()
			ix.Graph.Topics = map[model.ID]*model.Topic{
				"billing": {ID: "billing", Name: "billing", Curated: true},
				"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
			}
			ix.Graph.People = map[model.ID]*model.Person{test.Person.ID: test.Person}
			ix.Canonicalize()

			d := BuildDirectory(ix)
			if len(d.People) != 1 {
				t.Fatalf("people = %+v, want one", d.People)
			}
			if diff := cmp.Diff(test.WantQuiet, d.People[0].Quiet, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("quiet mismatch (-want +got):\n%s", diff)
			}
			for _, topic := range d.Topics {
				if topic.Name == "ledger" && topic.Active != test.WantActive {
					t.Errorf("ledger active = %d, want %d", topic.Active, test.WantActive)
				}
			}
		})
	}
}
