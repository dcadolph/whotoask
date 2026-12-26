package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/util"
)

// dirNames returns the names in dir, sorted.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestRemoveTemps verifies every store's leftover temporary files go, the stores
// and files whotoask did not write stay, and a missing directory is no error. The
// directory's name holds characters a file pattern would read as its own.
func TestRemoveTemps(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data [old]")
	if err := Dir(dir).RemoveTemps(); err != nil {
		t.Fatalf("RemoveTemps with no directory: %v", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeWipeFiles(t, dir, "index.json", "index.json.tmp-1", "index.json.tmp-2", "index.sources.json.tmp-3",
		"excluded.json.tmp-4", "notes.txt", "notes.txt.tmp-5")
	if err := Dir(dir).RemoveTemps(); err != nil {
		t.Fatalf("RemoveTemps: %v", err)
	}
	if diff := cmp.Diff([]string{"index.json", "notes.txt", "notes.txt.tmp-5"}, dirNames(t, dir)); diff != "" {
		t.Errorf("files left mismatch (-want +got):\n%s", diff)
	}
}

// TestRemoveTempsWaitsForAWrite verifies the temporary file of a store being
// written under its own lock is left until that write is done with it.
func TestRemoveTempsWaitsForAWrite(t *testing.T) {
	t.Parallel()
	dir := Dir(t.TempDir())
	writeWipeFiles(t, string(dir), "saved.json.tmp-1")
	temp := dir.Saved() + ".tmp-1"
	unlock, err := util.LockFile(dir.Saved() + util.LockSuffix)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	done := make(chan error)
	go func() { done <- dir.RemoveTemps() }()
	time.Sleep(50 * time.Millisecond)
	if err := os.Rename(temp, dir.Saved()); err != nil {
		t.Errorf("the write in progress lost its temporary file: %v", err)
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatalf("RemoveTemps: %v", err)
	}
	if _, err := os.Stat(dir.Saved()); err != nil {
		t.Errorf("the store just written is gone: %v", err)
	}
}

// TestFoldRemovesTemps verifies an index run clears what a killed one left.
func TestFoldRemovesTemps(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeWipeFiles(t, dir, "episodes.json.tmp-1")
	x := &Indexer{Dir: Dir(dir), Now: func() time.Time { return selfAt }}
	if err := x.Fold(context.Background(), excludeRecords(false), FoldParams{Source: excludeSource}); err != nil {
		t.Fatalf("fold: %v", err)
	}
	if found, err := temps(Dir(dir).Episodes()); err != nil || len(found) != 0 {
		t.Errorf("temporary files after the fold = %v, %v; want none", found, err)
	}
}
