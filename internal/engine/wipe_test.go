package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/util"
)

// writeWipeFiles creates each name under dir with placeholder content.
func writeWipeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

// TestWipe verifies a wipe lists and removes every whotoask file with its lock
// and temporary siblings, keeps a file whotoask did not write along with the
// directory, and refuses a symlink without removing anything.
func TestWipe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want      error
		Files     []string
		Symlink   string
		WantPlan  []string
		WantLeft  []string
		WantDirOK bool
	}{{ // Test 0: Every kept file, a lock, and a temporary write all go, then the directory.
		Files: []string{
			"index.json", "index.sources.json", "index.state.json", "episodes.json", "feedback.json",
			"facts.json", "changes.json", "refresh.json", "attest.key", "sample.json", "stale.json",
			"saved.json", "saved.json" + util.LockSuffix,
			"history.json", "history.json" + util.LockSuffix,
			"index.json" + util.LockSuffix, "changes.json.tmp-123", "hosts.json",
			"hosts.json" + util.LockSuffix,
		},
		WantPlan: []string{
			"index.json", "index.json" + util.LockSuffix, "index.sources.json", "index.state.json",
			"episodes.json", "feedback.json", "facts.json", "changes.json", "changes.json.tmp-123",
			"refresh.json", "attest.key", "sample.json", "stale.json",
			"saved.json", "saved.json" + util.LockSuffix,
			"history.json", "history.json" + util.LockSuffix,
			"hosts.json", "hosts.json" + util.LockSuffix,
		},
	}, { // Test 1: A file whotoask did not write survives, and so does the directory.
		Files:    []string{"index.json", "notes.txt"},
		WantPlan: []string{"index.json"}, WantLeft: []string{"notes.txt"}, WantDirOK: true,
	}, { // Test 2: A symlink at a kept path stops the plan and nothing is removed.
		Files: []string{"index.json"}, Symlink: "changes.json",
		Want: ErrBadArgs, WantLeft: []string{"changes.json", "index.json"}, WantDirOK: true,
	}, { // Test 3: An empty directory plans nothing and is removed.
		WantPlan: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeWipeFiles(t, dir, test.Files...)
			if test.Symlink != "" {
				target := filepath.Join(t.TempDir(), "elsewhere")
				writeWipeFiles(t, filepath.Dir(target), filepath.Base(target))
				if err := os.Symlink(target, filepath.Join(dir, test.Symlink)); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := PlanWipe(Dir(dir))
			if !errors.Is(err, test.Want) {
				t.Fatalf("PlanWipe error = %v, want %v", err, test.Want)
			}
			if err == nil {
				var got []string
				for _, f := range plan {
					got = append(got, filepath.Base(f))
				}
				if diff := cmp.Diff(test.WantPlan, got, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("plan mismatch (-want +got):\n%s", diff)
				}
				removed, err := Wipe(Dir(dir))
				if err != nil {
					t.Fatalf("Wipe: %v", err)
				}
				byName := cmpopts.SortSlices(func(a, b string) bool { return a < b })
				if diff := cmp.Diff(plan, removed, cmpopts.EquateEmpty(), byName); diff != "" {
					t.Errorf("removed mismatch (-planned +removed):\n%s", diff)
				}
			}
			entries, err := os.ReadDir(dir)
			if errors.Is(err, os.ErrNotExist) {
				if test.WantDirOK {
					t.Error("the directory was removed, want it kept")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !test.WantDirOK {
				t.Error("the directory was kept, want it removed")
			}
			var left []string
			for _, e := range entries {
				left = append(left, e.Name())
			}
			if diff := cmp.Diff(test.WantLeft, left, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("left mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWipeWaitsForTheIndexLock verifies a wipe started while a fold holds the lock
// waits for it and takes what it wrote.
func TestWipeWaitsForTheIndexLock(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeWipeFiles(t, dir, "index.json")
	lock := Dir(dir).Index() + util.LockSuffix
	unlock, err := util.LockFile(lock)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	wiped := make(chan error)
	go func() {
		_, err := Wipe(Dir(dir))
		wiped <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if diff := cmp.Diff([]string{"index.json", "index.json" + util.LockSuffix}, dirNames(t, dir)); diff != "" {
		t.Errorf("a wipe did not wait for the lock (-want +got):\n%s", diff)
	}
	writeWipeFiles(t, dir, "episodes.json")
	unlock()
	if err := <-wiped; err != nil {
		t.Fatalf("Wipe: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory outlived the wipe: %v", err)
	}
}

// TestWipeWaitsForEveryStore verifies a wipe waits for a writer that holds only its
// own store's lock, and that a writer that waited for the wipe brings nothing back.
func TestWipeWaitsForEveryStore(t *testing.T) {
	t.Parallel()
	now := time.Now()
	seeded := func(t *testing.T) (Dir, *Store) {
		t.Helper()
		dir := Dir(filepath.Join(t.TempDir(), "data"))
		store := NewStore(dir, nil)
		if err := store.SaveIndex(index.New()); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordInvocation("jira", "OPS", []string{"--project", "OPS"}, now); err != nil {
			t.Fatal(err)
		}
		return dir, store
	}

	t.Run("a writer that is first", func(t *testing.T) {
		t.Parallel()
		dir, _ := seeded(t)
		unlock, err := util.LockFile(dir.Refresh() + util.LockSuffix)
		if err != nil {
			t.Fatal(err)
		}
		wiped := make(chan error, 1)
		go func() {
			_, err := Wipe(dir)
			wiped <- err
		}()
		select {
		case <-wiped:
			t.Error("the wipe did not wait for the writer")
			wiped <- nil
		case <-time.After(100 * time.Millisecond):
		}
		_ = os.MkdirAll(string(dir), 0o700)
		writeWipeFiles(t, string(dir), "refresh.json")
		unlock()
		if err := <-wiped; err != nil {
			t.Fatalf("Wipe: %v", err)
		}
		if _, err := os.Stat(string(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the directory outlived the wipe: %v", err)
		}
	})

	for name, write := range map[string]func(*Store) error{
		"an attempt":      func(s *Store) error { return s.RecordAttempt("jira", "OPS", now, nil, Try{}) },
		"a failure":       func(s *Store) error { return s.RecordIndexFailure("jira", now, ErrBadArgs, false) },
		"what it got":     func(s *Store) error { return s.RecordFound("jira", "OPS", Outcome{}) },
		"a dropped scope": func(s *Store) error { return s.DropScopes("jira", "NEW") },
	} {
		t.Run(name+" that is second", func(t *testing.T) {
			t.Parallel()
			dir, store := seeded(t)
			// The wipe holds the lock while the writer, which has already seen its
			// record there, waits for it.
			unlock, err := util.LockFile(dir.Refresh() + util.LockSuffix)
			if err != nil {
				t.Fatal(err)
			}
			wrote := make(chan error, 1)
			go func() { wrote <- write(store) }()
			time.Sleep(100 * time.Millisecond)
			if err := os.RemoveAll(string(dir)); err != nil {
				t.Fatal(err)
			}
			unlock()
			if err := <-wrote; err != nil {
				t.Fatalf("write: %v", err)
			}
			if _, err := os.Stat(string(dir)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the writer brought back %v", dirNames(t, string(dir)))
			}
		})
	}
}

// TestSelfAnswerStaysWiped verifies who the token of a run belongs to is not saved
// when a wipe took the index the run built.
func TestSelfAnswerStaysWiped(t *testing.T) {
	t.Parallel()
	dir := Dir(filepath.Join(t.TempDir(), "data"))
	x := &Indexer{Dir: dir, Log: &bytes.Buffer{}}
	if err := x.saveSelfAnswer("jira", []model.ID{"ann@x.com"}); err != nil {
		t.Fatalf("save self: %v", err)
	}
	if _, err := os.Stat(dir.Self()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("who the token belongs to was saved with no index: %v", err)
	}
}

// TestWipeOfNothing verifies a wipe of a missing directory makes none.
func TestWipeOfNothing(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "absent")
	if removed, err := Wipe(Dir(dir)); err != nil || len(removed) != 0 {
		t.Errorf("Wipe = %v, %v; want nothing removed", removed, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a wipe of nothing made the directory: %v", err)
	}
}
