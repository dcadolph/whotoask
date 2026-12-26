package index

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestAnswerSaysWhenAnExpertHasMovedOn checks whotoask admits that the person it
// names has stopped working on the subject. Knowing something best is not the
// same as still being in it: on a real repository the leading expert of two
// subjects in five had already stopped touching them, and was less than half as
// likely to still hold the subject six months on. Sending somebody to ask them
// without saying so is how an answer goes quietly stale.
func TestAnswerSaysWhenAnExpertHasMovedOn(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Name: "Moved On", Email: "gone@x.com",
		Topics: []string{"zigbee", "zigbee"}, Source: "git",
		// Still active, just not here.
		RecentTopics: []string{"something-else"},
	}, {
		Kind: connector.KindPerson, Name: "Still In It", Email: "here@x.com",
		Topics: []string{"mqtt", "mqtt"}, RecentTopics: []string{"mqtt", "mqtt"}, Source: "git",
	}})
	ix.Canonicalize()

	find := func(query, who string) string {
		for _, m := range ix.Search(query, 5) {
			if m.Person != nil && m.Person.Name == who {
				return strings.Join(m.Reasons, " ")
			}
		}
		t.Fatalf("%s was not returned for %q", who, query)
		return ""
	}
	if got := find("zigbee", "Moved On"); !strings.Contains(got, "no recent activity on record") {
		t.Errorf("reasons = %q, want it to say they have stopped working on it", got)
	}
	if got := find("mqtt", "Still In It"); strings.Contains(got, "no recent activity on record") {
		t.Errorf("reasons = %q, want no such note for somebody still in it", got)
	}
}

// TestNoRecentRecordClaimsNothing checks a source that never said what was
// recent does not make everybody look like they have moved on. Most sources
// cannot say, and silence is not evidence of absence.
func TestNoRecentRecordClaimsNothing(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Name: "Unknown", Email: "u@x.com",
		Topics: []string{"kafka", "kafka"}, Source: "org-csv",
	}})
	ix.Canonicalize()
	for _, m := range ix.Search("kafka", 5) {
		if strings.Contains(strings.Join(m.Reasons, " "), "no recent activity on record") {
			t.Errorf("reasons = %v, want no claim when the source never said", m.Reasons)
		}
	}
}

// daysAgo returns the time n days before evalNow.
func daysAgo(n int) time.Time { return evalNow.AddDate(0, 0, -n) }

// worked returns one source's record of Ann, with each subject dated by how
// many days ago it was last worked on.
func worked(source string, days map[string]int) connector.Record {
	rec := connector.Record{
		Kind: connector.KindPerson, Name: "Ann Vale", Email: "ann@x.com", Source: source,
		TopicTimes: connector.TopicTimes{},
	}
	for top, n := range days {
		rec.Topics = append(rec.Topics, top)
		rec.TopicTimes[top] = daysAgo(n)
		if rec.TopicTimes[top].After(rec.Time) {
			rec.Time = rec.TopicTimes[top]
		}
	}
	slices.Sort(rec.Topics)
	return rec
}

// undated returns one source's record of Ann holding tops with no date.
func undated(source string, tops ...string) connector.Record {
	return connector.Record{
		Kind: connector.KindPerson, Name: "Ann Vale", Email: "ann@x.com", Source: source, Topics: tops,
	}
}

