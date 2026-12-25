package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
