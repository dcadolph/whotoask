package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/state"
)

// heldPeople returns who git gave the index anything for.
func heldPeople(t *testing.T, x *Indexer) map[string]bool {
	t.Helper()
	people := map[string]bool{}
	for held := range heldTopics(t, x, "git") {
		who, _, _ := strings.Cut(held, " ")
		people[who] = true
	}
	return people
}

// grownRepo returns a repository whose index holds far more of it than one full
// read takes: each refresh added the few commits since the one before, by people
// who made no other.
func grownRepo(t *testing.T) (*testRepo, *Indexer) {
	t.Helper()
	const atOnce = 4
	r, x := newTestRepo(t, filepath.Join(t.TempDir(), "a")), gitIndexer(t)
	for i := range 4 * atOnce {
		r.commit(fmt.Sprintf("Dev%d", i), "ledger")
		switch {
		case i == atOnce-1:
			indexRepos(t, x, IndexArgs{MaxCommits: atOnce}, r.dir)
		case i%atOnce == atOnce-1:
			refreshGit(t, x)
		}
	}
	if held := heldPeople(t, x); len(held) != 4*atOnce {
		t.Fatalf("the refreshes left %d people, want %d", len(held), 4*atOnce)
	}
	return r, x
}

// makeFull makes the next refresh of the repositories at paths read them whole, as
// the first one after an update does.
func makeFull(t *testing.T, x *Indexer, paths ...string) {
	t.Helper()
	err := x.updateState(func(st *state.State) bool {
		for _, path := range paths {
			wm, ok := st.Get("git", "repo:"+path)
			if !ok {
				t.Fatalf("no saved position for %s", path)
			}
			wm.Shape = 1
			st.Set(wm)
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestForcedFullGitReadMayBeSmaller verifies a refresh that has to read a repository
// whole goes through though the index held more commits than one read takes, since
// nothing failed and the person has no flag to pass.
func TestForcedFullGitReadMayBeSmaller(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Force func(t *testing.T, r *testRepo, x *Indexer)
		Name  string
		Want  string
	}{{ // Test 0: The first refresh after an update.
		Name: "an update", Want: "dev15@x.com",
		Force: func(t *testing.T, r *testRepo, x *Indexer) { t.Helper(); makeFull(t, x, r.dir) },
	}, { // Test 1: The newest commit was written again.
		Name: "an amend", Want: "dev15@x.com",
		Force: func(_ *testing.T, r *testRepo, _ *Indexer) {
			r.git("Dev15", "commit", "--quiet", "--amend", "-m", "Say it better")
		},
	}, { // Test 2: A force-push dropped the newest commits and put another there.
		Name: "a rewritten branch", Want: "eve@x.com",
		Force: func(_ *testing.T, r *testRepo, _ *Indexer) {
			r.git("Eve", "reset", "--quiet", "--hard", "HEAD~2")
			r.commit("Eve", "payments")
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r, x := grownRepo(t)
			test.Force(t, r, x)
			refreshGit(t, x)
			held := heldPeople(t, x)
			if !held[test.Want] {
				t.Errorf("after %s the index holds %v, want %s\n%s", test.Name, held, test.Want, x.Log)
			}
			r.commit("Fay", "billing")
			refreshGit(t, x)
			if after := heldPeople(t, x); !after["fay@x.com"] || len(after) != len(held)+1 {
				t.Errorf("the refresh after that holds %v, want one more than %v", after, held)
			}
		})
	}
}

// TestFullGitReadCutShortIsRefused verifies the size guard still stands for a full
// read that did not reach everything: a repository beside it that would not open, a
// clone made again without its history, and a full read a person asked for.
func TestFullGitReadCutShortIsRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cut func(t *testing.T, r *testRepo, x *Indexer) error
	}{{ // Test 0: The clone was made again with only its newest commits.
		Cut: func(t *testing.T, r *testRepo, x *Indexer) error {
			t.Helper()
			full := r.dir + "-full"
			for range 5 {
				r.commit("Eve", "payments")
			}
			if err := os.Rename(r.dir, full); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("git", "clone", "--quiet", "--depth", "3", "file://"+full, r.dir).CombinedOutput()
			if err != nil {
				t.Fatalf("clone: %v\n%s", err, out)
			}
			_, err = x.Refresh(context.Background(), []string{"git"}, time.Now())
			return err
		},
	}, { // Test 1: A person asked for a full read and can pass the flag that settles it.
		Cut: func(t *testing.T, r *testRepo, x *Indexer) error {
			t.Helper()
			return x.Index(context.Background(), IndexRequest{Source: "git", IndexArgs: IndexArgs{
				Merge: true, Full: true, MaxCommits: 4, RepoPaths: []string{r.dir},
			}})
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r, x := grownRepo(t)
			before := len(heldPeople(t, x))
			err := test.Cut(t, r, x)
			if err == nil {
				t.Errorf("a read that did not reach everything went through\n%s", x.Log)
			}
			if after := len(heldPeople(t, x)); after != before {
				t.Errorf("held %d people after a refused read, want %d", after, before)
			}
		})
	}
}

// TestFullGitReadBesideAMissingRepositoryKeepsAll verifies a forced full read that
// could not open one of two repositories leaves what both gave in place.
func TestFullGitReadBesideAMissingRepositoryKeepsAll(t *testing.T) {
	t.Parallel()
	r, x := grownRepo(t)
	b := newTestRepo(t, filepath.Join(t.TempDir(), "b"))
	b.commit("Owen", "payments")
	indexRepos(t, x, IndexArgs{Merge: true, MaxCommits: 4}, r.dir, b.dir)
	before := heldPeople(t, x)
	if err := os.Rename(b.dir, b.dir+"-away"); err != nil {
		t.Fatal(err)
	}
	makeFull(t, x, r.dir, b.dir)
	_, _ = x.Refresh(context.Background(), []string{"git"}, time.Now()) //nolint:errcheck // Either answer is fine; the index says whether it held.
	if after := heldPeople(t, x); len(after) < len(before) || !after["owen@x.com"] {
		t.Errorf("held %d people, had %d, want all of them kept\n%s", len(after), len(before), x.Log)
	}
}
