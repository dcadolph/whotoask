package resolve

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// newDirectoryIndex returns an index of two people on one team, the subjects they work on, and
// one channel.
func newDirectoryIndex() *index.Index {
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
	return ix
}

// TestBuildDirectory verifies the directory lists people, channels, teams,
// and topics with counts, sorted for browsing.
func TestBuildDirectory(t *testing.T) {
	t.Parallel()
	d := BuildDirectory(newDirectoryIndex())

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
	// A subject row says how many people are on record and how many still work
	// on it, and names no one.
	want := []DirectoryTopic{
		{Name: "billing", People: 2},
		{Name: "retries", People: 1},
	}
	if diff := cmp.Diff(want, d.Topics); diff != "" {
		t.Errorf("topics mismatch (-want +got):\n%s", diff)
	}
}

// TestDirectoryTopicRowsNameNoOne verifies a subject row carries only the subject and its
// counts, so no reader of the directory gets a list of subjects with a person beside each.
func TestDirectoryTopicRowsNameNoOne(t *testing.T) {
	t.Parallel()
	d := BuildDirectory(newDirectoryIndex())
	if len(d.Topics) == 0 {
		t.Fatal("the directory lists no subjects")
	}
	for _, row := range d.Topics {
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var keys map[string]any
		if err := json.Unmarshal(raw, &keys); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		want := []string{"active", "name", "people"}
		if diff := cmp.Diff(want, slices.Sorted(maps.Keys(keys))); diff != "" {
			t.Errorf("%s row keys mismatch (-want +got):\n%s", row.Name, diff)
		}
	}
}

// TestDirectoryPeopleRowsHoldNoSubjects checks a people row says who someone is
// and nothing about what they are on record for: its JSON holds exactly the
// keys below, so a subject list beside a name cannot come back unnoticed. Zoe
// is the only holder of retries and Cy has stopped working on ledger, and
// neither reading reaches their rows.
func TestDirectoryPeopleRowsHoldNoSubjects(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "zoe@x.com", Name: "Zoe Lang",
		Title: "Engineer", Team: "Billing", Org: "Payments", Manager: "al@x.com",
		Topics: []string{"billing", "retries"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Email: "al@x.com", Name: "Al Ono",
		Topics: []string{"billing"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Email: "cy@x.com", Name: "Cy Park",
		Account: model.AccountDeactivated, Topics: []string{"ledger"}, Source: "t",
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
		WantKeys: []string{"email", "id", "managerId", "name", "org", "team", "title"},
	}, { // Test 1: A bare row holds only who the person is.
		ID:       "al@x.com",
		WantKeys: []string{"email", "id", "name"},
	}, { // Test 2: A closed account carries the deactivated mark and nothing more.
		ID:       "cy@x.com",
		WantKeys: []string{"deactivated", "email", "id", "name"},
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

// TestDirectoryTeamRowsHoldNoSubjects checks a team row names the team and its
// size and nothing about what it works on: a team is a list of people and never
// an area. Its JSON holds exactly the keys below, so subjects summed from the
// members' records, or declared over a CODEOWNERS group, cannot come back
// unnoticed.
func TestDirectoryTeamRowsHoldNoSubjects(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "zoe@x.com", Name: "Zoe Lang",
		Team: "Billing", Org: "Payments", Topics: []string{"billing", "retries"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Email: "al@x.com", Name: "Al Ono",
		Team: "Billing", Org: "Payments", Topics: []string{"billing"}, Source: "t",
	}, {
		Kind: connector.KindPerson, Name: "@grafana/alerting-squad",
		PersonID: "codeowners:grafana/alerting-squad",
		Topics:   []string{"alerting", "silences"}, Source: "codeowners", Weight: 1,
	}})
	rows := make(map[string]DirectoryTeam)
	for _, team := range BuildDirectory(ix).Teams {
		rows[team.Name] = team
	}
	tests := []struct {
		Name     string
		WantKeys []string
	}{{ // Test 0: A team of record names itself, its org, and its size.
		Name:     "Billing",
		WantKeys: []string{"name", "org", "people"},
	}, { // Test 1: A CODEOWNERS group is marked as one, with no subjects.
		Name:     "@grafana/alerting-squad",
		WantKeys: []string{"group", "name", "people"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			row, ok := rows[test.Name]
			if !ok {
				t.Fatalf("no team row for %s", test.Name)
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
				t.Errorf("team row keys mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDirectoryRoutesSquadsToTeams covers the CODEOWNERS group owner: a
// @org/team handle is a team on the teams list, marked as a group with its
// membership unknown, and never a person on the people list.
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
}

// TestDirectoryActiveNeedsEvidence checks a topic row counts a holder as
// active only on recent work on that subject, and never counts a deactivated
// person as active.
func TestDirectoryActiveNeedsEvidence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantActive int
		Person     *model.Person
	}{{ // Test 0: No recent record claims nothing.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4},
		},
		WantActive: 0,
	}, { // Test 1: Recent elsewhere and not here is not active here.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4, "billing": 2},
			Recent: map[model.ID]float64{"billing": 1},
		},
		WantActive: 0,
	}, { // Test 2: Recent here reads as active.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann",
			Topics: map[model.ID]float64{"ledger": 4},
			Recent: map[model.ID]float64{"ledger": 1},
		},
		WantActive: 1,
	}, { // Test 3: A deactivated person is never active.
		Person: &model.Person{
			ID: "ann@x.com", Name: "Ann", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"ledger": 4},
			Recent: map[model.ID]float64{"ledger": 1},
		},
		WantActive: 0,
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
			for _, topic := range d.Topics {
				if topic.Name == "ledger" && topic.Active != test.WantActive {
					t.Errorf("ledger active = %d, want %d", topic.Active, test.WantActive)
				}
			}
		})
	}
}

// TestEveryListedSubjectAnswersToItsName checks asking for a subject by the
// name the directory lists it under names everyone the directory counts for it,
// whatever short form or marks it was written with.
func TestEveryListedSubjectAnswersToItsName(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "org-csv", Name: "Ann Vale", Email: "ann@x.com",
			Topics: []string{"tf", "js", "C++"}},
		{Kind: connector.KindPerson, Source: "org-csv", Name: "Bo Lind", Email: "bo@x.com",
			Topics: []string{"pg", "ml", "C#", "billing retries"}},
	})
	ix.Canonicalize()
	rows := BuildDirectory(ix).Topics
	if len(rows) != 7 {
		t.Fatalf("directory lists %+v, want seven subjects with C++ and C# apart", rows)
	}
	for _, row := range rows {
		asked := strings.ReplaceAll(row.Name, "-", " ")
		ans, err := NewKeyword(ix).Resolve(context.Background(), asked, 5)
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if len(ans.People) != row.People {
			t.Errorf("%q lists %d people and asking for it names %d", row.Name, row.People, len(ans.People))
		}
		if found := Search(ix, asked, 5); len(found) != row.People {
			t.Errorf("%q lists %d people and searching for it finds %d", row.Name, row.People, len(found))
		}
	}
	if found := Search(ix, "C++", 5); len(found) != 1 || found[0].Name != "Ann Vale" {
		t.Errorf("searching C++ finds %+v, want Ann Vale", found)
	}
}
