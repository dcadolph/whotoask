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

// TestCoverage checks an area gathers its subjects by name, folded name,
// folder, and subfolder, files them under headings, orders them, and counts
// them so the counts add up to the subjects listed.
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
		{Topic: "services", Active: 1, Cover: []RiskExpert{ann}},
		{Topic: "webhooks", Active: 3},
	}
	folders := map[string][]string{
		"payments": {"services/payments"},
		"refunds":  {"services/payments/refunds"},
		"ledger":   {"services/ledger"},
		"services": {"services"},
		"search":   {"lib/search.v2"},
		"webhooks": {
			"platform/webhooks", "services/payments/hooks/webhooks", "services/payments/webhooks",
		},
	}
	refunds := AreaSubject{Subject: "refunds", Heading: HeadingNone, Closed: 2}
	annActive := []AreaPerson{{ID: "ann", Name: "Ann"}}
	ledger := AreaSubject{
		Subject: "ledger", Heading: HeadingOne, Closed: 1, Active: []AreaPerson{{ID: "bo", Name: "Bo"}},
	}
	payments := AreaSubject{Subject: "payments", Heading: HeadingTwo, Active: []AreaPerson{
		{ID: "ann", Name: "Ann"}, {ID: "bo", Name: "Bo"},
	}}
	services := AreaSubject{Subject: "services", Heading: HeadingOne, Active: annActive}
	webhooks := AreaSubject{Subject: "webhooks", Heading: HeadingMore}
	search := AreaSubject{Subject: "search", Heading: HeadingOne, Active: annActive}
	in := func(s AreaSubject, folder string) AreaSubject {
		s.Folder = folder
		return s
	}
	tests := []struct {
		WantResult Area
		Folders    map[string][]string
		In         []string
	}{{ // Test 0: Subjects, a folded name, a folder, a repeat, and a miss.
		In:      []string{"billing", "ledgers", "services/payments", "refunds", "payments", "nosuch"},
		Folders: map[string][]string{},
		WantResult: Area{
			Names:     []string{"billing", "ledgers", "services/payments", "refunds", "payments", "nosuch"},
			Unmatched: []string{"nosuch"},
			Counts:    AreaCounts{None: 1, One: 1, Two: 1, More: 1},
			Subjects: []AreaSubject{
				refunds, ledger, payments, {Subject: "billing", Heading: HeadingMore},
			},
		},
	}, { // Test 1: Nothing matches.
		In:      []string{"nosuch"},
		Folders: folders,
		WantResult: Area{
			Names: []string{"nosuch"}, Unmatched: []string{"nosuch"}, Subjects: []AreaSubject{},
		},
	}, { // Test 2: A folder takes in its subfolders and not its neighbors or the folder above.
		In:      []string{"services/payments"},
		Folders: folders,
		WantResult: Area{
			Names:  []string{"services/payments"},
			Counts: AreaCounts{None: 1, Two: 1, More: 1},
			Subjects: []AreaSubject{
				in(refunds, "services/payments/refunds"), payments,
				in(webhooks, "services/payments/webhooks"),
			},
		},
	}, { // Test 3: An index with no folder record gives the last-folder answer and says so.
		In: []string{"services/payments"},
		WantResult: Area{
			Names: []string{"services/payments"}, Counts: AreaCounts{Two: 1},
			Subjects: []AreaSubject{payments}, NoFolderRecord: true,
		},
	}, { // Test 4: A top folder takes in everything beneath it, itself by name.
		In:      []string{"services"},
		Folders: folders,
		WantResult: Area{
			Names:  []string{"services"},
			Counts: AreaCounts{None: 1, One: 2, Two: 1, More: 1},
			Subjects: []AreaSubject{
				in(refunds, "services/payments/refunds"), in(ledger, "services/ledger"), services,
				in(payments, "services/payments"), in(webhooks, "services/payments/webhooks"),
			},
		},
	}, { // Test 5: A match by name outranks a folder, and case and slashes do not matter.
		In:      []string{"/Services/Payments/", "refunds"},
		Folders: folders,
		WantResult: Area{
			Names:  []string{"/Services/Payments/", "refunds"},
			Counts: AreaCounts{None: 1, Two: 1, More: 1},
			Subjects: []AreaSubject{
				refunds, payments, in(webhooks, "services/payments/webhooks"),
			},
		},
	}, { // Test 6: A folder recorded for a subject under another name takes it in.
		In:      []string{"lib/search.v2"},
		Folders: folders,
		WantResult: Area{
			Names: []string{"lib/search.v2"}, Counts: AreaCounts{One: 1},
			Subjects: []AreaSubject{in(search, "lib/search.v2")},
		},
	}, { // Test 7: A name that only starts like a folder takes nothing in.
		In:      []string{"services/pay"},
		Folders: folders,
		WantResult: Area{
			Names: []string{"services/pay"}, Unmatched: []string{"services/pay"}, Subjects: []AreaSubject{},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Coverage(all, test.Folders, test.In)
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

// TestSubjectFolders checks each scored subject gathers the folders of every
// name folded into it, and that an index holding git with no folder record
// reads as having none.
func TestSubjectFolders(t *testing.T) {
	t.Parallel()
	topic := func(name string, folders ...string) connector.Record {
		return connector.Record{Kind: connector.KindTopic, Source: "git", Name: name, Folders: folders}
	}
	held := func(name, topic string) connector.Record {
		r := person(name, topic, model.AccountActive)
		r.Source = "git"
		return r
	}
	tests := []struct {
		WantResult map[string][]string
		Folded     map[string][]string
		In         []connector.Record
	}{{ // Test 0: A subject and a name folded into it bring their folders together.
		In: []connector.Record{
			held("ann", "refunds"), held("bo", "refund"),
			topic("refunds", "services/payments/refunds"), topic("refund", "legacy/refund"),
		},
		Folded:     map[string][]string{"refunds": {"refund"}},
		WantResult: map[string][]string{"refunds": {"legacy/refund", "services/payments/refunds"}},
	}, { // Test 1: A git index with no folder record has none.
		In:         []connector.Record{held("ann", "refunds")},
		WantResult: nil,
	}, { // Test 2: An index with no source that reads folders has an empty record.
		In:         []connector.Record{person("ann", "refunds", model.AccountActive)},
		WantResult: map[string][]string{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := index.New()
			ix.Build(test.In)
			var all []TopicRisk
			for _, name := range []string{"refunds", "nosuch"} {
				all = append(all, TopicRisk{Topic: name, Includes: test.Folded[name]})
			}
			got := SubjectFolders(ix, all)
			if (got == nil) != (test.WantResult == nil) {
				t.Fatalf("SubjectFolders nil = %v, want nil = %v", got == nil, test.WantResult == nil)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAreaChoices checks every scored subject and every recorded folder is a
// choice once, marked, in name order.
func TestAreaChoices(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Folders    map[string][]string
		WantResult []AreaChoice
		In         []TopicRisk
	}{{ // Test 0: Subjects and their folders interleave by name, and a shared folder is listed once.
		In: []TopicRisk{{Topic: "ledger"}, {Topic: "Billing"}, {Topic: "payments"}},
		Folders: map[string][]string{
			"payments": {"services/payments", "legacy"},
			"ledger":   {"legacy"},
		},
		WantResult: []AreaChoice{
			{Name: "Billing", Kind: AreaKindSubject},
			{Name: "ledger", Kind: AreaKindSubject},
			{Name: "legacy", Kind: AreaKindFolder},
			{Name: "payments", Kind: AreaKindSubject},
			{Name: "services/payments", Kind: AreaKindFolder},
		},
	}, { // Test 1: A name that is a subject and a folder is listed as each, subject first.
		In:      []TopicRisk{{Topic: "payments"}},
		Folders: map[string][]string{"payments": {"payments"}},
		WantResult: []AreaChoice{
			{Name: "payments", Kind: AreaKindSubject}, {Name: "payments", Kind: AreaKindFolder},
		},
	}, { // Test 2: No folder record lists the subjects alone.
		In:         []TopicRisk{{Topic: "payments"}},
		WantResult: []AreaChoice{{Name: "payments", Kind: AreaKindSubject}},
	}, { // Test 3: Nothing scored, nothing to choose.
		WantResult: []AreaChoice{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, AreaChoices(test.In, test.Folders)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestOnRecord checks a subject lists everyone Risk counts for it, open and
// closed, through every name folded into it, in name order with a reason each
// and no team, and says when a share is declared or work has stopped.
func TestOnRecord(t *testing.T) {
	t.Parallel()
	quiet := person("cy", "billing", model.AccountActive)
	quiet.RecentTopics = []string{"ledger"}
	quiet.Topics = append(quiet.Topics, "ledger")
	ix := index.New()
	ix.Build([]connector.Record{
		person("Bo", "billing", model.AccountActive),
		person("ann", "billing", model.AccountDeactivated),
		quiet,
		{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "Dee", Email: "dee@x.com",
			Topics: []string{"billing"}},
		{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "@acme/pay-squad",
			PersonID: "codeowners:acme/pay-squad", Topics: []string{"billing"}},
		person("eve", "ledger", model.AccountActive),
	})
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
	got := OnRecord(ix, billing)
	want := []SubjectPerson{
		{ID: "slack:ann", Name: "ann", Deactivated: true, Reasons: []string{"billing (topic)"}},
		{ID: "slack:bo", Name: "Bo", Reasons: []string{"billing (topic)"}},
		{ID: "slack:cy", Name: "cy", Reasons: []string{"billing (topic, no recent activity on record)"}},
		{ID: "dee@x.com", Name: "Dee", Reasons: []string{"billing (topic, declared by a source of record)"}},
	}
	opt := cmpopts.IgnoreFields(SubjectPerson{}, "ID")
	if diff := cmp.Diff(want, got, opt); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
	active := 0
	for _, p := range got {
		if !p.Deactivated {
			active++
		}
	}
	if active != billing.Active || len(got)-active != billing.Closed {
		t.Errorf("on record %d active %d closed, risk counts %d and %d", active, len(got)-active,
			billing.Active, billing.Closed)
	}
	folded := TopicRisk{Topic: "billing", Includes: []string{"ledger"}}
	names := make([]string, 0, 5)
	for _, p := range OnRecord(ix, folded) {
		names = append(names, p.Name)
		if p.Name == "cy" {
			if diff := cmp.Diff([]string{"billing (topic, no recent activity on record)", "ledger (topic)"},
				p.Reasons); diff != "" {
				t.Errorf("cy reasons mismatch (-want +got):\n%s", diff)
			}
		}
	}
	if diff := cmp.Diff([]string{"ann", "Bo", "cy", "Dee", "eve"}, names); diff != "" {
		t.Errorf("folded names mismatch (-want +got):\n%s", diff)
	}
}
