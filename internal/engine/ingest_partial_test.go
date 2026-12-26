package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/policy"
)

// testUnits is a source of several units a test controls, read and resumed as
// GitHub reads repositories. Each unit holds one entry for each piece of work,
// the person who did it.
type testUnits struct {
	// work is what each unit holds, oldest first.
	work map[string][]string
	// broken names the units that cannot be read now.
	broken map[string]bool
	// reads counts the fetches, full ones first.
	reads [2]int
	// during runs once, at the end of the next fetch.
	during func()
}

// spec returns the registry entry of a source over u named after GitHub.
func (u *testUnits) spec() SourceSpec {
	return SourceSpec{Name: "github", Incremental: true, New: func(o SourceOptions) (connector.Source, error) {
		return &testUnitsRead{units: u, resume: o.Resume}, nil
	}}
}

// testUnitsRead is one read of a testUnits.
type testUnitsRead struct {
	testResumable
	// units is what is read.
	units *testUnits
	// resume is where each unit resumes.
	resume map[string]connector.Position
}

// Fetch returns one record for each person, over every unit.
func (r *testUnitsRead) Fetch(context.Context) ([]connector.Record, error) {
	r.positions, r.skipped = map[string]connector.Position{}, nil
	if r.resume == nil {
		r.units.reads[0]++
	} else {
		r.units.reads[1]++
	}
	topics := map[string][]string{}
	for _, unit := range slices.Sorted(maps.Keys(r.units.work)) {
		if r.units.broken[unit] {
			r.skipped = append(r.skipped, unit)
			continue
		}
		from, _ := strconv.Atoi(r.resume[unit].Mark)
		work := r.units.work[unit]
		for _, who := range work[from:] {
			topics[who] = append(topics[who], unit)
		}
		r.positions[unit] = connector.Position{Mark: strconv.Itoa(len(work))}
	}
	var recs []connector.Record
	for _, who := range slices.Sorted(maps.Keys(topics)) {
		recs = append(recs, connector.Record{
			Kind: connector.KindPerson, Source: "github", Name: who, Email: who + "@x.com", Weight: 1, Topics: topics[who],
		})
	}
	if during := r.units.during; during != nil {
		r.units.during = nil
		during()
	}
	return recs, nil
}

// run indexes u through x as Index does, over the scope its repositories make.
func (u *testUnits) run(t *testing.T, x *Indexer, args IndexArgs) error {
	t.Helper()
	req := IndexRequest{Source: "github", IndexArgs: args}
	return x.indexOnce(context.Background(), req, u.spec(), x.indexExists(), false)
}

// heldTopics counts how often each topic is held for each person of source.
func heldTopics(t *testing.T, x *Indexer, source string) map[string]int {
	t.Helper()
	ix, err := x.loadIndex()
	if err != nil {
		t.Fatalf("loadIndex: %v", err)
	}
	if err := x.loadSources(ix); err != nil {
		t.Fatalf("loadSources: %v", err)
	}
	out := map[string]int{}
	for _, rec := range ix.SourceRecords(source) {
		for _, topic := range rec.Topics {
			out[rec.Email+" "+topic]++
		}
	}
	return out
}

