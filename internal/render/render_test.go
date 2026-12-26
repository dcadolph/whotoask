package render

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/eval"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/recall"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// update rewrites the golden files from the current output when set.
var update = flag.Bool("update", false, "Rewrite the golden files.")

// fixedTime is the one instant every time-dependent fixture field uses. It is
// a local time, as what is printed is, so the output is the same in any zone.
var fixedTime = time.Date(2026, time.March, 14, 15, 9, 26, 0, time.Local)

// goldenCase is one renderer run against a fixed input.
type goldenCase struct {
	// Name is the golden file stem.
	Name string
	// Render writes the output under test with the given style.
	Render func(io.Writer, Style)
}

// riskFixture is a scored risk view covering each kind of subject row: a lead
// who has gone quiet, a closed account beside a declared person, a subject too
// wide to list, and a subject with nobody on record. Experts is set only where
// the headline reads it through LeadQuiet.
func riskFixture() []resolve.TopicRisk {
	return []resolve.TopicRisk{
		{Topic: "billing", Level: "critical", Concentration: 0.95, BusFactor: 1,
			Includes: []string{"invoicing"}, Lead: "Kim Doe", LeadID: "kim", Active: 1,
			People:  []resolve.RiskPerson{{ID: "kim", Name: "Kim Doe", Quiet: true}},
			Experts: []resolve.RiskExpert{{ID: "kim", Name: "Kim Doe", Quiet: true}}},
		{Topic: "kafka", Level: "elevated", Concentration: 0.6, BusFactor: 2,
			Lead: "Lee Roe", LeadID: "lee", Active: 2, Closed: 1,
			People: []resolve.RiskPerson{
				{ID: "ann", Name: "Ann Gone", Quiet: true, Deactivated: true},
				{ID: "lee", Name: "Lee Roe"},
			},
			Declared: []resolve.RiskPerson{{ID: "dee", Name: "Dee Paper"}}},
		{Topic: "search", Level: "ok", Concentration: 0.2, BusFactor: 6,
			Lead: "Sam Poe", LeadID: "sam", Active: 11, Closed: 1,
			People:  []resolve.RiskPerson{},
			Experts: []resolve.RiskExpert{{ID: "sam", Name: "Sam Poe", Quiet: true}}},
		{Topic: "docs", Level: "ok", Concentration: 0, BusFactor: 4},
	}
}

// departureFixture is one person's departure view with a joined body of work,
// a subject they hold alone, and a subject they lead beside others.
func departureFixture() resolve.DepartureImpact {
	return resolve.DepartureImpact{
		Person: "github:kim", Name: "Kim Doe", Sole: []string{"billing"}, Top: []string{"kafka"},
		Regions: []resolve.Region{{Lead: "Kim Doe", Topics: []string{"billing", "invoicing"}}},
	}
}

