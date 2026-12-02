package report

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/resolve"
)

// TestCountUsesEveryScoredSubject is the guard on the report's honesty: the
// headline figures are taken before the table is capped, so showing fewer rows
// never quietly shrinks the finding.
func TestCountUsesEveryScoredSubject(t *testing.T) {
	t.Parallel()
	var risks []resolve.TopicRisk
	for i := range 10 {
		risks = append(risks, resolve.TopicRisk{
			Topic: fmt.Sprintf("t%d", i), Level: "critical",
			Experts: []resolve.RiskExpert{{ID: "a", Name: "Ada"}},
		})
	}
	got := Count(risks)
	want := Counts{Critical: 10, SinglePoint: 10}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("counts mismatch (-want +got):\n%s", diff)
	}
}

// TestWriteRiskIsSelfContained checks the report travels. It has to open with
// no network, no whotoask, and no server behind it, so nothing may be fetched at
// open time.
func TestWriteRiskIsSelfContained(t *testing.T) {
	t.Parallel()
	risks := []resolve.TopicRisk{
		{Topic: "billing", Level: "critical", Concentration: 1, BusFactor: 1,
			Experts: []resolve.RiskExpert{{ID: "a", Name: "Tamsin Vey"}},
			Lead:    "Tamsin Vey", LeadID: "a", Active: 1,
			People: []resolve.RiskPerson{{ID: "a", Name: "Tamsin Vey"}}},
	}
	var buf bytes.Buffer
	err := WriteRisk(&buf, Brief{
		Generated: time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC),
		People:    12, Scored: 1, Sources: []string{"git", "slack"},
		Risks: risks, Totals: Count(risks),
	})
	if err != nil {
		t.Fatalf("WriteRisk: %v", err)
	}
	out := buf.String()

	for _, want := range []string{"billing", "Tamsin Vey", "git, slack", "100%", "Knowledge risk brief"} {
		if !strings.Contains(out, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	// A person is described by the record, never by a number beside their name.
	if regexp.MustCompile(`Tamsin Vey \([^)]*\d`).MatchString(out) {
		t.Errorf("report prints a figure beside a person")
	}
	// A fetch of any kind means the report stops working the moment it is
	// forwarded somewhere without the network it was written on.
	for _, external := range []string{"src=\"http", "href=\"http", "@import", "fetch(", "XMLHttpRequest"} {
		if strings.Contains(out, external) {
			t.Errorf("report reaches outside itself with %q", external)
		}
	}
}

// measuredRamp is a ramp with enough arrivals to report, stalling at 70%: 28 of
// the 40 arrivals never reached an established footing.
var measuredRamp = resolve.Ramp{
	Arrivals: 40, Established: 12, Changes: 5, Places: 9,
	MedianDays: 61, QuickestDays: 20, SlowestDays: 140,
}

// TestWriteRiskSectionsFollowTheirContent is the guard on empty shells. An
// assessment of a Slack export has no repository behind it, so it has no
// systems, no checks and no ramp, and a brief that rendered the headings anyway
// would read as findings that came back empty rather than questions never
// asked.
func TestWriteRiskSectionsFollowTheirContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name    string
		In      Brief
		WantHas []string
		WantNot []string
	}{{ // Test 0: Nothing but scored subjects, so only the standing sections.
		Name:    "no assessment findings",
		In:      Brief{},
		WantNot: []string{`id="identity"`, `id="systems"`, `id="checks"`, `id="ramp"`},
	}, { // Test 1: Split identities render the caveat and its suggested joins.
		Name: "split identities",
		In: Brief{
			Merged: 4,
			Split:  []resolve.SplitName{{Name: "Tamsin Vey", IDs: []string{"git:a", "git:b"}}},
			Aliases: []resolve.AliasSuggestion{{
				Canonical: "git:a", Aliases: []string{"git:b"}, Name: "Tamsin Vey",
				Why: "Same full name, no shared address", Shared: 3,
			}},
		},
		WantHas: []string{
			`id="identity"`, "Tamsin Vey", "git:b", "Same full name, no shared address",
			"4 records were folded", "--aliases",
		},
		WantNot: []string{`id="systems"`, `id="checks"`, `id="ramp"`},
	}, { // Test 2: Places render the systems table and nothing that needs git commands.
		Name: "systems without checks",
		In: Brief{Systems: []resolve.Place{{
			Dir: "internal/billing", Work: 90, People: 7, Bus: 1,
			Holders: []resolve.PlaceHolder{{ID: "a", Name: "Tamsin Vey"}},
		}}},
		WantHas: []string{`id="systems"`, "internal/billing", "Tamsin Vey"},
		WantNot: []string{`id="checks"`, `id="ramp"`, `id="identity"`, "89%"},
	}, { // Test 3: Checks render the command and the sentence that reads it.
		Name: "checks",
		In: Brief{Checks: []resolve.CheckCommand{{
			Dir: "internal/billing", Command: "git -C repo log -- internal/billing",
			Reads: "One address dominating matches a place resting on one person.",
		}}},
		WantHas: []string{
			`id="checks"`, "git -C repo log -- internal/billing",
			"One address dominating matches a place resting on one person.", "data-copy",
		},
		WantNot: []string{`id="systems"`, `id="ramp"`},
	}, { // Test 4: A ramp with too few arrivals says nothing at all.
		Name:    "ramp below the floor",
		In:      Brief{Ramp: resolve.Ramp{Arrivals: 9, Established: 3, Places: 2}},
		WantNot: []string{`id="ramp"`, "not a forecast"},
	}, { // Test 5: A measured ramp renders with no successor named.
		Name:    "measured ramp",
		In:      Brief{Ramp: measuredRamp},
		WantHas: []string{`id="ramp"`},
		WantNot: []string{`id="systems"`, `id="checks"`, "Who stands nearest", `id="people"`},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := WriteRisk(&buf, test.In); err != nil {
				t.Fatalf("WriteRisk: %v", err)
			}
			out := buf.String()
			for _, want := range test.WantHas {
				if !strings.Contains(out, want) {
					t.Errorf("brief is missing %q", want)
				}
			}
			for _, bad := range test.WantNot {
				if strings.Contains(out, bad) {
					t.Errorf("brief renders %q with nothing to put in it", bad)
				}
			}
		})
	}
}

