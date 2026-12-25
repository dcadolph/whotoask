package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/vault"
)

// TestExclusions verifies listing, merging, allowing, and matching on the list.
func TestExclusions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Add       [][]string
		Allow     []string
		Probe     []string
		WantLen   int
		WantAllow []bool
		WantHits  []bool
	}{{ // Test 0: One person listed under two identifiers matches either, folded.
		Add:     [][]string{{"jane@x.com", "slack:u1"}},
		Probe:   []string{" JANE@X.COM ", "Slack:U1", "jane+ci@x.com", "ann@x.com", ""},
		WantLen: 1, WantHits: []bool{true, true, true, false, false},
	}, { // Test 1: A second listing sharing an identifier joins the first person.
		Add:     [][]string{{"jane@x.com"}, {"jane@x.com", "jane.new@y.com"}, {"ann@x.com"}},
		Probe:   []string{"jane.new@y.com"},
		WantLen: 2, WantHits: []bool{true},
	}, { // Test 2: Allowing by any one identifier takes the whole person off.
		Add:     [][]string{{"jane@x.com", "slack:u1"}, {"ann@x.com"}},
		Allow:   []string{"SLACK:U1", "nobody@x.com", ""},
		Probe:   []string{"jane@x.com", "ann@x.com"},
		WantLen: 1, WantAllow: []bool{true, false, false}, WantHits: []bool{false, true},
	}, { // Test 3: Blank identifiers list nobody and the matcher is nil.
		Add:     [][]string{{"", "  "}},
		WantLen: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			e := &Exclusions{}
			for _, ids := range test.Add {
				if err := e.Add(ids); err != nil {
					t.Fatalf("Add: %v", err)
				}
			}
			var gotAllow []bool
			for _, id := range test.Allow {
				gotAllow = append(gotAllow, e.Allow(id))
			}
			if diff := cmp.Diff(test.WantAllow, gotAllow, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("allow mismatch (-want +got):\n%s", diff)
			}
			if got := e.Len(); got != test.WantLen {
				t.Errorf("Len = %d, want %d", got, test.WantLen)
			}
			match := e.Matcher()
			if (match == nil) != (test.WantLen == 0) {
				t.Fatalf("matcher nil = %v with %d listed", match == nil, test.WantLen)
			}
			var gotHits []bool
			for _, id := range test.Probe {
				gotHits = append(gotHits, match(id))
			}
			if diff := cmp.Diff(test.WantHits, gotHits, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("hits mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestExclusionsFile verifies the list round-trips plain and sealed, holds no
// identifier in the clear, refuses a sealed file without the key, re-seals on a
// key change, and refuses sample data.
func TestExclusionsFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want    error
		Codec   vault.Codec
		Rewrite vault.Codec
		Sample  bool
		Rekey   bool
	}{{  // Test 0: Plain round trip.
	}, { // Test 1: Sealed round trip.
		Codec: testKeyCipher(t),
	}, { // Test 2: A key change seals a plain list.
		Rekey: true, Rewrite: testKeyCipher(t),
	}, { // Test 3: A key change opens a sealed list.
		Codec: testKeyCipher(t), Rekey: true,
	}, { // Test 4: Sample data refuses the write.
		Sample: true, Want: ErrSample,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			st := NewStore(dir, test.Codec)
			if test.Sample {
				if err := st.SaveSample(time.Now()); err != nil {
					t.Fatalf("SaveSample: %v", err)
				}
			}
			err := st.Exclude([]string{"jane@x.com", "slack:u1qz7"})
			if !errors.Is(err, test.Want) {
				t.Fatalf("Exclude error = %v, want %v", err, test.Want)
			}
			if test.Want != nil {
				if _, err := os.Stat(dir.Excluded()); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a refused write left a list behind: %v", err)
				}
				return
			}
			final := st
			if test.Rekey {
				if err := st.RewriteExclusions(test.Rewrite); err != nil {
					t.Fatalf("RewriteExclusions: %v", err)
				}
				final = NewStore(dir, test.Rewrite)
			}
			raw, err := os.ReadFile(dir.Excluded())
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			for _, clear := range []string{"jane", "x.com", "slack", "u1qz7"} {
				if bytes.Contains(bytes.ToLower(raw), []byte(clear)) {
					t.Errorf("the list holds %q in the clear", clear)
				}
			}
			sealed := final.Codec() != nil
			if got := vault.IsEncrypted(raw); got != sealed {
				t.Errorf("sealed on disk = %v, want %v", got, sealed)
			}
			if sealed {
				if _, err := NewStore(dir, nil).LoadExclusions(); !errors.Is(err, vault.ErrEncrypted) {
					t.Errorf("load without the key: %v, want %v", err, vault.ErrEncrypted)
				}
			}
			e, err := final.LoadExclusions()
			if err != nil {
				t.Fatalf("LoadExclusions: %v", err)
			}
			if e.Len() != 1 || !e.Matcher()("JANE@x.com") {
				t.Errorf("reloaded list lost the person: len %d", e.Len())
			}
		})
	}
}