// goldenCases lists every entry point with a populated and an empty input.
func goldenCases() []goldenCase {
	answer := resolve.JSONAnswer{
		Summary: "Talk to Kim Doe (Staff Engineer); ask in #payments.",
		People: []resolve.JSONPerson{
			{Name: "Kim Doe", Title: "Staff Engineer", Team: "Payments", Strength: 0.92,
				Reasons: []string{"commits to billing", "answers in #payments"}},
			{Name: "Lee Roe", Team: "Payments", Strength: 0.4, Reasons: []string{"mentioned in docs"}},
			{Name: "Sam Poe", Title: "Manager", Strength: 0.25, Reasons: []string{"billing (mention)"}},
		},
		Channels: []resolve.JSONChannel{
			{Name: "payments", URL: "https://chat.example.com/payments", Strength: 0.7,
				Reasons: []string{"active on billing"}},
			{Name: "billing-alerts", Strength: 0.2, Reasons: []string{"billing (mention)"}},
		},
	}
	directory := resolve.Directory{
		People: []resolve.DirectoryPerson{
			{Name: "Kim Doe", Title: "Staff Engineer", Team: "Payments", Org: "Finance"},
			{Name: "Lee Roe", Team: "Payments"},
		},
		Channels: []resolve.DirectoryChannel{
			{Name: "payments", Topic: "Payments chat", Members: 12},
			{Name: "ops", Members: 1},
			{Name: "Growth / General", Topic: "Growth chat", Members: 3, Archived: true},
		},
		Teams:  []resolve.DirectoryTeam{{Name: "Payments", People: 2}, {Name: "Sales", People: 1}},
		Topics: []resolve.DirectoryTopic{{Name: "billing", People: 2}, {Name: "kafka", People: 1}},
	}
	status := map[string]any{
		"people": 12, "teams": 3, "subjects": 40, "channels": 5,
		"built_at": fixedTime.Format(time.RFC3339), "age": "15m0s",
		"sources":                   map[string]int{"slack": 4, "github": 8},
		"encryption_key_configured": true,
		"embeddings":                false,
		"index":                     "/var/lib/whotoask/index.db",
	}
	recallAnswer := recall.Answer{
		Query: "vacation policy",
		Episodes: []recall.Episode{
			{Source: "slack", Kind: "thread", Place: "hr", When: fixedTime,
				People:    []recall.Person{{Name: "Kim Doe"}, {Email: "lee@example.com"}},
				Matched:   []string{"vacat"},
				Solution:  &recall.Solution{Summary: "Use the HR form.", Notes: []recall.Note{{Author: "Kim", Text: "Form is in the wiki."}}},
				Permalink: "https://chat.example.com/p/1", LinkMayHaveExpired: true},
			{Source: "github", Kind: "pr", Place: "repo", When: fixedTime,
				People: []recall.Person{{Name: "A"}, {Name: "B"}, {Name: "C"}, {Name: "D"}, {Name: "E"}}},
			{Source: "", Kind: "doc"},
		},
		Scope: recall.Scope{Note: "Searched 3 conversations."},
	}
	risk := riskFixture()
	departure := departureFixture()
	related := []resolve.TopicRelation{
		{Topic: "invoicing", Overlap: 0.8, Because: "same people on record", Together: 0.5},
		{Topic: "kafka-lag", Overlap: 0.3, Narrower: true, Because: "shared on-call",
			Spanned: 1, SoleName: "Kim Doe"},
		{Topic: "docs", Overlap: 0.1, Because: "one shared person"},
	}
	spans := []resolve.Span{
		{Topics: []string{"billing", "kafka"}, Person: "Kim Doe", Experts: 2},
		{Topics: []string{"a", "b", "c"}, Person: "Lee Roe", Experts: 3},
	}
	regions := []resolve.Region{{Lead: "Kim Doe", Topics: []string{"a", "b", "c", "d", "e", "f", "g", "h"}}}
	identity := IdentityView{Merges: 3, People: []IdentityPerson{
		{ID: "kim", Name: "Kim Doe", Email: "kim@example.com", Joins: []IdentityJoin{
			{Alias: "github:kim-doe", Confidence: 0.9, Reason: "unique name match"},
			{Alias: "slack:U1", Confidence: 0.5, Reason: "name and shared team"}}},
		{ID: "lee", Joins: []IdentityJoin{{Alias: "plain-alias", Confidence: 0, Reason: "guess"}}},
	}}
	unlinked := UnlinkedView{Unlinked: 2, Declared: 5, Owners: []UnlinkedOwner{
		{ID: "kim-doe", Owns: []string{"a", "b", "c", "d", "e", "f", "g"}},
		{ID: "lee-roe", Owns: []string{"x"}},
	}}
	ownership := resolve.OwnershipReport{Declared: 6, GroupOwned: 1, Silent: 1, Unworked: 1, Trailing: 1,
		Drift: []resolve.OwnerDrift{
			{Topic: "billing", Declared: []string{"kim-doe"}, Actual: "Lee Roe"},
			{Topic: "kafka", Declared: []string{"a", "b"}, Actual: "Sam Poe"},
		}}
	evalResult := eval.Result{
		Agreement: 0.5, Declared: 10, Held: 5, Silent: 1, Unworked: 2, Trailing: 2, Answerable: 8,
		Ranked: 0.625, People: 20, Records: 30, Joins: 4, Unlinked: 2, Topics: 50, Salient: 30,
		Ties: 12, Spans: 1, Regions: 1, Sources: []string{"github", "slack"},
	}
	changes := []eval.Change{
		{Name: "agreement", Before: 0.5, After: 0.6, Better: true, Scored: true},
		{Name: "ranked", Before: 0.7, After: 0.6, Scored: true},
		{Name: "people", Before: 10, After: 12},
		{Name: "spans", Before: 3, After: 1},
	}
	head := eval.Head{Areas: 8, BeforeHeld: 4, AfterHeld: 5,
		Won: []string{"a", "b", "c", "d", "e", "f", "g"}, Lost: []string{"z"}}
	headDown := eval.Head{Areas: 8, BeforeHeld: 5, AfterHeld: 4}
	headFlat := eval.Head{Areas: 8, BeforeHeld: 5, AfterHeld: 5}

	return []goldenCase{
		{"ask", func(w io.Writer, s Style) { RenderAsk(w, "billing", answer, s) }},
		{"ask_empty", func(w io.Writer, s Style) { RenderAsk(w, "nothing", resolve.JSONAnswer{}, s) }},
		{"ask_teams", func(w io.Writer, s Style) {
			RenderAsk(w, "tsdb", resolve.JSONAnswer{Teams: []resolve.JSONTeam{
				{ID: "codeowners:acme/legal-squad", Name: "@acme/legal-squad", Team: "Legal", Strength: 1,
					Reasons: []string{"tsdb (topic)"}},
				{ID: "codeowners:acme/default-maintainers", Name: "@acme/default-maintainers", Strength: 0.5},
			}}, s)
		}},
		{"ask_departed", func(w io.Writer, s Style) {
			RenderAsk(w, "ledgers", resolve.JSONAnswer{
				People: []resolve.JSONPerson{{Name: "Nora Here", Title: "Engineer", Team: "Payments", Strength: 0.8,
					Reasons: []string{"ledgers (topic)"}}},
				Departed: []resolve.JSONPerson{{Name: "Lena Gone", Title: "Engineer", Deactivated: true, Strength: 1,
					Reasons: []string{"ledgers (topic)"}}},
			}, s)
		}},
		{"ask_departed_only", func(w io.Writer, s Style) {
			RenderAsk(w, "ledgers", resolve.JSONAnswer{
				Departed: []resolve.JSONPerson{{Name: "Lena Gone", Deactivated: true, Strength: 1}},
			}, s)
		}},
		{"status_departed", func(w io.Writer, s Style) {
			RenderStatus(w, map[string]any{
				"people": 220, "deactivated": 1, "teams": 13, "codeowners_groups": 3, "age": "0s",
			}, s)
		}},
		{"near", func(w io.Writer, s Style) {
			RenderNear(w, "Kim Doe", []index.Adjacent{
				{Name: "Lee Roe", Reasons: []string{"team Payments", "topic billing"}},
				{Name: "Sam Poe"},
			}, s)
		}},
		{"near_empty", func(w io.Writer, s Style) { RenderNear(w, "Kim Doe", nil, s) }},
		{"status", func(w io.Writer, s Style) { RenderStatus(w, status, s) }},
		{"status_bare", func(w io.Writer, s Style) {
			RenderStatus(w, map[string]any{"age": "0s", "index": "relative.db"}, s)
		}},
		{"status_read", func(w io.Writer, s Style) {
			RenderStatus(w, map[string]any{
				"built_at": fixedTime.Format(time.RFC3339),
				"read_at":  time.Date(2026, time.March, 12, 9, 30, 0, 0, time.Local).Format(time.RFC3339),
				"age":      "53h39m0s",
			}, s)
		}},
		{"status_unparsed", func(w io.Writer, s Style) {
			RenderStatus(w, map[string]any{"built_at": "yesterday", "age": "2h0m0s"}, s)
		}},
		{"recall", func(w io.Writer, s Style) { RenderRecall(w, recallAnswer, s) }},
		{"recall_empty", func(w io.Writer, s Style) {
			RenderRecall(w, recall.Answer{Scope: recall.Scope{Note: "Nothing indexed."}}, s)
		}},
		{"directory", func(w io.Writer, s Style) { RenderDirectory(w, directory, "", s) }},
		{"directory_teams", func(w io.Writer, s Style) { RenderDirectory(w, directory, "teams", s) }},
		{"directory_empty", func(w io.Writer, s Style) { RenderDirectory(w, resolve.Directory{}, "", s) }},
		{"directory_departed", func(w io.Writer, s Style) {
			RenderDirectory(w, resolve.Directory{People: []resolve.DirectoryPerson{
				{Name: "Dee Parted", Title: "Engineer", Deactivated: true},
				{Name: "Nora Here", Title: "Engineer", Team: "Payments"},
			}}, "people", s)
		}},
		{"feedback", func(w io.Writer, s Style) {
			RenderFeedback(w, []feedback.Entry{
				{Query: "kafka", Channel: "ops", Vote: -1, Comment: "bot answers there now"},
				{Query: "who owns billing", Person: "Kim Doe", Vote: feedback.Helpful},
			}, s)
		}},
		{"feedback_empty", func(w io.Writer, s Style) { RenderFeedback(w, nil, s) }},
		{"identity", func(w io.Writer, s Style) { RenderIdentity(w, identity, s) }},
		{"identity_empty", func(w io.Writer, s Style) { RenderIdentity(w, IdentityView{}, s) }},
		{"search", func(w io.Writer, s Style) {
			RenderSearch(w, "pay", []resolve.SearchResult{
				{Kind: "person", Name: "Kim Doe", Title: "Engineer", Team: "Payments", Matched: []string{"name"}},
				{Kind: "person", Name: "Lee Roe", Email: "lee@example.com"},
				{Kind: "channel", Name: "payments", Team: "Payments"},
				{Kind: "channel", Name: "a-very-long-channel-name-that-keeps-going-and-going"},
			}, s)
		}},
		{"search_deactivated", func(w io.Writer, s Style) {
			RenderSearch(w, "dinesh", []resolve.SearchResult{
				{Kind: "person", Name: "Dinesh Black", Title: "Engineer", Team: "Payments",
					Matched: []string{"name"}},
				{Kind: "person", Name: "Dinesh White", Title: "Engineer", Team: "Payments",
					Matched: []string{"name"}, Deactivated: true},
				{Kind: "person", Name: "Dinesh Adams", Email: "adams@example.com",
					Matched: []string{"name"}, Deactivated: true},
			}, s)
		}},
		{"search_empty", func(w io.Writer, s Style) { RenderSearch(w, "zzz", nil, s) }},
		{"risk", func(w io.Writer, s Style) { RenderRisk(w, risk, 0, s) }},
		{"risk_capped", func(w io.Writer, s Style) { RenderRisk(w, risk, 2, s) }},
		{"risk_empty", func(w io.Writer, s Style) { RenderRisk(w, nil, 0, s) }},
		{"departure", func(w io.Writer, s Style) { RenderDeparture(w, "kim", departure, s) }},
		{"departure_none", func(w io.Writer, s Style) { RenderDeparture(w, "zed", resolve.DepartureImpact{}, s) }},
		{"departure_ambiguous", func(w io.Writer, s Style) {
			RenderDeparture(w, "stan", resolve.DepartureImpact{Candidates: []resolve.RiskExpert{
				{ID: "gibb@x.com", Name: "Stan Gibb"}, {ID: "lewis@x.com", Name: "Stan Lewis"}}}, s)
		}},
		{"departure_clear", func(w io.Writer, s Style) {
			RenderDeparture(w, "lee", resolve.DepartureImpact{Person: "lee"}, s)
		}},
		{"related", func(w io.Writer, s Style) { RenderRelated(w, "billing", related, s) }},
		{"related_empty", func(w io.Writer, s Style) { RenderRelated(w, "billing", nil, s) }},
		{"spans", func(w io.Writer, s Style) { RenderSpans(w, spans, s) }},
		{"spans_empty", func(w io.Writer, s Style) { RenderSpans(w, nil, s) }},
		{"unlinked", func(w io.Writer, s Style) { RenderUnlinked(w, unlinked, s) }},
		{"unlinked_none_declared", func(w io.Writer, s Style) { RenderUnlinked(w, UnlinkedView{}, s) }},
		{"unlinked_all_worked", func(w io.Writer, s Style) { RenderUnlinked(w, UnlinkedView{Declared: 4}, s) }},
		{"regions", func(w io.Writer, s Style) { RenderRegions(w, regions, s) }},
		{"regions_empty", func(w io.Writer, s Style) { RenderRegions(w, nil, s) }},
		{"ownership", func(w io.Writer, s Style) { RenderOwnership(w, ownership, s) }},
		{"ownership_none_declared", func(w io.Writer, s Style) {
			RenderOwnership(w, resolve.OwnershipReport{}, s)
		}},
		{"ownership_clean", func(w io.Writer, s Style) {
			RenderOwnership(w, resolve.OwnershipReport{Declared: 1}, s)
		}},
		{"eval", func(w io.Writer, s Style) { RenderEval(w, evalResult, s) }},
		{"eval_empty", func(w io.Writer, s Style) { RenderEval(w, eval.Result{Regions: 1, Sources: nil}, s) }},
		{"eval_changes", func(w io.Writer, s Style) { RenderEvalChanges(w, changes, true, s) }},
		{"eval_changes_incomparable", func(w io.Writer, s Style) { RenderEvalChanges(w, nil, false, s) }},
		{"eval_changes_none", func(w io.Writer, s Style) { RenderEvalChanges(w, nil, true, s) }},
		{"eval_head", func(w io.Writer, s Style) { RenderEvalHead(w, head, true, s) }},
		{"eval_head_down", func(w io.Writer, s Style) { RenderEvalHead(w, headDown, true, s) }},
		{"eval_head_flat", func(w io.Writer, s Style) { RenderEvalHead(w, headFlat, true, s) }},
		{"eval_head_missing", func(w io.Writer, s Style) { RenderEvalHead(w, eval.Head{}, false, s) }},
	}
}