// TestNoRecentActivityNeedsEveryDateOld checks an answer says somebody's record
// on billing holds no recent activity only when every source that dates it
// dates it old and none holds it without a date.
func TestNoRecentActivityNeedsEveryDateOld(t *testing.T) {
	t.Parallel()
	weak := func(rec connector.Record) connector.Record {
		rec.Topics, rec.WeakTopics = nil, rec.Topics
		return rec
	}
	tests := []struct {
		Records []connector.Record
		Want    bool
	}{{ // Test 0: Recent work in one source, recent work elsewhere in another.
		Records: []connector.Record{worked("git", map[string]int{"ledger": 1}),
			worked("jira", map[string]int{"billing": 1})},
	}, { // Test 1: Undated work beside dated work elsewhere.
		Records: []connector.Record{worked("git", map[string]int{"ledger": 1}), undated("pagerduty", "billing")},
	}, { // Test 2: Stopped here, still working elsewhere.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300, "ledger": 1})},
		Want:    true,
	}, { // Test 3: Stopped entirely.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300})},
		Want:    true,
	}, { // Test 4: Old in one source and recent in another.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300}),
			worked("jira", map[string]int{"billing": 1})},
	}, { // Test 5: Old in both sources.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300}),
			worked("jira", map[string]int{"billing": 200})},
		Want: true,
	}, { // Test 6: Old in one source and undated in another.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300}), undated("pagerduty", "billing")},
	}, { // Test 7: A word of recent commit messages counts as recent work.
		Records: []connector.Record{weak(worked("git", map[string]int{"billing": 5})),
			{Kind: connector.KindPerson, Name: "Ann Vale", Email: "ann@x.com", Source: "github",
				Topics: []string{"ledger"}, RecentTopics: []string{"ledger"}}},
	}, { // Test 8: A subject with no date of its own takes the record's.
		Records: []connector.Record{{Kind: connector.KindPerson, Name: "Ann Vale", Email: "ann@x.com",
			Source: "json", Topics: []string{"billing"}, Time: daysAgo(300)}},
		Want: true,
	}, { // Test 9: A list of recent subjects says nothing about words mined from prose.
		Records: []connector.Record{{Kind: connector.KindPerson, Name: "Ann Vale", Email: "ann@x.com",
			Source: "matters", Topics: []string{"ledger"}, RecentTopics: []string{"ledger"},
			WeakTopics: []string{"billing"}}},
	}, { // Test 10: Two spellings of one subject, one of them recent.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300, "Billing": 1})},
	}, { // Test 11: A wider subject that holds the word is recent.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300, "billing-retries": 1})},
	}, { // Test 12: Every subject that holds the word is old.
		Records: []connector.Record{worked("git", map[string]int{"billing": 300, "billing-retries": 200, "ledger": 1})},
		Want:    true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			// The order sources arrive in decides nothing, so both are tried, and
			// so are the two halves of one person joined after the fact.
			for _, order := range []string{"as given", "reversed", "joined later"} {
				records := slices.Clone(test.Records)
				ix := New(WithNow(func() time.Time { return evalNow }))
				switch order {
				case "reversed":
					// Sources replay in name order, so the names swap instead.
					for i := range records {
						records[i].Source = fmt.Sprintf("source-%d", len(records)-i)
					}
				case "joined later":
					for i := range records {
						records[i].Email = fmt.Sprintf("ann%d@x.com", i)
					}
				}
				ix.Build(records)
				if order == "joined later" {
					for i := 1; i < len(records); i++ {
						ix.Alias("ann0@x.com", model.ID(records[i].Email))
					}
				}
				ix.Canonicalize()
				got := ix.Search("billing", 5)
				if len(got) != 1 {
					t.Fatalf("%s: billing names %d people, want one", order, len(got))
				}
				reasons := strings.Join(got[0].Reasons, " ")
				if said := strings.Contains(reasons, "no recent activity on record"); said != test.Want {
					t.Errorf("%s: reasons = %q, want no recent activity said: %t", order, reasons, test.Want)
				}
			}
		})
	}
}

// TestIndexSavedWithoutQuietClaimsNothing checks an index saved before it
// recorded who has stopped working on what says nothing about it, and says it
// again once its own records are read back.
func TestIndexSavedWithoutQuietClaimsNothing(t *testing.T) {
	t.Parallel()
	now := WithNow(func() time.Time { return evalNow })
	path := filepath.Join(t.TempDir(), "index.json")
	ix := New(now)
	ix.Build([]connector.Record{worked("git", map[string]int{"billing": 300, "ledger": 1})})
	if err := ix.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	var graph model.Graph
	if err := json.Unmarshal(file["graph"], &graph); err != nil {
		t.Fatal(err)
	}
	graph.People["ann@x.com"].Quiet = nil
	if file["graph"], err = json.Marshal(graph); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file["graph"], []byte("Quiet")) {
		t.Fatal("the saved graph still names the field an older index lacks")
	}
	if raw, err = json.Marshal(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	old, err := Load(path, now)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	say := func() string { return strings.Join(old.Search("billing", 5)[0].Reasons, " ") }
	if got := say(); got != "billing (topic)" {
		t.Errorf("before a rebuild the reason is %q, want no claim about recent activity", got)
	}
	if err := old.LoadSources(path); err != nil {
		t.Fatalf("LoadSources: %v", err)
	}
	old.Add([]connector.Record{undated("pagerduty", "kafka")})
	if got := say(); got != "billing (topic, no recent activity on record)" {
		t.Errorf("after a rebuild the reason is %q, want it to say the work has stopped", got)
	}
}

// TestNoRecentActivityIsSaidForASynonym checks a subject found under another
// name says when the work on it has stopped, as one found by its own does.
func TestNoRecentActivityIsSaidForASynonym(t *testing.T) {
	t.Parallel()
	ix := New(WithNow(func() time.Time { return evalNow }))
	ix.Build([]connector.Record{worked("git", map[string]int{"payroll": 300})})
	ix.Canonicalize()
	want := `payroll (topic, no recent activity on record) for "salary"`
	got := ix.Search("salary", 5)
	if len(got) != 1 || !slices.Contains(got[0].Reasons, want) {
		t.Errorf("salary = %+v, want one person with the reason %s", got, want)
	}
}
