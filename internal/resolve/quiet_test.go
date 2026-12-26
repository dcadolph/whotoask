package resolve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
)

// TestEveryViewReadsOneQuietRule checks ask, risk, area coverage, and the
// directory agree on who has stopped working on a subject: nobody whose newest
// work is recent in any source, nobody a source holds without a date, and
// everybody whose dated work has all aged out, including somebody who stopped
// entirely.
func TestEveryViewReadsOneQuietRule(t *testing.T) {
	t.Parallel()
	now := time.Now()
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "git", Name: "Ann Vale", Email: "ann@x.com",
			Topics: []string{"ledger", "search"}, RecentTopics: []string{"ledger"}, Time: day(1),
			TopicTimes: connector.TopicTimes{"ledger": day(1), "search": day(300)}},
		{Kind: connector.KindPerson, Source: "jira", Name: "Ann Vale", Email: "ann@x.com",
			Topics: []string{"billing"}, Time: day(1), TopicTimes: connector.TopicTimes{"billing": day(1)}},
		{Kind: connector.KindPerson, Source: "pagerduty", Name: "Ann Vale", Email: "ann@x.com",
			Topics: []string{"checkout"}},
		{Kind: connector.KindPerson, Source: "git", Name: "Vic Old", Email: "vic@x.com",
			Topics: []string{"infra"}, Time: day(300), TopicTimes: connector.TopicTimes{"infra": day(300)}},
	})
	ix.Canonicalize()

	const said = "no recent activity on record"
	risks := make(map[string]TopicRisk)
	for _, r := range Risk(ix, 0) {
		risks[r.Topic] = r
	}
	active := make(map[string]int)
	for _, row := range BuildDirectory(ix).Topics {
		active[row.Name] = row.Active
	}
	tests := []struct {
		Subject    string
		WantQuiet  bool
		WantActive int
	}{ // Test 0: Recent in git.
		{Subject: "ledger", WantActive: 1},
		// Test 1: Recent in Jira alone.
		{Subject: "billing", WantActive: 1},
		// Test 2: Held today with no date, which is not known to be recent.
		{Subject: "checkout"},
		// Test 3: Stopped here and still working elsewhere.
		{Subject: "search", WantQuiet: true},
		// Test 4: Stopped entirely.
		{Subject: "infra", WantQuiet: true},
	}
	for _, test := range tests {
		t.Run(test.Subject, func(t *testing.T) {
			t.Parallel()
			ans, err := NewKeyword(ix).Resolve(context.Background(), test.Subject, 5)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			raw, err := json.Marshal(ans.View(test.Subject))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(raw), said); got != test.WantQuiet {
				t.Errorf("ask says no recent activity = %t, want %t: %s", got, test.WantQuiet, raw)
			}
			r := risks[test.Subject]
			if got := r.LeadQuiet(); got != test.WantQuiet {
				t.Errorf("risk lead quiet = %t, want %t", got, test.WantQuiet)
			}
			if len(r.People) != 1 || r.People[0].Quiet != test.WantQuiet {
				t.Errorf("risk people = %+v, want one with quiet %t", r.People, test.WantQuiet)
			}
			on := OnRecord(ix, r)
			if len(on) != 1 || strings.Contains(strings.Join(on[0].Reasons, " "), said) != test.WantQuiet {
				t.Errorf("area people = %+v, want one with no recent activity said: %t", on, test.WantQuiet)
			}
			if got := active[test.Subject]; got != test.WantActive {
				t.Errorf("directory counts %d active, want %d", got, test.WantActive)
			}
		})
	}
}