// TestGolden checks every renderer against its golden file with color off and on.
func TestGolden(t *testing.T) {
	t.Parallel()
	for testNum, test := range goldenCases() {
		for _, mode := range []struct {
			Suffix string
			Style  Style
		}{{"plain", Style{}}, {"color", Style{On: true}}} {
			// Test N: Renderer output matches its golden file.
			t.Run(fmt.Sprintf("test %d %s %s", testNum, test.Name, mode.Suffix), func(t *testing.T) {
				t.Parallel()
				var buf bytes.Buffer
				test.Render(&buf, mode.Style)
				path := filepath.Join("testdata", test.Name+"."+mode.Suffix+".golden")
				if *update {
					if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
						t.Fatalf("write golden: %v", err)
					}
					return
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read golden: %v", err)
				}
				if diff := cmp.Diff(string(want), buf.String()); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// TestEscapeControlsList checks every element is escaped independently.
func TestEscapeControlsList(t *testing.T) {
	t.Parallel()
	got := EscapeControlsList([]string{"a\x1b", "b"})
	if diff := cmp.Diff([]string{`a\x1b`, "b"}, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestPlural checks the suffix helpers agree for the cases callers use.
func TestPlural(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In          int
		WantPlural  string
		WantPlural2 string
	}{{ // Test 0: One is singular.
		In: 1, WantPlural: "", WantPlural2: "body",
	}, { // Test 1: Zero is plural.
		In: 0, WantPlural: "s", WantPlural2: "bodies",
	}, { // Test 2: Many is plural.
		In: 5, WantPlural: "s", WantPlural2: "bodies",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantPlural, Plural(test.In)); diff != "" {
				t.Errorf("Plural mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantPlural2, Plural2(test.In, "body", "bodies")); diff != "" {
				t.Errorf("Plural2 mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestStyleHelpers checks the small formatting helpers and the style switch.
func TestStyleHelpers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Got  string
		Want string
	}{{ // Test 0: Plain style leaves text alone.
		Got: Style{}.Bold("x"), Want: "x",
	}, { // Test 1: Empty text is never wrapped.
		Got: Style{On: true}.Bold(""), Want: "",
	}, { // Test 2: Color on wraps in ANSI.
		Got: Style{On: true}.Bad("x"), Want: "\033[31mx\033[0m",
	}, { // Test 3: Zero confidence shows a tilde.
		Got: pct(0), Want: "   ~",
	}, { // Test 4: Confidence shows a percentage.
		Got: pct(0.5), Want: " 50%",
	}, { // Test 5: Title alone.
		Got: joinRole("Eng", ""), Want: "Eng",
	}, { // Test 6: Team alone.
		Got: joinRole("", "Pay"), Want: "Pay",
	}, { // Test 7: Both.
		Got: joinRole("Eng", "Pay"), Want: "Eng, Pay",
	}, { // Test 8: Padding measures raw text.
		Got: pad("\033[1mab\033[0m", "ab", 4), Want: "\033[1mab\033[0m  ",
	}, { // Test 9: Confidence bar clamps above one.
		Got: Style{}.ConfBar(2), Want: "▰▰▰▰▰▰▰▰▰▰",
	}, { // Test 10: Confidence bar clamps below zero.
		Got: Style{}.ConfBar(-1), Want: "▱▱▱▱▱▱▱▱▱▱",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, test.Got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSourceColor checks known sources keep their label and code.
func TestSourceColor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        string
		WantLabel string
		WantCode  int
	}{
		{"GitHub", "GitHub", 141}, {"slack", "Slack", 197}, {"pagerduty", "PagerDuty", 41},
		{"jira", "Jira", 39}, {"confluence", "Confluence", 33}, {"gitlab", "GitLab", 208},
		{"teams", "Teams", 104}, {"linear", "Linear", 99}, {"notion", "Notion", 250},
		{"", "source", 245}, {"other", "other", 245},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			label, code := sourceColor(test.In)
			if label != test.WantLabel || code != test.WantCode {
				t.Errorf("sourceColor(%q) = %q, %d; want %q, %d",
					test.In, label, code, test.WantLabel, test.WantCode)
			}
		})
	}
}

func TestHumanAge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: Zero reads as just now.
		In: "0s", WantResult: "just now",
	}, { // Test 1: Under a minute reads as just now.
		In: "45s", WantResult: "just now",
	}, { // Test 2: Minutes.
		In: "15m0s", WantResult: "15m ago",
	}, { // Test 3: A whole hour drops the minutes.
		In: "1h0m0s", WantResult: "1h ago",
	}, { // Test 4: Hours and minutes.
		In: "3h5m0s", WantResult: "3h 5m ago",
	}, { // Test 5: The last minute before a day stays in hours.
		In: "23h59m0s", WantResult: "23h 59m ago",
	}, { // Test 6: A day or more reads in days.
		In: "50h3m0s", WantResult: "2d ago",
	}, { // Test 7: An unparsable string is shown as is.
		In: "soon", WantResult: "soon ago",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, humanAge(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRenderStatusHosts verifies the policy, the count the exclusion list keeps out, and each
// host a source contacted print as their own lines, a later host under an empty label.
func TestRenderStatusHosts(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	when := at.Local().Format("Jan 2, 3:04 PM")
	strict := engine.PolicyInForce{Mode: "strict"}
	tests := []struct {
		View      map[string]any
		WantLines []string
	}{{ // Test 0: No hosts prints none contacted.
		View: map[string]any{"policy": strict, "excluded": 0, "hosts": []engine.ContactedHost{}},
		WantLines: []string{
			"  Policy    strict", "  Kept out  nobody", "  Hosts     none contacted",
		},
	}, { // Test 1: Two hosts print on two lines, the second with an empty label.
		View: map[string]any{"policy": strict, "excluded": 0, "hosts": []engine.ContactedHost{
			{Host: "acme.atlassian.net", Source: "jira", LastAt: at, Failed: true},
			{Host: "api.github.com", Source: "github", LastAt: at},
		}},
		WantLines: []string{
			"  Hosts     acme.atlassian.net · jira · " + when + " · failed",
			"            api.github.com · github · " + when,
		},
	}, { // Test 2: A locked policy says the organization pinned it.
		View:      map[string]any{"policy": engine.PolicyInForce{Mode: "redacted", Locked: true}},
		WantLines: []string{"  Policy    redacted · pinned by your organization"},
	}, { // Test 3: One person kept out.
		View: map[string]any{"excluded": 1}, WantLines: []string{"  Kept out  1 person"},
	}, { // Test 4: Several people kept out.
		View: map[string]any{"excluded": 3}, WantLines: []string{"  Kept out  3 people"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			RenderStatus(&buf, test.View, Style{})
			lines := strings.Split(buf.String(), "\n")
			for _, want := range test.WantLines {
				if !slices.Contains(lines, want) {
					t.Errorf("output lacks the line %q:\n%s", want, buf.String())
				}
			}
		})
	}
}

// escapes matches the terminal color sequences a colored render carries, so a
// check for digits reads only the text.
var escapes = regexp.MustCompile(`\x1b\[[0-9;]*m`) //nolint:gochecknoglobals // Not modified, simplifies testing.

// TestRiskTextKeepsNumbersOffPersonRows verifies no printed line of the risk
// view that names a person holds a percent or a digit, in plain text and in
// color. A count describes a subject or a body of work and sits on a line that
// names nobody. Every name must appear, so an empty render cannot pass.
func TestRiskTextKeepsNumbersOffPersonRows(t *testing.T) {
	t.Parallel()
	risk := riskFixture()
	regions := []resolve.Region{{Lead: "Kim Doe", Topics: []string{"a", "b", "c", "d", "e", "f", "g", "h"}}}
	spans := []resolve.Span{{Topics: []string{"billing", "kafka"}, Person: "Lee Roe", Experts: 2}}
	tests := []struct {
		Topics  []resolve.TopicRisk
		Regions []resolve.Region
		Spans   []resolve.Span
		Limit   int
		Names   []string
	}{{ // Test 0: A listed subject.
		Topics: risk[:1], Names: []string{"Kim Doe"},
	}, { // Test 1: A declared row.
		Topics: risk[1:2], Names: []string{"Ann Gone", "Lee Roe", "Dee Paper"},
	}, { // Test 2: A wide subject.
		Topics: risk[2:3], Names: []string{"Sam Poe"},
	}, { // Test 3: Joined work.
		Regions: regions, Names: []string{"Kim Doe"},
	}, { // Test 4: A one-person connection.
		Spans: spans, Names: []string{"Lee Roe"},
	}, { // Test 5: The whole view with a limit.
		Topics: risk, Regions: regions, Spans: spans, Limit: 2,
		Names: []string{"Kim Doe", "Ann Gone", "Lee Roe", "Dee Paper"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			for _, name := range test.Names {
				if strings.ContainsAny(name, "0123456789") {
					t.Fatalf("fixture name %q holds a digit", name)
				}
			}
			for _, style := range []Style{{}, {On: true}} {
				var buf bytes.Buffer
				RenderRisk(&buf, test.Topics, test.Limit, style)
				RenderRegions(&buf, test.Regions, style)
				RenderSpans(&buf, test.Spans, style)
				out := escapes.ReplaceAllString(buf.String(), "")
				for _, name := range test.Names {
					if !strings.Contains(out, name) {
						t.Errorf("color %v: %s is missing from:\n%s", style.On, name, out)
					}
				}
				for _, line := range strings.Split(out, "\n") {
					for _, name := range test.Names {
						if strings.Contains(line, name) && strings.ContainsAny(line, "%0123456789") {
							t.Errorf("color %v: a number sits beside %s: %q", style.On, name, line)
						}
					}
				}
			}
		})
	}
}

// riskRowsUnder renders one subject and returns the trimmed lines printed
// under its subject row.
func riskRowsUnder(t resolve.TopicRisk) []string {
	var buf bytes.Buffer
	RenderRisk(&buf, []resolve.TopicRisk{t}, 0, Style{})
	var out []string
	under := false
	for _, line := range strings.Split(buf.String(), "\n") {
		trimmed := strings.TrimSpace(line)
		if !under {
			under = strings.HasPrefix(trimmed, t.Topic+" ")
			continue
		}
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// TestRiskTextListsAndMarks verifies the rows under a subject: people in the
// order given, the lead marked on their own row and nowhere else, a declared
// person on the declared row alone, and a wide subject named by its lead and a
// head count.
func TestRiskTextListsAndMarks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        resolve.TopicRisk
		WantLines []string
	}{{ // Test 0: The lead is marked on their own row and nowhere else.
		In: resolve.TopicRisk{Topic: "ledger", Lead: "Lee Roe", LeadID: "lee", Active: 2,
			People: []resolve.RiskPerson{{ID: "ann", Name: "Ann Vale"}, {ID: "lee", Name: "Lee Roe"}}},
		WantLines: []string{"Ann Vale", "Lee Roe  lead on record"},
	}, { // Test 1: A subject with no lead marks nobody.
		In: resolve.TopicRisk{Topic: "ledger", Active: 2,
			People: []resolve.RiskPerson{{ID: "ann", Name: "Ann Vale"}, {ID: "lee", Name: "Lee Roe"}}},
		WantLines: []string{"Ann Vale", "Lee Roe"},
	}, { // Test 2: A declared person is on the declared row and on no other row.
		In: resolve.TopicRisk{Topic: "ledger", Lead: "Lee Roe", LeadID: "lee", Active: 2, Closed: 1,
			People: []resolve.RiskPerson{{ID: "lee", Name: "Lee Roe"}},
			Declared: []resolve.RiskPerson{
				{ID: "dee", Name: "Dee Paper"}, {ID: "ola", Name: "Ola Shut", Deactivated: true},
			}},
		WantLines: []string{
			"Lee Roe  lead on record",
			"declared by a source of record: Dee Paper, Ola Shut (deactivated)",
		},
	}, { // Test 3: A wide subject names the lead and gives the head count.
		In: resolve.TopicRisk{Topic: "ledger", Lead: "Sam Poe", LeadID: "sam", Active: 7,
			People: []resolve.RiskPerson{}},
		WantLines: []string{"Sam Poe  lead on record", "7 people on record"},
	}, { // Test 4: Rows keep the order they were given, with the lead last.
		In: resolve.TopicRisk{Topic: "ledger", Lead: "Zoe Tran", LeadID: "zoe", Active: 3,
			People: []resolve.RiskPerson{
				{ID: "ann", Name: "Ann Vale"}, {ID: "bea", Name: "Bea Moss", Quiet: true},
				{ID: "zoe", Name: "Zoe Tran"},
			}},
		WantLines: []string{"Ann Vale", "Bea Moss  no recent activity on record", "Zoe Tran  lead on record"},
	}, { // Test 5: A lead missing from the list still gets a row.
		In: resolve.TopicRisk{Topic: "ledger", Lead: "Lee Roe", LeadID: "lee", Active: 1, Closed: 1,
			People:  []resolve.RiskPerson{{ID: "ann", Name: "Ann Vale"}},
			Experts: []resolve.RiskExpert{{ID: "lee", Name: "Lee Roe", Quiet: true, Deactivated: true}}},
		WantLines: []string{"Lee Roe  lead on record, deactivated", "Ann Vale"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantLines, riskRowsUnder(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
	var buf bytes.Buffer
	RenderRisk(&buf, riskFixture(), 0, Style{})
	if strings.Contains(buf.String(), "no work on record") {
		t.Errorf("the risk view still says no work on record:\n%s", buf.String())
	}
}

// TestDepartureTextKeepsCountsOffNames verifies the person form puts no count
// on a line that names the person and gives its two headings with no name and
// no count.
func TestDepartureTextKeepsCountsOffNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Style Style
	}{{ // Test 0: Plain text.
		Style: Style{},
	}, { // Test 1: Color, with the escape sequences stripped.
		Style: Style{On: true},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			RenderDeparture(&buf, "kim", departureFixture(), test.Style)
			out := escapes.ReplaceAllString(buf.String(), "")
			lines := map[string]bool{}
			named := 0
			for _, line := range strings.Split(out, "\n") {
				lines[strings.TrimSpace(line)] = true
				if strings.Contains(line, "Kim Doe") {
					named++
					if strings.ContainsAny(line, "0123456789") {
						t.Errorf("a count sits beside the name: %q", line)
					}
				}
			}
			if named == 0 {
				t.Errorf("the name is missing from:\n%s", out)
			}
			for _, heading := range []string{"Only active person on record", "Lead on record, others also on record"} {
				if !lines[heading] {
					t.Errorf("heading %q is missing from:\n%s", heading, out)
				}
			}
		})
	}
}

// TestTimesPrintInLocalTime checks a time stored in another zone prints as the
// clock and the calendar here read it, in status and in recall.
func TestTimesPrintInLocalTime(t *testing.T) {
	t.Parallel()
	here := time.Date(2026, time.December, 24, 21, 2, 0, 0, time.Local)
	// The zone on the far side of UTC from here never shares this clock.
	far := 12 * 3600
	if _, offset := here.Zone(); offset > 0 {
		far = -far
	}
	stored := here.In(time.FixedZone("far", far))
	var status, recalled strings.Builder
	RenderStatus(&status, map[string]any{"built_at": stored.Format(time.RFC3339)}, Style{})
	if want := "Dec 24, 9:02 PM"; !strings.Contains(status.String(), want) {
		t.Errorf("status = %q, want %s", status.String(), want)
	}
	RenderRecall(&recalled, recall.Answer{Episodes: []recall.Episode{{Source: "slack", When: stored}}}, Style{})
	if want := "Dec 24, 2026"; !strings.Contains(recalled.String(), want) {
		t.Errorf("recall = %q, want %s", recalled.String(), want)
	}
}

// TestRecallNamesPeopleKnownOnlyByID checks somebody the index has no name for
// is still counted as having been there.
func TestRecallNamesPeopleKnownOnlyByID(t *testing.T) {
	t.Parallel()
	got := recallWith([]recall.Person{{Name: "Kim Doe"}, {ID: "slack:u9"}})
	if want := "with Kim Doe and slack:u9"; got != want {
		t.Errorf("recallWith = %q, want %q", got, want)
	}
}

// TestDirectoryMarksCodeownersGroups checks a CODEOWNERS group is listed as one
// and never as a team of nobody.
func TestDirectoryMarksCodeownersGroups(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	RenderDirectory(&b, resolve.Directory{Teams: []resolve.DirectoryTeam{
		{Name: "@acme/pay", Group: true}, {Name: "Payments", People: 2},
	}}, "teams", Style{})
	if want := "\n  @acme/pay  CODEOWNERS group\n  Payments   2 people\n"; !strings.Contains(b.String(), want) {
		t.Errorf("directory = %q, want it to hold %q", b.String(), want)
	}
}
