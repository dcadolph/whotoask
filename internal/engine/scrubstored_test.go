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
	"github.com/dcadolph/whotoask/internal/state"
	"github.com/dcadolph/whotoask/internal/vault"
)

// storedKey is a credential an earlier version stored, and storedStandIn the
// word of the same length that stands in for it until the files are written,
// since nothing here writes one down any more.
const (
	storedKey     = "akiaiosfodnn7example"
	storedStandIn = "akiaabcdefghijklmnop"
)

// oldDir returns a data directory as an earlier version left it, sealed under c
// when that is set: a credential among the topics and terms of the index and in
// the title and the kept words of a conversation.
func oldDir(t *testing.T, c vault.Codec) Dir {
	t.Helper()
	dir := Dir(t.TempDir())
	store := NewStore(dir, c)
	ix := index.New()
	ix.Build([]connector.Record{
		{
			Source: "jira", Email: "ann@corp.com", Name: "Ann Lee", WeakTopics: []string{"ledger", storedStandIn},
			Terms: []string{"rotat", storedStandIn}, Title: "Engineer",
		},
		{Source: "org-csv", Scope: "file:people.csv", Email: "ben@corp.com", Name: "Ben Ray", Topics: []string{"payroll"}},
	})
	if err := store.SaveIndex(ix); err != nil {
		t.Fatalf("save index: %v", err)
	}
	eps := episode.New()
	eps.Add(episode.Episode{
		ID: "jira:OPS-1", Source: "jira", Kind: episode.KindIssue, Title: "Rotate " + storedStandIn,
		Participants: []model.ID{"ann@corp.com"}, Occurred: time.Now(),
		Archive: []episode.Note{{Author: "ann@corp.com", Text: "the ledger key is " + storedStandIn}},
	})
	if err := store.SaveEpisodes(eps); err != nil {
		t.Fatalf("save episodes: %v", err)
	}
	if err := store.SaveState(state.New()); err != nil {
		t.Fatalf("save state: %v", err)
	}
	for _, path := range []string{dir.Index(), dir.Sources(), dir.Episodes()} {
		plain := strings.ReplaceAll(readStored(t, path, c), storedStandIn, strings.ToUpper(storedKey))
		raw := []byte(strings.ReplaceAll(plain, `"`+strings.ToUpper(storedKey)+`"`, `"`+storedKey+`"`))
		if c != nil {
			var err error
			if raw, err = c.Encode(raw); err != nil {
				t.Fatalf("seal: %v", err)
			}
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	return dir
}

// readStored returns what a stored file holds, opened with c when that is set.
func readStored(t *testing.T, path string, c vault.Codec) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if c != nil {
		if !bytes.HasPrefix(raw, []byte("WHOTOASK")) {
			t.Fatalf("%s is not sealed", filepath.Base(path))
		}
		if raw, err = c.Decode(raw); err != nil {
			t.Fatalf("open: %v", err)
		}
	}
	return string(raw)
}

// TestStoredCredentialsGoOnFirstRun checks the first run over data an earlier
// version stored takes the credentials out of it, though its source cannot be
// read, keeps everything else and the seal, and looks once.
func TestStoredCredentialsGoOnFirstRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]vault.Codec{"plain": nil, "sealed": testKeyCodec(t)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := oldDir(t, c)
			if !strings.Contains(readStored(t, dir.Sources(), c), storedKey) {
				t.Fatal("the old data holds no credential to begin with")
			}
			var log bytes.Buffer
			x := &Indexer{Dir: dir, Log: &log, Codec: func() (vault.Codec, error) { return c, nil }}
			req := IndexRequest{Source: "org-csv", IndexArgs: IndexArgs{
				File: filepath.Join(t.TempDir(), "gone.csv"), Merge: true, HalfLifeDays: 180,
			}}
			if err := x.Index(context.Background(), req); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Index = %v, want the missing file", err)
			}
			if !strings.Contains(log.String(), "took out passwords and keys") {
				t.Errorf("log = %q, want it to say what was taken out", log.String())
			}
			for _, path := range []string{dir.Index(), dir.Sources(), dir.Episodes()} {
				if held := readStored(t, path, c); strings.Contains(strings.ToLower(held), storedKey) {
					t.Errorf("%s still holds the credential", filepath.Base(path))
				}
			}

			store := NewStore(dir, c)
			ix, err := store.LoadIndex()
			if err != nil {
				t.Fatalf("load index: %v", err)
			}
			for query, want := range map[string]int{"ledger": 1, "rotate": 1, "payroll": 1, storedKey: 0} {
				if got := len(ix.Search(query, 5)); got != want {
					t.Errorf("%q finds %d people, want %d", query, got, want)
				}
			}
			eps, err := store.LoadEpisodes()
			if err != nil {
				t.Fatalf("load episodes: %v", err)
			}
			ep, _ := eps.Episode("jira:OPS-1")
			if ep.Title != "Rotate [redacted]" || ep.Archive[0].Text != "the ledger key is [redacted]" {
				t.Errorf("episode = %+v, want the credential redacted and the rest kept", ep)
			}

			before, _ := os.ReadFile(dir.Index())
			log.Reset()
			if err := x.Index(context.Background(), req); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("second Index = %v, want the missing file", err)
			}
			after, _ := os.ReadFile(dir.Index())
			if !bytes.Equal(before, after) || strings.Contains(log.String(), "took out") {
				t.Error("the second run looked over the stored text again")
			}
		})
	}
}