// TestWriteRiskRampCarriesItsFraming is the guard on the one number in the
// brief that turns into a lie without its wording. A median without the stall
// share is survivorship: it describes only the people who got through. A median
// without "history, not a forecast" is a prediction of how long a handover
// takes, which the published holdout says this model cannot make.
func TestWriteRiskRampCarriesItsFraming(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := WriteRisk(&buf, Brief{Ramp: measuredRamp}); err != nil {
		t.Fatalf("WriteRisk: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `id="ramp"`) {
		t.Fatal("the ramp section did not render, so its framing cannot be checked")
	}
	ramp := out[strings.Index(out, `id="ramp"`):]
	if end := strings.Index(ramp, "</section>"); end >= 0 {
		ramp = ramp[:end]
	}
	for _, want := range []string{
		"70%",                     // The stall share, which survivorship cannot flatter.
		"28 of 40",                // The count behind it.
		"had not carried on",      // What stalling means, in words.
		"history, not a forecast", // What the figures are not.
		"Read that figure first",  // The stall share leads, not the median.
	} {
		if !strings.Contains(ramp, want) {
			t.Errorf("the ramp section published its days without %q", want)
		}
	}
	// The stall share has to come before the median, or a reader takes the
	// median for the expected cost of a handover.
	if strings.Index(ramp, "70%") > strings.Index(ramp, "61") {
		t.Error("the median is printed above the stall share")
	}
}

// TestWriteRiskEscapes checks a person or subject named after markup cannot
// break the document, which matters because every name in it came from an
// indexed source rather than from whotoask.
func TestWriteRiskEscapes(t *testing.T) {
	t.Parallel()
	risks := []resolve.TopicRisk{{
		Topic: `<img src=x onerror="alert(1)">`, Level: "critical", BusFactor: 1,
		Experts: []resolve.RiskExpert{{ID: "a", Name: `</td></tr><script>alert(2)</script>`}},
		People:  []resolve.RiskPerson{{ID: "a", Name: `</td></tr><script>alert(2)</script>`}},
	}}
	var buf bytes.Buffer
	if err := WriteRisk(&buf, Brief{Generated: time.Now(), Risks: risks, Scored: 1}); err != nil {
		t.Fatalf("WriteRisk: %v", err)
	}
	out := buf.String()
	for _, bad := range []string{"<img src=x", "<script>alert(2)</script>", "</td></tr><script"} {
		if strings.Contains(out, bad) {
			t.Errorf("indexed text was rendered as markup: %q survived", bad)
		}
	}
	// Escaped is the point: the text still appears, inert.
	if !strings.Contains(out, "&lt;img src=x") {
		t.Error("the subject name is missing entirely, want it escaped rather than dropped")
	}
}

// hostile is a name of the kind a repository a third party controls can carry:
// markup, both quotes, and a control character.
const hostile = "<script>alert(\"x\")</script>\x00' onmouseover='y"

// TestWriteRiskEscapesAssessmentFindings puts hostile text through every field
// the assessment sections added. The names, directories and reasons all come
// from indexed sources rather than from whotoask, so each is an injection point
// until the escaping is proved over it rather than over the topic table alone.
func TestWriteRiskEscapesAssessmentFindings(t *testing.T) {
	t.Parallel()
	b := Brief{
		Merged: 2,
		Split:  []resolve.SplitName{{Name: hostile, IDs: []string{hostile, "git:b"}}},
		Aliases: []resolve.AliasSuggestion{{
			Canonical: hostile, Aliases: []string{hostile}, Name: hostile, Why: hostile, Shared: 2,
		}},
		Systems: []resolve.Place{{
			Dir: hostile, People: 2, Bus: 1,
			Holders: []resolve.PlaceHolder{{ID: "a", Name: hostile}},
		}},
		Checks: []resolve.CheckCommand{{Dir: hostile, Command: hostile, Reads: hostile}},
		Ramp:   measuredRamp,
		Spans:  []resolve.Span{{Topics: []string{hostile, "b"}, Person: hostile}},
		Risks: []resolve.TopicRisk{{
			Topic: "b", Level: "critical", Lead: hostile, LeadID: "a",
			People:   []resolve.RiskPerson{{ID: "a", Name: hostile}},
			Declared: []resolve.RiskPerson{{ID: "c", Name: hostile}},
		}},
	}
	var buf bytes.Buffer
	if err := WriteRisk(&buf, b); err != nil {
		t.Fatalf("WriteRisk: %v", err)
	}
	out := buf.String()
	// The document has a script of its own, so the markers are the injected
	// payload rather than the tag.
	for _, bad := range []string{"<script>alert", `alert("x")`, "onmouseover='y", "\x00"} {
		if strings.Contains(out, bad) {
			t.Errorf("indexed text reached the document raw: %q survived", bad)
		}
	}
	// Inert, not dropped: a reader still sees the name that was indexed.
	for _, want := range []string{"&lt;script&gt;", "&#34;x&#34;", "�"} {
		if !strings.Contains(out, want) {
			t.Errorf("the escaped form %q is missing, so the text was dropped instead", want)
		}
	}
}

// TestListedSystems checks the brief cuts to the most exposed places and takes
// each one's command with it. A reader matching a command to the row above it
// goes by position, so a cut that kept forty commands beside fifteen rows would
// put the wrong command under the wrong finding.
func TestListedSystems(t *testing.T) {
	t.Parallel()
	places := []resolve.Place{
		{Dir: "repo/web", Work: 900, People: 30, Bus: 9},
		{Dir: "repo/billing", Work: 200, People: 4, Bus: 1},
		{Dir: "repo/docs", Work: 400, People: 12, Bus: 4},
	}
	// Built from places in the same order, and naming the directory inside the
	// clone rather than the prefixed tally key.
	checks := []resolve.CheckCommand{
		{Dir: "web", Command: "git log -- web"},
		{Dir: "billing", Command: "git log -- billing"},
		{Dir: "docs", Command: "git log -- docs"},
	}
	wantPlaces := []resolve.Place{
		{Dir: "repo/billing", Work: 200, People: 4, Bus: 1},
		{Dir: "repo/docs", Work: 400, People: 12, Bus: 4},
	}
	wantChecks := []resolve.CheckCommand{
		{Dir: "billing", Command: "git log -- billing"},
		{Dir: "docs", Command: "git log -- docs"},
	}
	gotPlaces, gotChecks := ListedSystems(places, checks, 2)
	if diff := cmp.Diff(wantPlaces, gotPlaces, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("places mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantChecks, gotChecks, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("checks mismatch (-want +got):\n%s", diff)
	}
	// No repository read means no places and no commands, not a section with
	// headings and nothing under them.
	none, noChecks := ListedSystems(nil, nil, 15)
	if len(none) != 0 || len(noChecks) != 0 {
		t.Errorf("want nothing listed without places, got %d places and %d checks",
			len(none), len(noChecks))
	}
}

// TestCheckNotes checks the reading instruction is carried once per distinct
// sentence, in first-appearance order. Every check against one clone repeats
// it, and forty copies of the same paragraph is how a reader learns to skip the
// part that stops them misreading the raw counts.
func TestCheckNotes(t *testing.T) {
	t.Parallel()
	checks := []resolve.CheckCommand{
		{Dir: "a", Reads: "Run beside your clone of billing."},
		{Dir: "b", Reads: "Run beside your clone of billing."},
		{Dir: "c", Reads: "Run beside your clone of ledger."},
		{Dir: "d", Reads: ""},
	}
	want := []string{"Run beside your clone of billing.", "Run beside your clone of ledger."}
	if diff := cmp.Diff(want, CheckNotes(checks), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("notes mismatch (-want +got):\n%s", diff)
	}
}

// TestHoldersByName checks a system's people are listed by name, then by id, and never in the
// order of how much rests on them.
func TestHoldersByName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []resolve.PlaceHolder
		WantResult []resolve.PlaceHolder
	}{{ // Test 0: Strongest first comes back by name.
		In:         []resolve.PlaceHolder{{ID: "z", Name: "Zora Quell"}, {ID: "a", Name: "Abel Marsh"}},
		WantResult: []resolve.PlaceHolder{{ID: "a", Name: "Abel Marsh"}, {ID: "z", Name: "Zora Quell"}},
	}, { // Test 1: Two holders of one name keep id order.
		In:         []resolve.PlaceHolder{{ID: "y", Name: "Abel Marsh"}, {ID: "x", Name: "Abel Marsh"}},
		WantResult: []resolve.PlaceHolder{{ID: "x", Name: "Abel Marsh"}, {ID: "y", Name: "Abel Marsh"}},
	}, { // Test 2: No holders lists nobody.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, HoldersByName(test.In), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("holders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// section returns the rendered section with id from out, up to its close.
func section(out, id string) string {
	start := strings.Index(out, `id="`+id+`"`)
	if start < 0 {
		return ""
	}
	end := strings.Index(out[start:], "</section>")
	if end < 0 {
		return out[start:]
	}
	return out[start : start+end]
}

// cellPattern matches one element of a brief whose text a reader reads as one unit.
var cellPattern = regexp.MustCompile(`(?s)<(td|summary|p|li|h4)\b[^>]*>(.*?)</(td|summary|p|li|h4)>`) //nolint:gochecknoglobals // Not modified, simplifies testing.

// tagPattern matches one markup tag.
var tagPattern = regexp.MustCompile(`<[^>]*>`) //nolint:gochecknoglobals // Not modified, simplifies testing.

// cells returns the text, tags stripped and trimmed, of every cell, summary, paragraph, list
// item, and small heading in html.
func cells(html string) []string {
	var out []string
	for _, m := range cellPattern.FindAllStringSubmatch(html, -1) {
		out = append(out, strings.TrimSpace(tagPattern.ReplaceAllString(m[2], "")))
	}
	return out
}

// TestBriefReadsBySubjectOnly checks the brief that travels reads by subject: no section
// gathers subjects under a person, no column of names sorts, exports, or filters, people are
// listed by name with no number beside them, and a directory names a whole list or the one
// person it rests on.
func TestBriefReadsBySubjectOnly(t *testing.T) {
	t.Parallel()
	zora := resolve.RiskPerson{ID: "z", Name: "Zora Quell"}
	abel := resolve.RiskPerson{ID: "a", Name: "Abel Marsh"}
	risks := []resolve.TopicRisk{{
		Topic: "billing", Level: "critical", Concentration: 0.8, BusFactor: 1,
		Lead: "Zora Quell", LeadID: "z", Active: 2,
		Experts:  []resolve.RiskExpert{{ID: "z", Name: "Zora Quell"}, {ID: "a", Name: "Abel Marsh"}},
		People:   []resolve.RiskPerson{abel, zora},
		Declared: []resolve.RiskPerson{{ID: "d", Name: "Dov Penner"}},
	}, {
		Topic: "payments", Level: "ok", Lead: "Zora Quell", LeadID: "z", Active: 9,
	}}
	holders := []resolve.PlaceHolder{{ID: "z", Name: "Zora Quell"}, {ID: "a", Name: "Abel Marsh"}}
	var buf bytes.Buffer
	err := WriteRisk(&buf, Brief{
		Generated: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), People: 9, Scored: len(risks),
		Risks: risks, Totals: Count(risks),
		Systems: []resolve.Place{
			{Dir: "internal/billing", People: 7, Bus: 1, Holders: holders},
			{Dir: "internal/ledger", People: 2, Bus: 2, Holders: holders},
		},
		Spans: []resolve.Span{{
			Topics: []string{"billing", "ledger"}, Person: "Abel Marsh", Experts: 6, Together: 0.4,
		}},
		Regions: []resolve.Region{{Lead: "Zora Quell", Topics: []string{"billing", "invoices", "ledger"}}},
	})
	if err != nil {
		t.Fatalf("WriteRisk: %v", err)
	}
	out := buf.String()
	raw, err := files.ReadFile("risk.html")
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	src := string(raw)
	names := []string{"Zora Quell", "Abel Marsh", "Dov Penner"}
	tests := []struct {
		Check func(t *testing.T)
	}{{ // Test 0: No section reads by person.
		Check: func(t *testing.T) {
			for _, bad := range []string{`id="people"`, `data-jump="people"`, "By person"} {
				if strings.Contains(out, bad) {
					t.Errorf("the brief holds %q", bad)
				}
			}
		},
	}, { // Test 1: No column names a lead, and the subject table reads no share-ordered list.
		Check: func(t *testing.T) {
			if regexp.MustCompile(`<th[^>]*>Lead on record`).MatchString(out) {
				t.Error("a column names the lead on record")
			}
			if strings.Contains(section(src, "topics"), ".Experts") {
				t.Error("the subject table reads TopicRisk.Experts, the list in share order")
			}
		},
	}, { // Test 2: The people cell follows People, not the share order.
		Check: func(t *testing.T) {
			topics := section(out, "topics")
			abel := strings.Index(topics, "Abel Marsh")
			zora := strings.Index(topics, "Zora Quell (lead on record)")
			if abel < 0 || zora < 0 || abel > zora {
				t.Errorf("people are not listed by name: Abel Marsh at %d, Zora Quell at %d", abel, zora)
			}
		},
	}, { // Test 3: A wide subject names its lead alone.
		Check: func(t *testing.T) {
			got := cells(section(out, "topics"))
			for _, want := range []string{"Zora Quell (lead on record)", "9"} {
				if !slices.Contains(got, want) {
					t.Errorf("no subject cell reads %q: %q", want, got)
				}
			}
		},
	}, { // Test 4: A source of record's names sit apart with no verdict.
		Check: func(t *testing.T) {
			topics := section(out, "topics")
			for _, want := range []string{"<th data-names>Declared by a source of record", "Dov Penner"} {
				if !strings.Contains(topics, want) {
					t.Errorf("the subject table lacks %q", want)
				}
			}
			if strings.Contains(out, "(declared,") {
				t.Error("the brief still gives a verdict on a declared person")
			}
		},
	}, { // Test 5: A system names a cut by strength nowhere.
		Check: func(t *testing.T) {
			systems := section(out, "systems")
			if got := strings.Count(systems, "Abel Marsh"); got != 1 {
				t.Errorf("Abel Marsh appears %d times in systems, want once", got)
			}
			if got := strings.Count(systems, "Zora Quell"); got != 2 {
				t.Errorf("Zora Quell appears %d times in systems, want twice", got)
			}
		},
	}, { // Test 6: Joined work names no lead.
		Check: func(t *testing.T) {
			joined := section(out, "joined")
			if !strings.Contains(joined, "billing, invoices, ledger") {
				t.Error("joined work lost its subjects")
			}
			if strings.Contains(joined, "Zora Quell") {
				t.Error("joined work names its lead")
			}
		},
	}, { // Test 7: No cell that names a person holds a number, in any section.
		Check: func(t *testing.T) {
			for _, c := range cells(out) {
				named := slices.ContainsFunc(names, func(n string) bool { return strings.Contains(c, n) })
				if named && strings.ContainsAny(c, "0123456789%") {
					t.Errorf("cell %q puts a number beside a name", c)
				}
			}
		},
	}, { // Test 8: Name columns leave the file and the filter.
		Check: func(t *testing.T) {
			for _, col := range []struct{ Section, Header string }{
				{"topics", "People on record"}, {"topics", "Declared by a source of record"},
				{"systems", "Rests on"}, {"systems", "People on record"}, {"spans", "Only"},
			} {
				th := regexp.MustCompile(`<th([^>]*)>` + regexp.QuoteMeta(col.Header) + `</th>`).
					FindStringSubmatch(section(out, col.Section))
				if th == nil {
					t.Errorf("%s has no %q column", col.Section, col.Header)
					continue
				}
				if !strings.Contains(th[1], "data-names") || strings.Contains(th[1], "data-sort") {
					t.Errorf("%s column %q is not kept out of the file, the filter, and the sort",
						col.Section, col.Header)
				}
			}
			if !strings.Contains(out, `hasAttribute("data-names")`) {
				t.Error("the script does not leave the name columns out")
			}
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			test.Check(t)
		})
	}
}