// TestFullReadKeepsWhatItCouldNotRead follows one repository that cannot be read
// when a full read is due. What it gave stays, new work elsewhere counts once,
// the full read is not tried on every run, and it goes ahead without the
// repository once that has been out of reach for a week.
func TestFullReadKeepsWhatItCouldNotRead(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	u := &testUnits{
		work:   map[string][]string{"acme/api": {"ann", "ann"}, "acme/web": {"bob", "ann"}},
		broken: map[string]bool{},
	}
	clock := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	x := &Indexer{Dir: Dir(t.TempDir()), Now: func() time.Time { return clock }, Log: &bytes.Buffer{}}
	args := IndexArgs{Merge: true, Repos: []string{"acme/api", "acme/web"}}
	steps := []struct {
		After     time.Duration
		Do        func()
		Full      bool
		Shrink    bool
		WantHeld  map[string]int
		WantReads [2]int
	}{{ // Test 0: The first read takes everything.
		Do:        func() {},
		WantHeld:  map[string]int{"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 1},
		WantReads: [2]int{1, 0},
	}, { // Test 1: A week on one repository is out of reach. The other's new work is added.
		After: 8 * day,
		Do: func() {
			u.broken["acme/web"] = true
			u.work["acme/api"] = append(u.work["acme/api"], "bob")
		},
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 1, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{2, 1},
	}, { // Test 2: An hour later the full read is not tried again.
		After: time.Hour, Do: func() {},
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 1, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{2, 2},
	}, { // Test 3: A full read a person asks for is tried, and held back the same way.
		After: time.Hour, Do: func() {}, Full: true,
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 1, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{3, 3},
	}, { // Test 4: The next day the repository answers, and the full read goes through.
		After: day,
		Do: func() {
			u.broken["acme/web"] = false
			u.work["acme/web"] = append(u.work["acme/web"], "bob")
		},
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 2, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{4, 3},
	}, { // Test 5: Gone when the next full read is due, it still stays.
		After: 8 * day, Do: func() { u.broken["acme/web"] = true },
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 2, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{5, 4},
	}, { // Test 6: Out of reach for over a week, the full read goes ahead without it.
		After: 8 * day, Do: func() {},
		WantHeld:  map[string]int{"ann@x.com acme/api": 2, "bob@x.com acme/api": 1},
		WantReads: [2]int{6, 4},
	}, { // Test 7: Back again, it is read whole and counted once.
		After: time.Hour, Do: func() { u.broken["acme/web"] = false },
		WantHeld: map[string]int{
			"ann@x.com acme/api": 2, "ann@x.com acme/web": 1, "bob@x.com acme/web": 2, "bob@x.com acme/api": 1,
		},
		WantReads: [2]int{6, 5},
	}, { // Test 8: A person who accepts less than before gets it at once.
		After: time.Hour, Do: func() { u.broken["acme/web"] = true }, Full: true, Shrink: true,
		WantHeld:  map[string]int{"ann@x.com acme/api": 2, "bob@x.com acme/api": 1},
		WantReads: [2]int{7, 5},
	}}
	for testNum, test := range steps {
		clock = clock.Add(test.After)
		test.Do()
		run := args
		run.Full, run.AllowShrink = test.Full, test.Shrink
		if err := u.run(t, x, run); err != nil {
			t.Fatalf("test %d: %v", testNum, err)
		}
		if diff := cmp.Diff(test.WantHeld, heldTopics(t, x, "github")); diff != "" {
			t.Errorf("test %d: held mismatch (-want +got):\n%s", testNum, diff)
		}
		if diff := cmp.Diff(test.WantReads, u.reads); diff != "" {
			t.Errorf("test %d: full and resumed reads mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestFullReadIsHeldForAWeekAtMost verifies a full read that misses something each
// time it is tried goes ahead a week after it was first held back, though it is a
// different repository every day.
func TestFullReadIsHeldForAWeekAtMost(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	u := &testUnits{work: map[string][]string{}, broken: map[string]bool{}}
	var repos []string
	for i := range 40 {
		repo := fmt.Sprintf("acme/r%02d", i)
		u.work[repo], repos = []string{"ann"}, append(repos, repo)
	}
	clock := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	x := &Indexer{Dir: Dir(t.TempDir()), Now: func() time.Time { return clock }, Log: &bytes.Buffer{}}
	args := IndexArgs{Merge: true, Repos: repos}
	if err := u.run(t, x, args); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(8 * day)
	first, fullAt := clock, time.Time{}
	for i := range 20 {
		clear(u.broken)
		u.broken[repos[i]] = true
		if err := u.run(t, x, args); err != nil {
			t.Fatal(err)
		}
		st, err := x.loadState()
		if err != nil {
			t.Fatal(err)
		}
		for _, wm := range st.Watermarks {
			if wm.FullAt.After(first.Add(-day)) && fullAt.IsZero() {
				fullAt = clock
			}
		}
		clock = clock.Add(day + time.Minute)
	}
	if fullAt.IsZero() {
		t.Fatal("twenty days on, the full read is still held back")
	}
	if held := fullAt.Sub(first); held < 6*day || held > 9*day {
		t.Errorf("the full read was held back for %v, want about a week", held)
	}
}

// TestFullReadThatLeavesOutIsRefused verifies a full read that cannot be made up
// for by an increment changes nothing when it could not read something the index
// holds: a run that replaces the index, and one over a changed set of
// repositories.
func TestFullReadThatLeavesOutIsRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Args   IndexArgs
		Broken string
		Want   error
	}{{ // Test 0: A replace that could not read one of the two.
		Args: IndexArgs{Repos: []string{"acme/api", "acme/web"}}, Broken: "acme/web", Want: ErrShrunkSource,
	}, { // Test 1: A wider set that could not read one held before.
		Args:   IndexArgs{Merge: true, Repos: []string{"acme/api", "acme/web", "acme/new"}},
		Broken: "acme/web", Want: ErrShrunkSource,
	}, { // Test 2: A wider set that could not read only the new one.
		Args:   IndexArgs{Merge: true, Repos: []string{"acme/api", "acme/web", "acme/new"}},
		Broken: "acme/new",
	}, { // Test 3: The same as test 1 for a person who accepts it.
		Args:   IndexArgs{Merge: true, AllowShrink: true, Repos: []string{"acme/api", "acme/web", "acme/new"}},
		Broken: "acme/web",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			u := &testUnits{work: map[string][]string{"acme/api": {"ann"}, "acme/web": {"bob"}}, broken: map[string]bool{}}
			x := &Indexer{Dir: Dir(t.TempDir()), Log: &bytes.Buffer{}}
			if err := u.run(t, x, IndexArgs{Merge: true, Repos: []string{"acme/api", "acme/web"}}); err != nil {
				t.Fatal(err)
			}
			before := heldTopics(t, x, "github")
			if len(test.Args.Repos) > 2 {
				u.work["acme/new"] = []string{"cy"}
			}
			u.broken[test.Broken] = true
			err := u.run(t, x, test.Args)
			if !errors.Is(err, test.Want) {
				t.Fatalf("error = %v, want %v", err, test.Want)
			}
			if test.Want == nil {
				return
			}
			if diff := cmp.Diff(before, heldTopics(t, x, "github")); diff != "" {
				t.Errorf("a refused read changed the index (-want +got):\n%s", diff)
			}
			if strings.Contains(err.Error(), "--") || !strings.Contains(err.Error(), test.Broken) {
				t.Errorf("an app shows %q, want it to name %s and no flag", err, test.Broken)
			}
			if !strings.Contains(Detail(err), "--allow-shrink") {
				t.Errorf("the command line prints %q, want the flag that settles it", Detail(err))
			}
		})
	}
}

// TestIncrementSavesOnlyWhatItResumedFrom verifies an increment is not saved when
// another run moved the positions it read from, and that a run whose saved
// positions outlived the records they stand for is told to read everything.
func TestIncrementSavesOnlyWhatItResumedFrom(t *testing.T) {
	t.Parallel()
	args := IndexArgs{Merge: true, Repos: []string{"acme/api"}}
	first := func(t *testing.T) (*testUnits, *Indexer) {
		t.Helper()
		u := &testUnits{work: map[string][]string{"acme/api": {"ann"}, "acme/web": {"bob", "bob"}}}
		x := &Indexer{Dir: Dir(t.TempDir()), Log: &bytes.Buffer{}}
		if err := u.run(t, x, args); err != nil {
			t.Fatal(err)
		}
		u.work["acme/api"] = append(u.work["acme/api"], "cy")
		return u, x
	}

	t.Run("another run saved first", func(t *testing.T) {
		t.Parallel()
		u, x := first(t)
		u.during = func() {
			if err := u.run(t, x, args); err != nil {
				t.Errorf("the other run: %v", err)
			}
		}
		if err := u.run(t, x, args); !errors.Is(err, errMoved) {
			t.Fatalf("error = %v, want %v", err, errMoved)
		}
		if got := heldTopics(t, x, "github")["cy@x.com acme/api"]; got != 1 {
			t.Errorf("one new piece of work is counted %d times, want 1", got)
		}
	})

	t.Run("the records are gone", func(t *testing.T) {
		t.Parallel()
		u, x := first(t)
		x.SingleScope = true
		if err := u.run(t, x, IndexArgs{Merge: true, Repos: []string{"acme/web"}}); err != nil {
			t.Fatal(err)
		}
		// Every read of the fake takes both, so the narrower scope is told apart by
		// its key alone.
		if diff := cmp.Diff(map[string]int{"repos:acme/web": 3}, heldScopes(t, x, "github")); diff != "" {
			t.Fatalf("held scopes mismatch (-want +got):\n%s", diff)
		}
		if err := u.run(t, x, args); !errors.Is(err, errNotHeld) {
			t.Fatalf("error = %v, want %v", err, errNotHeld)
		}
	})

	t.Run("the index was not saved with them", func(t *testing.T) {
		t.Parallel()
		u, x := first(t)
		st, err := x.loadState()
		if err != nil {
			t.Fatal(err)
		}
		if err := x.setPending(st.Watermarks); err != nil {
			t.Fatal(err)
		}
		reads := u.reads
		if err := u.run(t, x, args); err != nil {
			t.Fatal(err)
		}
		if u.reads[0] != reads[0]+1 {
			t.Errorf("reads went from %v to %v, want one more full read", reads, u.reads)
		}
		if err := u.run(t, x, args); err != nil {
			t.Fatal(err)
		}
		if u.reads[1] != reads[1]+1 {
			t.Errorf("reads went from %v to %v, want the run after that to resume", reads, u.reads)
		}
	})
}

// TestReadOfNothing verifies what a full merged read that returns nothing does.
// It never empties what the index holds unless the person accepts that.
func TestReadOfNothing(t *testing.T) {
	t.Parallel()
	keep := func(string) (bool, error) { return false, nil }
	replace := func(string) (bool, error) { return true, nil }
	tests := []struct {
		Source     string
		Scope      string
		Supersede  func(string) (bool, error)
		Shrink     bool
		Quiet      bool
		WantResult map[string]int
		Want       error
	}{{ // Test 0: The same scope came back empty.
		Source: "org-csv", Scope: "file:a.csv", Supersede: keep,
		WantResult: map[string]int{"file:a.csv": 3, "file:b.csv": 2}, Want: ErrNoRecords,
	}, { // Test 1: A new pick came back empty, where picking one drops the others.
		Source: "org-csv", Scope: "file:c.csv", Supersede: replace,
		WantResult: map[string]int{"file:a.csv": 3, "file:b.csv": 2}, Want: ErrNoRecords,
	}, { // Test 2: A new file beside the others takes the place of nothing.
		Source: "org-csv", Scope: "file:c.csv", Supersede: keep,
		WantResult: map[string]int{"file:a.csv": 3, "file:b.csv": 2},
	}, { // Test 3: The person says the file really is empty.
		Source: "org-csv", Scope: "file:a.csv", Supersede: keep, Shrink: true,
		WantResult: map[string]int{"file:b.csv": 2},
	}, { // Test 4: The person says the new pick really is empty.
		Source: "org-csv", Scope: "file:c.csv", Supersede: replace, Shrink: true,
		WantResult: map[string]int{},
	}, { // Test 5: A repository with no commits in the window keeps what it gave.
		Source: "org-csv", Scope: "file:a.csv", Supersede: keep, Quiet: true,
		WantResult: map[string]int{"file:a.csv": 3, "file:b.csv": 2},
	}, { // Test 6: A quiet new pick still does not take the place of the others.
		Source: "org-csv", Scope: "file:c.csv", Supersede: replace, Quiet: true,
		WantResult: map[string]int{"file:a.csv": 3, "file:b.csv": 2}, Want: ErrNoRecords,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			x := &Indexer{Dir: Dir(t.TempDir()), Policy: policy.New(policy.Open, false), Log: &bytes.Buffer{}}
			for scope, n := range map[string]int{"file:a.csv": 3, "file:b.csv": 2} {
				err := x.Fold(context.Background(), scopedPeople("org-csv", scope, n), FoldParams{
					Merge: true, Source: "org-csv", Scope: scope, Supersede: keep,
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			err := x.Fold(context.Background(), nil, FoldParams{
				Merge: true, Source: test.Source, Scope: test.Scope, Supersede: test.Supersede,
				AllowShrink: test.Shrink, run: &foldRun{quiet: test.Quiet},
			})
			if !errors.Is(err, test.Want) {
				t.Fatalf("error = %v, want %v", err, test.Want)
			}
			if err != nil && strings.Contains(err.Error(), "--") {
				t.Errorf("an app shows %q, want no flag in it", err)
			}
			if diff := cmp.Diff(test.WantResult, heldScopes(t, x, "org-csv")); diff != "" {
				t.Errorf("held scopes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