// TestExclusionsMissingAndDamaged verifies a missing list is empty, allowing on
// it creates nothing, and a damaged one is an error.
func TestExclusionsMissingAndDamaged(t *testing.T) {
	t.Parallel()
	dir := Dir(t.TempDir())
	st := NewStore(dir, nil)
	e, err := st.LoadExclusions()
	if err != nil || e.Len() != 0 || e.Matcher() != nil {
		t.Fatalf("missing list: len %d, err %v", e.Len(), err)
	}
	if ok, err := st.Allow("jane@x.com"); ok || err != nil {
		t.Errorf("Allow on no list = %v, %v", ok, err)
	}
	if _, err := os.Stat(dir.Excluded()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Allow created a list: %v", err)
	}
	if err := os.WriteFile(dir.Excluded(), []byte(`{"salt":"","people":[["ab"]]}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := st.LoadExclusions(); err == nil {
		t.Error("hashes with no salt loaded without an error")
	}
}

// TestWipeTakesExclusions verifies a wipe plans the exclusion list.
func TestWipeTakesExclusions(t *testing.T) {
	t.Parallel()
	dir := Dir(t.TempDir())
	if err := NewStore(dir, nil).Exclude([]string{"jane@x.com"}); err != nil {
		t.Fatalf("Exclude: %v", err)
	}
	plan, err := PlanWipe(dir)
	if err != nil {
		t.Fatalf("PlanWipe: %v", err)
	}
	if diff := cmp.Diff([]string{dir.Excluded()}, plan); diff != "" {
		t.Errorf("plan mismatch (-want +got):\n%s", diff)
	}
}

// excludeSource names the source the exclusion fixtures are read from.
const excludeSource = "test"

// excludeRecords returns the fixture: Jane, who is listed, two colleagues, a
// channel naming all three, a tie whose only witness is Jane, and, when slip is
// set, a new address of Jane's that only an alias file joins to the old one.
func excludeRecords(slip bool) []connector.Record {
	recs := []connector.Record{
		{Kind: connector.KindPerson, Name: "Jane Roe", Email: "jane@x.com", PersonID: "slack:u1",
			Topics: []string{"billing", "ledger", "refunds"}, Source: excludeSource},
		{Kind: connector.KindPerson, Name: "Ann Lee", Email: "ann@x.com",
			Topics: []string{"billing", "invoices"}, Source: excludeSource},
		{Kind: connector.KindPerson, Name: "Raj Patel", Email: "raj@x.com", Manager: "jane@x.com",
			Topics: []string{"ledger", "invoices"}, Source: excludeSource},
		{Kind: connector.KindChannel, Name: "payments", Topics: []string{"billing"}, Source: excludeSource,
			Members: []string{"slack:u1", "ann@x.com", "raj@x.com"}},
		{Kind: connector.KindTopic, Name: "billing", Source: excludeSource, Links: []connector.TopicLink{
			{To: "ledger", Weight: 0.4, Witnesses: 1, Sole: "jane+tag@x.com"},
		}},
	}
	if slip {
		recs = append(recs, connector.Record{Kind: connector.KindPerson, Name: "Jane Roe",
			Email: "jane.new@y.com", Topics: []string{"refunds", "billing"}, Source: excludeSource})
	}
	return recs
}

// excludeEpisodes returns one conversation Jane had alone and one she had
// with Ann.
func excludeEpisodes() []episode.Episode {
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	return []episode.Episode{
		{ID: "ep-alone", Source: excludeSource, Place: "payments", Occurred: at, Body: "refund retries",
			Participants: []model.ID{"slack:u1"}, Asked: "slack:u1"},
		{ID: "ep-shared", Source: excludeSource, Place: "payments", Occurred: at, Body: "ledger close",
			Participants: []model.ID{"slack:u1", "ann@x.com"}},
	}
}

// foldExclusionFixture folds recs and eps into dir under codec, with aliases
// when set, and returns what the fold logged.
func foldExclusionFixture(
	t *testing.T, dir string, codec vault.Codec, recs []connector.Record, eps []episode.Episode, aliases string,
) string {
	t.Helper()
	var log bytes.Buffer
	x := &Indexer{
		Dir: Dir(dir), Codec: func() (vault.Codec, error) { return codec, nil }, Log: &log,
		Now: func() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) },
	}
	err := x.Fold(context.Background(), recs, FoldParams{
		Merge: true, Source: excludeSource, AliasesFile: aliases, Episodes: eps, AllowShrink: true,
	})
	if err != nil {
		t.Fatalf("fold: %v", err)
	}
	return log.String()
}

// janeTraces loads everything a fold wrote to dir and returns the stores that
// still name Jane by any of her identifiers.
func janeTraces(t *testing.T, dir string, codec vault.Codec) []string {
	t.Helper()
	st := NewStore(Dir(dir), codec)
	ix, err := st.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	if err := st.LoadSources(ix); err != nil {
		t.Fatalf("LoadSources: %v", err)
	}
	eps, err := st.LoadEpisodes()
	if err != nil {
		t.Fatalf("LoadEpisodes: %v", err)
	}
	changes, err := st.LoadChanges()
	if err != nil {
		t.Fatalf("LoadChanges: %v", err)
	}
	stores := map[string]any{
		"graph": ix.Graph, "records": ix.SourceRecords(excludeSource), "joins": ix.Joins(),
		"episodes": eps.All(), "changes": changes,
	}
	var found []string
	for name, v := range stores {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		low := strings.ToLower(string(raw))
		for _, trace := range []string{"jane", "slack:u1"} {
			if strings.Contains(low, trace) {
				found = append(found, name)
				break
			}
		}
	}
	return found
}

// TestFoldLeavesExcludedOut verifies a person on the list stays out of every
// store after a re-index, including a new address joined to them, and comes
// back once allowed. No log line names them.
func TestFoldLeavesExcludedOut(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Codec      vault.Codec
		WantTraces []string
		Slip       bool
		Allow      bool
		WantLog    string
	}{{ // Test 0: Re-indexing the same records leaves the listed person out everywhere.
		WantLog: "left out 1 records of people on the exclusion list",
	}, { // Test 1: The same under a sealed store.
		Codec: testKeyCodec(t), WantLog: "left out 1 records",
	}, { // Test 2: A new address an alias file joins to a listed one is purged whole.
		Slip: true, WantLog: "left out 1 records",
	}, { // Test 3: Allowed again, the next index brings the person back.
		Allow: true, WantTraces: []string{"episodes", "graph", "records"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			foldExclusionFixture(t, dir, test.Codec, excludeRecords(false), nil, "")
			st := NewStore(Dir(dir), test.Codec)
			ix, err := st.LoadIndex()
			if err != nil {
				t.Fatalf("LoadIndex: %v", err)
			}
			people := ix.FindPeople("jane@x.com")
			if len(people) != 1 {
				t.Fatalf("fixture holds %d Janes", len(people))
			}
			if err := st.Exclude(ix.ForgetIDs(people[0])); err != nil {
				t.Fatalf("Exclude: %v", err)
			}
			if test.Allow {
				if ok, err := st.Allow("jane@x.com"); !ok || err != nil {
					t.Fatalf("Allow = %v, %v", ok, err)
				}
			}
			aliases := ""
			if test.Slip {
				aliases = filepath.Join(t.TempDir(), "aliases.json")
				if err := os.WriteFile(aliases, []byte(`{"jane@x.com":["jane.new@y.com"]}`), 0o600); err != nil {
					t.Fatalf("write aliases: %v", err)
				}
			}
			log := foldExclusionFixture(t, dir, test.Codec, excludeRecords(test.Slip), excludeEpisodes(), aliases)
			if !strings.Contains(log, test.WantLog) {
				t.Errorf("log lacks %q:\n%s", test.WantLog, log)
			}
			if strings.Contains(strings.ToLower(log), "jane") {
				t.Errorf("the fold log names an excluded person:\n%s", log)
			}
			got := janeTraces(t, dir, test.Codec)
			if diff := cmp.Diff(test.WantTraces, got, cmpopts.EquateEmpty(), cmpopts.SortSlices(func(a, b string) bool {
				return a < b
			})); diff != "" {
				t.Errorf("stores naming Jane mismatch (-want +got):\n%s", diff)
			}
			if test.Allow {
				return
			}
			eps, err := st.LoadEpisodes()
			if err != nil {
				t.Fatalf("LoadEpisodes: %v", err)
			}
			if diff := cmp.Diff([]string{"ep-shared"}, episodeIDs(eps)); diff != "" {
				t.Errorf("conversations mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// episodeIDs returns the ids of every conversation in store, in store order.
func episodeIDs(store *episode.Store) []string {
	var ids []string
	for _, ep := range store.All() {
		ids = append(ids, ep.ID)
	}
	return ids
}

// TestFoldExcludesMentionOnlyRecords verifies a listed person named only as a
// channel member, with no record of their own in the fold, is stripped from the
// channel.
func TestFoldExcludesMentionOnlyRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := NewStore(Dir(dir), nil).Exclude([]string{"slack:u1", "jane@x.com"}); err != nil {
		t.Fatalf("Exclude: %v", err)
	}
	recs := excludeRecords(false)[1:]
	foldExclusionFixture(t, dir, nil, recs, nil, "")
	if got := janeTraces(t, dir, nil); len(got) > 0 {
		t.Errorf("stores still name the listed member: %v", got)
	}
}

// TestPurgeLeavesOthersUnchanged builds the same company twice: once with a
// listed person and a new address joined to them, purged after joining, and
// once from records that never held either. Everyone else must come out the
// same in both, down to every weight and score.
func TestPurgeLeavesOthersUnchanged(t *testing.T) {
	t.Parallel()
	purged := t.TempDir()
	if err := NewStore(Dir(purged), nil).Exclude([]string{"jane@x.com", "slack:u1"}); err != nil {
		t.Fatalf("Exclude: %v", err)
	}
	aliases := filepath.Join(t.TempDir(), "aliases.json")
	if err := os.WriteFile(aliases, []byte(`{"jane@x.com":["jane.new@y.com"]}`), 0o600); err != nil {
		t.Fatalf("write aliases: %v", err)
	}
	foldExclusionFixture(t, purged, nil, excludeRecords(true), nil, aliases)

	// The same records with Jane and her new address removed at the source,
	// and every mention of her gone as a source without her would read.
	var never []connector.Record
	for _, rec := range excludeRecords(false)[1:] {
		rec.Manager = ""
		if len(rec.Members) > 0 {
			rec.Members = []string{"ann@x.com", "raj@x.com"}
		}
		for i := range rec.Links {
			rec.Links[i].Sole = ""
		}
		never = append(never, rec)
	}
	clean := t.TempDir()
	foldExclusionFixture(t, clean, nil, never, nil, "")

	want, err := NewStore(Dir(clean), nil).LoadIndex()
	if err != nil {
		t.Fatalf("load clean: %v", err)
	}
	got, err := NewStore(Dir(purged), nil).LoadIndex()
	if err != nil {
		t.Fatalf("load purged: %v", err)
	}
	if diff := cmp.Diff(want.Graph, got.Graph, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("graph mismatch (-never held +purged):\n%s", diff)
	}
	for _, q := range []string{"billing", "ledger", "invoices", "refunds", "payments"} {
		if diff := cmp.Diff(want.Search(q, 10), got.Search(q, 10), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("search %q mismatch (-never held +purged):\n%s", q, diff)
		}
		if diff := cmp.Diff(want.SearchChannels(q, 10), got.SearchChannels(q, 10), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("channel search %q mismatch (-never held +purged):\n%s", q, diff)
		}
	}
	if diff := cmp.Diff(index.Changes{}, index.Diff(want.Graph, got.Graph), cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("diff between the builds is not empty:\n%s", diff)
	}
}

// TestExclusionsKeepNamesakesApart verifies two people listed under one full name
// stay two people on the list, and that taking one off leaves the other's name on it.
func TestExclusionsKeepNamesakesApart(t *testing.T) {
	t.Parallel()
	e := &Exclusions{}
	for _, id := range []string{"jane.a@x.com", "jane.b@x.com"} {
		if err := e.Add([]string{id}, "Jane Roe"); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if got := e.Len(); got != 2 {
		t.Fatalf("Len = %d, want 2", got)
	}
	if e.Allow("Jane Roe") {
		t.Error("a name took somebody off the list, want an identifier")
	}
	if !e.Allow("jane.a@x.com") {
		t.Fatal("Allow by an identifier found nobody")
	}
	match := e.Matcher()
	if match("jane.a@x.com") || !match("jane.b@x.com") || !match(index.NameKey("JANE  ROE")) {
		t.Error("want only the second Jane Roe and the name left on the list")
	}
}

// TestForgettingANamesakeAgainKeepsThemApart verifies forgetting somebody a second
// time does not join them with another person of the same name on the list, so
// letting one back lets only that one back. The list is in the order of its salted
// hashes, so it tries several salts.
func TestForgettingANamesakeAgainKeepsThemApart(t *testing.T) {
	t.Parallel()
	for range 32 {
		e := &Exclusions{}
		for _, id := range []string{"jane.a@x.com", "jane.b@x.com", "jane.a@x.com"} {
			if err := e.Add([]string{id}, "Jane Roe"); err != nil {
				t.Fatalf("Add: %v", err)
			}
		}
		if got := e.Len(); got != 2 {
			t.Fatalf("Len = %d, want 2", got)
		}
		if !e.Allow("jane.a@x.com") {
			t.Fatal("Allow found nobody")
		}
		if match := e.Matcher(); match("jane.a@x.com") || !match("jane.b@x.com") {
			t.Fatal("letting one Jane Roe back let the other back too")
		}
		// Two identifiers named together are still one person.
		if err := e.Add([]string{"jane.b@x.com", "jroe"}, "Jane Roe"); err != nil {
			t.Fatalf("Add: %v", err)
		}
		if got := e.Len(); got != 1 {
			t.Fatalf("Len = %d after a second identifier, want 1", got)
		}
	}
}
