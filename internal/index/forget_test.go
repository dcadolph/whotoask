package index

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestForgetLeavesNoTraceInTheSavedFile is the test the privacy claim rests on.
//
// Forget resets the graph, the postings, and the reason text, and three things
// used to live outside all three and be persisted by name anyway: the person's
// embedding vector, keyed by their address; the join ledger, naming the alias,
// the canonical id, and the evidence for merging them; and the sole witness on
// a tie between two subjects, which was re-derived afterwards so the risk view
// went on naming a person who had been erased. The command's own words are
// "no trace of them", which has to mean the file on disk.
func TestForgetLeavesNoTraceInTheSavedFile(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Kim Doe", Email: "kim@corp.com",
			Topics: []string{"billing", "ledger", "invoices"}, Source: "git"},
		{Kind: connector.KindPerson, Name: "Kim Doe", Email: "kim.doe@personal.com",
			Topics: []string{"billing", "ledger", "invoices"}, Source: "git"},
		{Kind: connector.KindPerson, Name: "Ada Lane", Email: "ada@corp.com",
			Topics: []string{"billing"}, Source: "git"},
		{Kind: connector.KindChannel, Name: "payments", Source: "slack",
			Members: []string{"kim+tag@corp.com", "ada@corp.com"}},
		{Kind: connector.KindTopic, Name: "billing", Source: "git", Links: []connector.TopicLink{
			{To: "ledger", Weight: 0.4, Witnesses: 1, Sole: "kim@corp.com"},
		}},
	})
	ix.AutoJoin()
	ix.Canonicalize()

	// An embedding, the way an --embed install holds one.
	var target model.ID
	for id, p := range ix.Graph.People {
		if strings.EqualFold(p.Name, "Kim Doe") {
			target = id
		}
	}
	if target == "" {
		t.Fatal("the fixture person is not in the graph")
	}
	ix.personVecs[target] = []float32{0.1, 0.2, 0.3}
	if len(ix.Joins()) == 0 {
		t.Fatal("the fixture's two records did not join, so the ledger proves nothing")
	}

	ix.Forget(ix.Graph.People[target])

	if v, ok := ix.personVecs[target]; ok {
		t.Errorf("an embedding vector survived the purge under key %s: %v", target, v)
	}
	for _, j := range ix.Joins() {
		if strings.Contains(strings.ToLower(string(j.Alias)), "kim") ||
			strings.Contains(strings.ToLower(string(j.Canonical)), "kim") {
			t.Errorf("a join ledger entry survived naming the purged person: %+v", j)
		}
	}
	for _, recs := range ix.sources {
		for _, rec := range recs {
			for _, link := range rec.Links {
				if strings.Contains(strings.ToLower(link.Sole), "kim") {
					t.Errorf("a tie still names the purged person as its sole witness: %+v", link)
				}
			}
			for _, m := range rec.Members {
				if strings.Contains(strings.ToLower(m), "kim") {
					t.Errorf("a channel still lists the purged person: %q", m)
				}
			}
		}
	}
	// The tie itself is a fact about two subjects and survives; only the name
	// attached to it goes.
	kept := false
	for _, recs := range ix.sources {
		for _, rec := range recs {
			if rec.Kind == connector.KindTopic && len(rec.Links) > 0 {
				kept = true
			}
		}
	}
	if !kept {
		t.Error("the tie between the subjects was dropped along with the name on it")
	}
	if _, ok := ix.Graph.People[target]; ok {
		t.Error("the person is still in the graph")
	}
}

// TestExcludeRecordsClearsAManagerGivenByName verifies a manager column that holds
// a claimed full name is cleared, that a name another person on record also goes by
// is left alone, and that a name of one word is never enough.
func TestExcludeRecordsClearsAManagerGivenByName(t *testing.T) {
	t.Parallel()
	claimed := map[string]bool{"jane@x.com": true, NameKey("Jane Roe"): true, "name:kim": true}
	tests := []struct {
		Manager  string
		Namesake bool
		Want     string
	}{{ // Test 0: The claimed name, spelled with other spacing and case.
		Manager: " jane  ROE ", Want: "",
	}, { // Test 1: Somebody else's name.
		Manager: "Ann Lee", Want: "Ann Lee",
	}, { // Test 2: The claimed name, while another Jane Roe is on record.
		Manager: "Jane Roe", Namesake: true, Want: "Jane Roe",
	}, { // Test 3: One word can be anybody.
		Manager: "Kim", Want: "Kim",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			recs := []connector.Record{
				{Kind: connector.KindPerson, Name: "Jane Roe", Email: "jane@x.com", Source: "s"},
				{Kind: connector.KindPerson, Name: "Bob Marsh", Email: "bob@x.com", Manager: test.Manager, Source: "s"},
			}
			if test.Namesake {
				recs = append(recs, connector.Record{
					Kind: connector.KindPerson, Name: "Jane Roe", Email: "jane.two@x.com", Source: "s"})
			}
			got, _ := ExcludeRecords(recs, func(s string) bool { return claimed[s] })
			if got[0].Email != "bob@x.com" || got[0].Manager != test.Want {
				t.Errorf("bob's manager = %q, want %q", got[0].Manager, test.Want)
			}
		})
	}
}

