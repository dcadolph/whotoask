package resolve

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestRisk checks concentration scoring flags a sole-expert topic as critical,
// a shared topic as elevated, and that Departure lists what leaves with a person.
func TestRisk(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Ruth", Email: "ruth@x.com", Topics: []string{"auth", "secrets"}, Source: "t"},
		{Kind: connector.KindPerson, Name: "Ann", Email: "ann@x.com", Topics: []string{"billing"}, Source: "t"},
		{Kind: connector.KindPerson, Name: "Bob", Email: "bob@x.com", Topics: []string{"billing"}, Source: "t"},
	})
	ix.Canonicalize()

	byTopic := make(map[string]TopicRisk)
	for _, r := range Risk(ix, 0) {
		byTopic[r.Topic] = r
	}
	if a := byTopic["auth"]; a.Level != "critical" || a.BusFactor != 1 {
		t.Errorf("auth = %+v, want critical bus factor 1", a)
	}
	if b := byTopic["billing"]; b.Level != "elevated" || b.BusFactor != 2 {
		t.Errorf("billing = %+v, want elevated bus factor 2", b)
	}

	imp := Departure(ix, "ruth")
	if !slices.Equal(imp.Sole, []string{"auth", "secrets"}) {
		t.Errorf("Ruth sole topics = %v, want [auth secrets]", imp.Sole)
	}
	if none := Departure(ix, "nobodyxyz"); none.Person != "" {
		t.Errorf("unmatched query resolved to %q, want empty", none.Person)
	}
}

// TestSoleHolder checks who a subject rests on alone is read from who is on
// record, with closed accounts not counted as cover and a list cut at
// expertsShown unable to say.
func TestSoleHolder(t *testing.T) {
	t.Parallel()
	ann := RiskExpert{ID: "ann", Name: "Ann"}
	bob := RiskExpert{ID: "bob", Name: "Bob"}
	gone := RiskExpert{ID: "gone", Name: "Gone", Deactivated: true}
	tests := []struct {
		Experts    []RiskExpert
		WantHolder string
		WantOK     bool
	}{{ // Test 0: One person on record, with no lead needed.
		Experts: []RiskExpert{ann}, WantHolder: "ann", WantOK: true,
	}, { // Test 1: Two active people is not sole.
		Experts: []RiskExpert{ann, bob}, WantOK: false,
	}, { // Test 2: The only other person has a closed account.
		Experts: []RiskExpert{gone, ann}, WantHolder: "ann", WantOK: true,
	}, { // Test 3: A lone deactivated person still holds it alone.
		Experts: []RiskExpert{gone}, WantHolder: "gone", WantOK: true,
	}, { // Test 4: More than one person, all deactivated, nobody holds it alone.
		Experts: []RiskExpert{gone, {ID: "gone2", Deactivated: true}}, WantOK: false,
	}, { // Test 5: A full list may hide active people past the cut.
		Experts: []RiskExpert{ann, gone, gone, gone, gone}, WantOK: false,
	}, { // Test 6: Nobody on record.
		WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := TopicRisk{Experts: test.Experts}.SoleHolder()
			if ok != test.WantOK || (ok && got.ID != test.WantHolder) {
				t.Errorf("SoleHolder = %q, %v; want %q, %v", got.ID, ok, test.WantHolder, test.WantOK)
			}
		})
	}
}

// TestDepartureReadsWhoIsOnRecord checks a subject named only by a source of
// record, which has no lead, still counts as resting on its one person, and
// that a share with no work behind it is marked declared.
func TestDepartureReadsWhoIsOnRecord(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Pam", Email: "pam@x.com", Topics: []string{"support"}, Source: "org-csv"},
		{Kind: connector.KindPerson, Name: "Dee", Email: "dee@x.com", Topics: []string{"billing"}, Source: "codeowners"},
		{Kind: connector.KindPerson, Name: "Sam", Email: "sam@x.com",
			Topics: []string{"billing", "billing", "billing", "billing"}, Source: "git"},
	})
	ix.Canonicalize()

	byTopic := make(map[string]TopicRisk)
	for _, r := range Risk(ix, 0) {
		byTopic[r.Topic] = r
	}
	if s := byTopic["support"]; s.Lead != "" || len(s.Experts) != 1 {
		t.Fatalf("support = %+v, want one person on record and no lead", s)
	}
	if got := Departure(ix, "pam@x.com").Sole; !slices.Equal(got, []string{"support"}) {
		t.Errorf("Pam sole = %v, want [support]", got)
	}
	declared := make(map[string]bool)
	for _, e := range byTopic["billing"].Experts {
		declared[e.Name] = e.Declared
	}
	if diff := cmp.Diff(map[string]bool{"Dee": true, "Sam": false}, declared); diff != "" {
		t.Errorf("declared mismatch (-want +got):\n%s", diff)
	}
}

