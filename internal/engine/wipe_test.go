package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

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