// TestForgetNames verifies a person's names are every full name their own records
// give them, whichever of them the index shows, and never a single word.
func TestForgetNames(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Name: "Jane Roe", Email: "jane@x.com", Source: "org-csv"},
		{Kind: connector.KindPerson, Name: "Janey R. Roe", Email: "jane@x.com", Source: "slack"},
		{Kind: connector.KindPerson, Name: "jane", Email: "jane@x.com", Source: "git"},
		{Kind: connector.KindPerson, Name: "Ann Lee", Email: "ann@x.com", Source: "slack"},
	})
	got := ix.ForgetNames(ix.FindPerson("jane@x.com"))
	if diff := cmp.Diff([]string{"Jane Roe", "Janey R. Roe"}, got); diff != "" {
		t.Errorf("names mismatch (-want +got):\n%s", diff)
	}
}

// TestExcludeRecords verifies claimed person records are dropped, claimed
// mentions are stripped from the rest as a purge strips them, and the records
// passed in are left as they were.
func TestExcludeRecords(t *testing.T) {
	t.Parallel()
	in := func() []connector.Record {
		return []connector.Record{
			{Kind: connector.KindPerson, PersonID: "slack:u1", Email: "kim@corp.com", Source: "s"},
			{Kind: connector.KindPerson, Email: "other@corp.com", AltIDs: []string{"Kim+ci@corp.com"}, Source: "s"},
			{Kind: connector.KindPerson, Email: "ada@corp.com", Manager: "KIM@corp.com", Source: "s"},
			{Kind: connector.KindChannel, Name: "pay", Members: []string{"slack:U1", "ada@corp.com"}, Source: "s"},
			{Kind: connector.KindTopic, Name: "billing", Source: "s",
				Links: []connector.TopicLink{{To: "ledger", Witnesses: 1, Sole: "kim@corp.com"}}},
		}
	}
	claimed := map[string]bool{"slack:u1": true, "kim@corp.com": true}
	tests := []struct {
		Has         func(string) bool
		WantEmails  []string
		WantMembers []string
		WantSole    string
		WantManager string
		WantResult  ForgetResult
	}{{ // Test 0: A nil matcher keeps everything.
		WantEmails:  []string{"kim@corp.com", "other@corp.com", "ada@corp.com", "", ""},
		WantMembers: []string{"slack:U1", "ada@corp.com"}, WantSole: "kim@corp.com", WantManager: "KIM@corp.com",
	}, { // Test 1: Records and mentions under any claimed form go.
		Has:         func(s string) bool { return claimed[s] },
		WantEmails:  []string{"ada@corp.com", "", ""},
		WantMembers: []string{"ada@corp.com"},
		WantResult:  ForgetResult{Records: 2, Mentions: 3},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			recs := in()
			got, res := ExcludeRecords(recs, test.Has)
			if diff := cmp.Diff(in(), recs); diff != "" {
				t.Errorf("the records passed in changed (-before +after):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantResult, res); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
			var emails []string
			var members []string
			var sole, manager string
			for _, rec := range got {
				emails = append(emails, rec.Email)
				members = append(members, rec.Members...)
				if rec.Manager != "" {
					manager = rec.Manager
				}
				for _, l := range rec.Links {
					sole = l.Sole
				}
			}
			if diff := cmp.Diff(test.WantEmails, emails, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("kept records mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantMembers, members, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("members mismatch (-want +got):\n%s", diff)
			}
			if sole != test.WantSole || manager != test.WantManager {
				t.Errorf("sole %q manager %q, want %q and %q", sole, manager, test.WantSole, test.WantManager)
			}
		})
	}
}