// TestDepartureRefusesAmbiguousNames checks a query matching several people
// hands back every candidate instead of picking the lowest id, while a full
// name, an email, or a unique fragment still resolves.
func TestDepartureRefusesAmbiguousNames(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Stan Lewis", Email: "lewis@x.com", Topics: []string{"kafka"}, Source: "git"},
		{Kind: connector.KindPerson, Name: "Stan Gibb", Email: "gibb@x.com", Topics: []string{"search"}, Source: "git"},
	})
	ix.Canonicalize()
	tests := []struct {
		Query          string
		WantPerson     string
		WantCandidates int
	}{{ // Test 0: A shared first name is ambiguous.
		Query: "stan", WantCandidates: 2,
	}, { // Test 1: A full name names one person.
		Query: "Stan Lewis", WantPerson: "lewis@x.com",
	}, { // Test 2: An email names one person.
		Query: "gibb@x.com", WantPerson: "gibb@x.com",
	}, { // Test 3: A unique fragment names one person.
		Query: "gibb", WantPerson: "gibb@x.com",
	}, { // Test 4: No match names nobody and lists nobody.
		Query: "nobodyxyz",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			imp := Departure(ix, test.Query)
			if imp.Person != test.WantPerson || len(imp.Candidates) != test.WantCandidates {
				t.Errorf("Departure(%q) = person %q, %d candidates; want %q, %d",
					test.Query, imp.Person, len(imp.Candidates), test.WantPerson, test.WantCandidates)
			}
		})
	}
}

// listedRiskIndex builds a graph whose subjects cover each way a subject's
// people are listed: a mix of work, a closed account, a declared person, and a
// team, a subject only a source of record names, five people, and six.
func listedRiskIndex() *index.Index {
	ix := index.New()
	ix.Graph.Topics = map[model.ID]*model.Topic{
		"ledger":  {ID: "ledger", Name: "ledger", Curated: true},
		"support": {ID: "support", Name: "support", Curated: true},
		"five":    {ID: "five", Name: "five", Curated: true},
		"wide":    {ID: "wide", Name: "wide", Curated: true},
	}
	ix.Graph.People = map[model.ID]*model.Person{
		"zed@x.com": {ID: "zed@x.com", Name: "Zed", Topics: map[model.ID]float64{"ledger": 40}},
		"ada@x.com": {ID: "ada@x.com", Name: "ada", Topics: map[model.ID]float64{"ledger": 5}},
		"bo@x.com": {
			ID: "bo@x.com", Name: "Bo", Account: model.AccountDeactivated,
			Topics: map[model.ID]float64{"ledger": 3},
		},
		"dee@x.com": {
			ID: "dee@x.com", Name: "Dee",
			Topics: map[model.ID]float64{"ledger": 2}, Stated: map[model.ID]float64{"ledger": 2},
		},
		"codeowners:acme/ledger": {
			ID: "codeowners:acme/ledger", Name: "@acme/ledger",
			Topics: map[model.ID]float64{"ledger": 1},
		},
		"pam@x.com": {
			ID: "pam@x.com", Name: "Pam",
			Topics: map[model.ID]float64{"support": 1}, Stated: map[model.ID]float64{"support": 1},
		},
	}
	// The weights run out of name order, so a list in share order and a list
	// in name order differ.
	for name, w := range map[string]float64{"Ann": 1, "Ben": 5, "Cal": 3, "Dot": 9, "Eli": 7} {
		id := model.ID(strings.ToLower(name) + "@x.com")
		ix.Graph.People[id] = &model.Person{
			ID: id, Name: name, Topics: map[model.ID]float64{"five": w, "wide": w},
		}
	}
	ix.Graph.People["fay@x.com"] = &model.Person{
		ID: "fay@x.com", Name: "Fay", Topics: map[model.ID]float64{"wide": 2},
	}
	ix.Canonicalize()
	return ix
}

