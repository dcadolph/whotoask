package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/state"
)

// testRepo is a git repository a test commits to, an hour between commits.
type testRepo struct {
	// t is the running test.
	t *testing.T
	// dir is the working copy.
	dir string
	// at is when the last commit was made.
	at time.Time
}

// newTestRepo returns a repository at dir on main, whose first commit will be
// sixty days old.
func newTestRepo(t *testing.T, dir string) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &testRepo{t: t, dir: dir, at: time.Now().Add(-60 * 24 * time.Hour)}
	r.git("Owner", "init", "--quiet", "-b", "main")
	return r
}

// git runs one git command as who at the repository's current time.
func (r *testRepo) git(who string, args ...string) {
	r.t.Helper()
	email, stamp := strings.ToLower(who)+"@x.com", r.at.Format(time.RFC3339)
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME="+who, "GIT_AUTHOR_EMAIL="+email, "GIT_AUTHOR_DATE="+stamp,
		"GIT_COMMITTER_NAME="+who, "GIT_COMMITTER_EMAIL="+email, "GIT_COMMITTER_DATE="+stamp)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// commit adds a line to a file in area and commits it as who.
func (r *testRepo) commit(who, area string) {
	r.t.Helper()
	r.at = r.at.Add(time.Hour)
	path := filepath.Join(r.dir, area, strings.ToLower(who)+".go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	held, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, append(held, r.at.String()+"\n"...), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.git(who, "add", "-A")
	r.git(who, "commit", "--quiet", "-m", "Change "+area)
}

// squash puts what branch holds on main as one commit by who and deletes it.
func (r *testRepo) squash(who, branch string) {
	r.t.Helper()
	r.at = r.at.Add(time.Hour)
	r.git(who, "checkout", "--quiet", "main")
	r.git(who, "merge", "--quiet", "--squash", branch)
	r.git(who, "commit", "--quiet", "-m", "Land "+branch)
	r.git(who, "branch", "--quiet", "-D", branch)
}

// gitIndexer returns an indexer over a fresh directory that records its runs, so
// a refresh replays them.
func gitIndexer(t *testing.T) *Indexer {
	t.Helper()
	x := &Indexer{Dir: Dir(t.TempDir()), Policy: policy.Default(), Log: &bytes.Buffer{}}
	return x
}

// indexRepos indexes paths together through x and records the run for a refresh.
func indexRepos(t *testing.T, x *Indexer, args IndexArgs, paths ...string) {
	t.Helper()
	flags := make([]string, 0, 2*len(paths)+2)
	if args.MaxCommits > 0 {
		flags = append(flags, "--max-commits", strconv.Itoa(args.MaxCommits))
	}
	for _, p := range paths {
		flags = append(flags, "--repo-path", p)
	}
	run := *x
	run.Record = func(source, scope string) error {
		return NewStore(x.Dir, nil).RecordInvocation(source, scope, flags, time.Now())
	}
	args.RepoPaths = paths
	if err := run.Index(context.Background(), IndexRequest{Source: "git", IndexArgs: args}); err != nil {
		t.Fatalf("index %v: %v\n%s", paths, err, x.Log)
	}
}

// wantAsRead checks that x holds what an index built from paths today holds.
func wantAsRead(t *testing.T, when string, x *Indexer, paths ...string) {
	t.Helper()
	clean := gitIndexer(t)
	indexRepos(t, clean, IndexArgs{}, paths...)
	if diff := cmp.Diff(heldTopics(t, clean, "git"), heldTopics(t, x, "git")); diff != "" {
		t.Errorf("%s: counts differ from a clean read (-want +got):\n%s\n%s", when, diff, x.Log)
	}
}

// refreshGit refreshes x and fails the test when it fails.
func refreshGit(t *testing.T, x *Indexer) {
	t.Helper()
	if _, err := x.Refresh(context.Background(), []string{"git"}, time.Now()); err != nil {
		t.Fatalf("refresh: %v\n%s", err, x.Log)
	}
}

// TestGitRefreshCountsAsCleanRead verifies refreshes of watched clones hold what
// a clean read of them holds, whatever happened to the branch that was checked
// out when they were last read.
func TestGitRefreshCountsAsCleanRead(t *testing.T) {
	t.Parallel()

	t.Run("branches squashed onto main", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		r, other := newTestRepo(t, filepath.Join(dir, "a")), newTestRepo(t, filepath.Join(dir, "b"))
		r.commit("Bea", "billing")
		other.commit("Owen", "billing")
		x := gitIndexer(t)
		indexRepos(t, x, IndexArgs{}, r.dir, other.dir)
		for _, branch := range []string{"one", "two", "three"} {
			r.git("Ann", "checkout", "--quiet", "-b", branch)
			r.commit("Ann", "ledger")
			r.commit("Ann", "ledger")
			refreshGit(t, x)
			wantAsRead(t, "on "+branch, x, r.dir, other.dir)
			r.squash("Ann", branch)
			other.commit("Owen", "payments")
			refreshGit(t, x)
			wantAsRead(t, "after "+branch, x, r.dir, other.dir)
		}
	})

	t.Run("history rewritten", func(t *testing.T) {
		t.Parallel()
		r := newTestRepo(t, t.TempDir())
		for range 3 {
			r.commit("Bea", "billing")
		}
		x := gitIndexer(t)
		indexRepos(t, x, IndexArgs{}, r.dir)
		r.git("Bea", "commit", "--quiet", "--amend", "-m", "Say it better")
		refreshGit(t, x)
		wantAsRead(t, "after an amend", x, r.dir)
		refreshGit(t, x)
		wantAsRead(t, "after one more refresh", x, r.dir)
	})

	t.Run("merged commits an older version stepped over", func(t *testing.T) {
		t.Parallel()
		r := newTestRepo(t, t.TempDir())
		r.commit("Bea", "billing")
		x := gitIndexer(t)
		indexRepos(t, x, IndexArgs{}, r.dir)
		r.git("Ann", "checkout", "--quiet", "-b", "topic")
		r.commit("Ann", "ledger")
		r.commit("Ann", "ledger")
		r.git("Ann", "checkout", "--quiet", "main")
		r.at = r.at.Add(time.Hour)
		r.git("Bea", "merge", "--quiet", "--no-ff", "-m", "Merge pull request #7 from acme/topic", "topic")
		// An older version moved its position to the merge and saved none of what the
		// merge brought in.
		head, err := exec.Command("git", "-C", r.dir, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		err = x.updateState(func(st *state.State) bool {
			st.Set(state.Watermark{
				Source: "git", Scope: "repo:" + r.dir, Mark: strings.TrimSpace(string(head)), Complete: true, Shape: 1,
			})
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		refreshGit(t, x)
		wantAsRead(t, "after the upgrade", x, r.dir)
		if n := heldTopics(t, x, "git")["ann@x.com ledger"]; n == 0 {
			t.Error("the merged commits are still missing")
		}
		refreshGit(t, x)
		wantAsRead(t, "after one more refresh", x, r.dir)
	})

	t.Run("a folder of repositories beside a repository", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a := newTestRepo(t, filepath.Join(dir, "all", "a"))
		b, c := newTestRepo(t, filepath.Join(dir, "all", "b")), newTestRepo(t, filepath.Join(dir, "c"))
		for _, r := range []*testRepo{a, b, c} {
			r.commit("Bea", "billing")
		}
		paths := []string{filepath.Join(dir, "all"), c.dir}
		x := gitIndexer(t)
		indexRepos(t, x, IndexArgs{}, paths...)
		b.commit("Ann", "ledger")
		c.commit("Ann", "ledger")
		for _, when := range []string{"the first refresh", "the second refresh"} {
			refreshGit(t, x)
			wantAsRead(t, when, x, paths...)
		}
	})

	t.Run("one repository recorded alone and with another", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a, b := newTestRepo(t, filepath.Join(dir, "a")), newTestRepo(t, filepath.Join(dir, "b"))
		a.commit("Bea", "billing")
		b.commit("Owen", "payments")
		x := gitIndexer(t)
		indexRepos(t, x, IndexArgs{}, a.dir)
		indexRepos(t, x, IndexArgs{Merge: true}, a.dir, b.dir)
		wantAsRead(t, "after both runs", x, a.dir, b.dir)
		a.git("Bea", "commit", "--quiet", "--amend", "-m", "Say it better")
		a.commit("Ann", "ledger")
		refreshGit(t, x)
		wantAsRead(t, "after an amend", x, a.dir, b.dir)
	})
}

// TestGitFullReadKeepsAnUnreadableRepository verifies a full read of several
// repositories that could not open one of them keeps what that one gave, adds
// what is new in the others, and counts nothing twice once it opens again.
func TestGitFullReadKeepsAnUnreadableRepository(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := newTestRepo(t, filepath.Join(dir, "a")), newTestRepo(t, filepath.Join(dir, "b"))
	a.commit("Bea", "billing")
	b.commit("Owen", "payments")
	x := gitIndexer(t)
	indexRepos(t, x, IndexArgs{}, a.dir, b.dir)

	away := b.dir + "-unplugged"
	if err := os.Rename(b.dir, away); err != nil {
		t.Fatal(err)
	}
	a.commit("Ann", "ledger")
	for range 2 {
		indexRepos(t, x, IndexArgs{Merge: true, Full: true}, a.dir, b.dir)
	}
	held := heldTopics(t, x, "git")
	if held["owen@x.com payments"] == 0 || held["ann@x.com ledger"] == 0 {
		t.Errorf("held %v, want Owen's work kept and Ann's added\n%s", held, x.Log)
	}
	if err := os.Rename(away, b.dir); err != nil {
		t.Fatal(err)
	}
	b.commit("Owen", "payments")
	refreshGit(t, x)
	wantAsRead(t, "once it opens again", x, a.dir, b.dir)
}

// TestReplayOrder verifies a refresh runs git's widest set of repositories first
// and every other source's scopes by name.
func TestReplayOrder(t *testing.T) {
	t.Parallel()
	runs := map[string]Run{"repo:/a": {}, "repo:/a,/b": {}, "repo:/b": {}, "repo:/a,/b,/c": {}}
	want := []string{"repo:/a,/b,/c", "repo:/a,/b", "repo:/a", "repo:/b"}
	if diff := cmp.Diff(want, replayOrder("git", runs)); diff != "" {
		t.Errorf("git order mismatch (-want +got):\n%s", diff)
	}
	slices.Sort(want)
	if diff := cmp.Diff(want, replayOrder("github", runs)); diff != "" {
		t.Errorf("order by name mismatch (-want +got):\n%s", diff)
	}
}