// TestResumeReadsOnceAfterTextShapeChange checks a position saved before the
// stored text had its current shape is not resumed from, so the next run reads
// the source in full.
func TestResumeReadsOnceAfterTextShapeChange(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for shape, want := range map[int]bool{textShape - 1: false, textShape: true} {
		dir := Dir(t.TempDir())
		if err := os.WriteFile(dir.Index(), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		st := state.New()
		st.Set(state.Watermark{
			Source: "jira", Scope: "OPS", FullAt: now, Shape: shape, Units: map[string]state.Unit{"": {Cursor: now}},
		})
		if err := NewStore(dir, nil).SaveState(st); err != nil {
			t.Fatal(err)
		}
		x := &Indexer{Dir: dir}
		req := &IndexRequest{Source: "jira", IndexArgs: IndexArgs{Merge: true}}
		_, incremental, err := x.resume(req, true, "OPS")
		if err != nil || incremental != want {
			t.Errorf("shape %d resumes = %v, %v, want %v", shape, incremental, err, want)
		}
		if err := x.savePositions("jira", "OPS", false, false, &testResumable{
			positions: map[string]connector.Position{"": {Cursor: now}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, incremental, err = x.resume(req, true, "OPS"); err != nil || !incremental {
			t.Errorf("after a full read, resume = %v, %v, want an incremental one", incremental, err)
		}
	}
}

// weighedDir returns a data directory as an earlier version left it, built months ago
// with halfLife in days: one person whose work on billing is three years old, one who
// worked on it the week it was built, and a credential among the topics. The index
// says what it was built with only when recorded is set, as an older one does not.
func weighedDir(t *testing.T, c vault.Codec, halfLife int, recorded bool) Dir {
	t.Helper()
	built := time.Now().Add(-100 * 24 * time.Hour)
	at := index.WithNow(func() time.Time { return built })
	dir := Dir(t.TempDir())
	ix := index.New(at)
	ix.SetHalfLife(time.Duration(halfLife) * 24 * time.Hour)
	ix.Build([]connector.Record{
		{
			Source: "jira", Email: "old@corp.com", Name: "Ann Lee", Topics: []string{"billing"}, Weight: 9,
			Time: built.AddDate(-3, 0, 0),
		},
		{
			Source: "jira", Email: "new@corp.com", Name: "Ben Ray", Topics: []string{"billing", storedStandIn}, Weight: 3,
			Time: built.Add(-time.Hour),
		},
	})
	if err := ix.Save(dir.Index(), at, index.WithCodec(c)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir.Index(), dir.Sources()} {
		var held map[string]any
		plain := strings.ReplaceAll(readStored(t, path, c), storedStandIn, storedKey)
		if err := json.Unmarshal([]byte(plain), &held); err != nil {
			t.Fatal(err)
		}
		if !recorded {
			delete(held, "half_life")
		}
		raw, err := json.Marshal(held)
		if err == nil && c != nil {
			raw, err = c.Encode(raw)
		}
		if err == nil {
			err = os.WriteFile(path, raw, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// billingWeights returns what each person weighs on billing.
func billingWeights(t *testing.T, store *Store) map[string]float64 {
	t.Helper()
	ix, err := store.LoadIndex()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for id, p := range ix.Graph.People {
		out[string(id)] = p.Topics["billing"]
	}
	return out
}

// TestCleanKeepsWeights verifies taking an old credential out leaves everybody's
// weight as it was, whichever half-life the index was built with and whoever asks:
// the app that opens it, or a run given another half-life.
func TestCleanKeepsWeights(t *testing.T) {
	t.Parallel()
	near := cmpopts.EquateApprox(1e-6, 0)
	tests := []struct {
		// HalfLife is what the index was built with, in days.
		HalfLife int
		// Flags are the flags of the recorded run, none when nil.
		Flags []string
		// Recorded is whether the index says its half-life.
		Recorded bool
	}{
		{HalfLife: 180},                    // Test 0: Nothing says, so it is the default.
		{HalfLife: 180, Flags: []string{}}, // Test 1: The recorded run took the default.
		{HalfLife: 700, Flags: []string{"--half-life-days", "700"}}, // Test 2: The recorded run says.
		{HalfLife: 0, Flags: []string{"--half-life-days", "0"}},     // Test 3: The recorded run switched it off.
		{HalfLife: 365, Flags: []string{}, Recorded: true},          // Test 4: The index says, and wins.
		{HalfLife: 0, Recorded: true},                               // Test 5: The index says it was off.
	}
	for name, c := range map[string]vault.Codec{"plain": nil, "sealed": testKeyCodec(t)} {
		for testNum, test := range tests {
			t.Run(fmt.Sprintf("%s test %d", name, testNum), func(t *testing.T) {
				t.Parallel()
				dir := weighedDir(t, c, test.HalfLife, test.Recorded)
				store := NewStore(dir, c)
				if test.Flags != nil {
					if err := store.RecordInvocation("jira", "OPS", test.Flags, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				before := billingWeights(t, store)
				x := &Indexer{Dir: dir, Log: &bytes.Buffer{}, Codec: func() (vault.Codec, error) { return c, nil }}
				x.ScrubStored()
				if strings.Contains(readStored(t, dir.Index(), c), storedKey) {
					t.Fatal("the credential is still there")
				}
				if diff := cmp.Diff(before, billingWeights(t, store), near); diff != "" {
					t.Errorf("the clean moved weights (-before +after):\n%s", diff)
				}
			})
		}
	}
}

// TestCleanLoadedShowsNoCredential verifies an index and conversations loaded while
// their files still hold a credential are clean in memory, with the source records and
// without them, and that the files are left for a run to clean.
func TestCleanLoadedShowsNoCredential(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, path string){
		"whole": func(*testing.T, string) {},
		"no source records": func(t *testing.T, path string) {
			t.Helper()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"torn source records": func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(`{"sources":`), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := oldDir(t, nil)
			spoil(t, dir.Sources())
			stored := readStored(t, dir.Index(), nil)
			store := NewStore(dir, nil)
			ix, err := store.LoadIndex()
			if err != nil {
				t.Fatal(err)
			}
			store.CleanIndex(ix)
			eps, err := store.LoadEpisodes()
			if err != nil {
				t.Fatal(err)
			}
			store.CleanEpisodes(eps)
			for query, want := range map[string]int{"ledger": 1, "payroll": 1, storedKey: 0} {
				if got := len(ix.Search(query, 5)); got != want {
					t.Errorf("%q finds %d people, want %d", query, got, want)
				}
			}
			held, err := json.Marshal(ix.Graph)
			if err != nil {
				t.Fatal(err)
			}
			ep, _ := eps.Episode("jira:OPS-1")
			if all := fmt.Sprintf("%s %+v", held, ep); strings.Contains(strings.ToLower(all), storedKey) {
				t.Errorf("what was loaded still holds the credential: %s", all)
			}
			// Saving a cleaned copy in full shows what else it holds, such as search terms.
			copied := Dir(t.TempDir())
			if err := ix.Save(copied.Index()); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.ToLower(readStored(t, copied.Index(), nil)), storedKey) {
				t.Error("the loaded index still holds the credential among its terms")
			}
			if readStored(t, dir.Index(), nil) != stored {
				t.Error("loading to answer a question changed the stored index")
			}
		})
	}
}