// TestRiskListsPeopleByName verifies a subject's people are listed by name and
// never by share, that a person only a source of record names stands apart
// from the people with work, that a team is never listed, and that a subject
// with more than five people named lists nobody and keeps its count and lead.
func TestRiskListsPeopleByName(t *testing.T) {
	t.Parallel()
	byTopic := map[string]TopicRisk{}
	for _, r := range Risk(listedRiskIndex(), 0) {
		byTopic[r.Topic] = r
	}
	five := []RiskPerson{
		{ID: "ann@x.com", Name: "Ann"}, {ID: "ben@x.com", Name: "Ben"}, {ID: "cal@x.com", Name: "Cal"},
		{ID: "dot@x.com", Name: "Dot"}, {ID: "eli@x.com", Name: "Eli"},
	}
	tests := []struct {
		Topic        string
		WantPeople   []RiskPerson
		WantDeclared []RiskPerson
		WantLead     string
		WantNamed    int
	}{{ // Test 0: The heaviest person is listed last when the alphabet puts them last.
		Topic: "ledger",
		WantPeople: []RiskPerson{
			{ID: "ada@x.com", Name: "ada"},
			{ID: "bo@x.com", Name: "Bo", Quiet: true, Deactivated: true},
			{ID: "zed@x.com", Name: "Zed"},
		},
		WantDeclared: []RiskPerson{{ID: "dee@x.com", Name: "Dee"}},
		WantLead:     "Zed", WantNamed: 4,
	}, { // Test 1: A subject only a source of record names lists nobody with work.
		Topic:        "support",
		WantDeclared: []RiskPerson{{ID: "pam@x.com", Name: "Pam"}},
		WantNamed:    1,
	}, { // Test 2: Five named people are all listed.
		Topic: "five", WantPeople: five, WantLead: "Dot", WantNamed: 5,
	}, { // Test 3: Six named people list nobody and keep the count and the lead.
		Topic: "wide", WantLead: "Dot", WantNamed: 6,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, ok := byTopic[test.Topic]
			if !ok {
				t.Fatalf("%s was not scored", test.Topic)
			}
			if diff := cmp.Diff(test.WantPeople, got.People, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("people mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantDeclared, got.Declared, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("declared mismatch (-want +got):\n%s", diff)
			}
			if got.Lead != test.WantLead {
				t.Errorf("lead = %q, want %q", got.Lead, test.WantLead)
			}
			if got.People == nil {
				t.Error("people is nil, want an empty list so the JSON always carries the key")
			}
			if named := got.Active + got.Closed; named != test.WantNamed {
				t.Errorf("active+closed = %d, want %d", named, test.WantNamed)
			}
			for _, p := range slices.Concat(got.People, got.Declared) {
				if model.ID(p.ID).IsTeam() {
					t.Errorf("team %s is listed as a person", p.ID)
				}
			}
		})
	}
}

// jsonKeys returns every object key anywhere in a JSON document.
func jsonKeys(t *testing.T, raw []byte) map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	out := make(map[string]bool)
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				out[k] = true
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// TestRiskJSONCarriesNoShare verifies the serialized findings carry no share
// and no share-ordered list, and that a listed person is an id, a name, and
// two flags with no number beside them.
func TestRiskJSONCarriesNoShare(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(Risk(listedRiskIndex(), 0))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var doc []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	allowed := map[string]bool{"id": true, "name": true, "quiet": true, "deactivated": true}
	tests := []struct {
		Check func(t *testing.T)
	}{{ // Test 0: No key anywhere is share or experts.
		Check: func(t *testing.T) {
			keys := jsonKeys(t, raw)
			for _, k := range []string{"share", "experts"} {
				if keys[k] {
					t.Errorf("findings carry the key %q", k)
				}
			}
		},
	}, { // Test 1: A listed person holds only an id, a name, and flags, and no number.
		Check: func(t *testing.T) {
			seen := 0
			for _, finding := range doc {
				for _, list := range []string{"people", "declared"} {
					var entries []map[string]any
					if b, ok := finding[list]; ok {
						if err := json.Unmarshal(b, &entries); err != nil {
							t.Fatalf("unmarshal %s: %v", list, err)
						}
					}
					for _, e := range entries {
						seen++
						for k, v := range e {
							if !allowed[k] {
								t.Errorf("%s entry carries the key %q", list, k)
							}
							if _, isNum := v.(float64); isNum {
								t.Errorf("%s entry carries a number under %q", list, k)
							}
						}
					}
				}
			}
			if seen == 0 {
				t.Error("no listed person was found, so nothing was checked")
			}
		},
	}, { // Test 2: A subject with nobody who has work on record carries an empty people list.
		Check: func(t *testing.T) {
			for _, finding := range doc {
				if string(finding["topic"]) != `"support"` {
					continue
				}
				if got := string(finding["people"]); got != "[]" {
					t.Errorf("support people = %s, want []", got)
				}
				return
			}
			t.Error("support is missing")
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			test.Check(t)
		})
	}
}

// TestLeadDeactivated verifies the lead's closed account is read from the
// lead's own entry and from nobody else's.
func TestLeadDeactivated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         TopicRisk
		WantResult bool
	}{{ // Test 0: A lead with a closed account.
		In: TopicRisk{LeadID: "a", Experts: []RiskExpert{
			{ID: "b"}, {ID: "a", Deactivated: true},
		}},
		WantResult: true,
	}, { // Test 1: A lead with an open account beside a closed one.
		In: TopicRisk{LeadID: "a", Experts: []RiskExpert{
			{ID: "a"}, {ID: "b", Deactivated: true},
		}},
		WantResult: false,
	}, { // Test 2: A lead missing from the shortened list.
		In:         TopicRisk{LeadID: "a", Experts: []RiskExpert{{ID: "b", Deactivated: true}}},
		WantResult: false,
	}, { // Test 3: No lead.
		In:         TopicRisk{Experts: []RiskExpert{{ID: "b", Deactivated: true}}},
		WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.LeadDeactivated(); got != test.WantResult {
				t.Errorf("LeadDeactivated = %v, want %v", got, test.WantResult)
			}
		})
	}
}
