package connector

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// scriptedRepo is a repository a test builds with the git command, one hour
// between commits.
type scriptedRepo struct {
	// t is the running test.
	t *testing.T
	// dir is the working copy.
	dir string
	// at is when the last commit was made.
	at time.Time
}

// newScriptedRepo returns an empty repository on main whose first commit will
// be sixty days old.
func newScriptedRepo(t *testing.T) *scriptedRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	r := &scriptedRepo{t: t, dir: t.TempDir(), at: time.Now().Add(-60 * 24 * time.Hour)}
	r.git("init", "--quiet", "-b", "main")
	return r
}

// git runs one git command as Owner and returns what it printed.
func (r *scriptedRepo) git(args ...string) string {
	r.t.Helper()
	return r.gitAs("Owner", args...)
}

// gitAs runs one git command under a name, at the repository's current time.
func (r *scriptedRepo) gitAs(who string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	email, stamp := strings.ToLower(who)+"@x.com", r.at.Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME="+who, "GIT_AUTHOR_EMAIL="+email, "GIT_AUTHOR_DATE="+stamp,
		"GIT_COMMITTER_NAME="+who, "GIT_COMMITTER_EMAIL="+email, "GIT_COMMITTER_DATE="+stamp)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit appends a line to file and commits it as who.
func (r *scriptedRepo) commit(who, file, msg string) {
	r.t.Helper()
	r.at = r.at.Add(time.Hour)
	full := filepath.Join(r.dir, file)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatalf("mkdir: %v", err)
	}
	f, err := os.OpenFile(full, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		r.t.Fatalf("open: %v", err)
	}
	fmt.Fprintln(f, msg, r.at)
	if err := f.Close(); err != nil {
		r.t.Fatalf("close: %v", err)
	}
	r.git("add", "-A")
	r.gitAs(who, "commit", "--quiet", "-m", msg)
}

// merge merges a branch into the one checked out with a merge commit.
func (r *scriptedRepo) merge(branch, msg string) {
	r.t.Helper()
	r.at = r.at.Add(time.Hour)
	r.git("merge", "--quiet", "--no-ff", "-m", msg, branch)
}

// read reads the repository from mark, or in full when mark is empty, and
// returns the source and how many commits each author was credited with.
func (r *scriptedRepo) read(mark string, opts GitOptions) (*GitHistory, map[string]float64) {
	r.t.Helper()
	opts.Paths = []string{r.dir}
	if mark != "" {
		opts.StopAt = map[string]string{r.dir: mark}
	}
	g := NewGitHistory(opts)
	if _, err := g.Fetch(context.Background()); err != nil {
		r.t.Fatalf("Fetch: %v", err)
	}
	return g, g.WorkTotals()
}

// TestGitRefreshReadsWhatWasMerged checks a refresh reads the commits a merge
// brought in, whatever their dates, and only those.
func TestGitRefreshReadsWhatWasMerged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name string
		// Back moves the clock back before the branch is committed to, so its
		// commits are older than the commit the last read ended at.
		Back time.Duration
	}{
		{Name: "branch newer than the last read"},
		{Name: "branch older than the last read", Back: 20 * 24 * time.Hour},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			r := newScriptedRepo(t)
			r.commit("Owner", "billing/a.go", "start")
			r.git("branch", "feature")
			r.commit("Owner", "billing/b.go", "more")
			first, _ := r.read("", GitOptions{})
			mark := first.Marks()[r.dir]

			now := r.at
			r.at = now.Add(-test.Back)
			r.git("checkout", "--quiet", "feature")
			r.commit("Ada", "ledger/one.go", "ledger one")
			r.commit("Ada", "ledger/two.go", "ledger two")
			r.at = now.Add(3 * time.Hour)
			r.git("checkout", "--quiet", "main")
			r.merge("feature", "Merge pull request #7 from ada/feature")

			next, got := r.read(mark, GitOptions{})
			if diff := cmp.Diff(map[string]float64{"ada@x.com": 2}, got); diff != "" {
				t.Errorf("commits read mismatch (-want +got):\n%s", diff)
			}
			if whole := next.ReadWhole(); len(whole) != 0 {
				t.Errorf("ReadWhole = %v, want none, since only the merge was read", whole)
			}
			if got, want := next.Marks()[r.dir], r.git("rev-parse", "HEAD"); got != want {
				t.Errorf("mark = %s, want HEAD %s", got, want)
			}
		})
	}
}

// TestGitReadsWholeWhenTheMarkIsElsewhere checks a history that was not built
// on the commit the last read ended at is read in full and reported so.
func TestGitReadsWholeWhenTheMarkIsElsewhere(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name string
		// Move takes the repository from the feature branch, where the last read
		// ended, to somewhere else.
		Move func(r *scriptedRepo)
		Want map[string]float64
	}{{
		Name: "squash merge",
		Move: func(r *scriptedRepo) {
			r.git("checkout", "--quiet", "main")
			r.git("merge", "--quiet", "--squash", "feature")
			r.gitAs("Ada", "commit", "--quiet", "-m", "ledger (#7)")
		},
		Want: map[string]float64{"owner@x.com": 1, "ada@x.com": 1},
	}, {
		Name: "back to an earlier commit",
		Move: func(r *scriptedRepo) { r.git("checkout", "--quiet", "main") },
		Want: map[string]float64{"owner@x.com": 1},
	}, {
		Name: "rewritten history",
		Move: func(r *scriptedRepo) { r.git("commit", "--quiet", "--amend", "-m", "ledger once more") },
		Want: map[string]float64{"owner@x.com": 1, "ada@x.com": 2},
	}}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			r := newScriptedRepo(t)
			r.commit("Owner", "billing/a.go", "start")
			r.git("checkout", "--quiet", "-b", "feature")
			r.commit("Ada", "ledger/one.go", "ledger one")
			r.commit("Ada", "ledger/two.go", "ledger two")
			first, _ := r.read("", GitOptions{})
			r.at = r.at.Add(time.Hour)
			test.Move(r)

			next, got := r.read(first.Marks()[r.dir], GitOptions{})
			if diff := cmp.Diff(test.Want, got); diff != "" {
				t.Errorf("commits read mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]string{r.dir}, next.ReadWhole()); diff != "" {
				t.Errorf("ReadWhole mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestGitCapKeepsTheNewest checks the commit cap keeps the newest commits of a
// history made of merged branches, in a full read and in a refresh.
func TestGitCapKeepsTheNewest(t *testing.T) {
	t.Parallel()
	r := newScriptedRepo(t)
	r.commit("Owner", "readme/x.go", "root")
	root := r.git("rev-parse", "HEAD")
	for i := range 10 {
		who := "Old"
		if i >= 5 {
			who = "New"
		}
		branch := fmt.Sprintf("pr%d", i)
		r.git("checkout", "--quiet", "-b", branch)
		r.commit(who, fmt.Sprintf("area/f%d.go", i), branch)
		r.git("checkout", "--quiet", "main")
		r.merge(branch, fmt.Sprintf("Merge pull request #%d from x/%s", i+1, branch))
	}
	for _, mark := range []string{"", root} {
		g, got := r.read(mark, GitOptions{MaxCommits: 5})
		if diff := cmp.Diff(map[string]float64{"new@x.com": 5}, got); diff != "" {
			t.Errorf("from %q: commits read mismatch (-want +got):\n%s", mark, diff)
		}
		if whole := g.ReadWhole(); len(whole) != 0 {
			t.Errorf("from %q: ReadWhole = %v, want none", mark, whole)
		}
	}
}

// TestGitWorktreeReadsItsOwnBranch checks a linked worktree is read from the
// commit it is on, not from the one the main working copy is on.
func TestGitWorktreeReadsItsOwnBranch(t *testing.T) {
	t.Parallel()
	r := newScriptedRepo(t)
	r.commit("Owner", "billing/a.go", "start")
	r.git("branch", "feature")
	for _, args := range [][]string{{"feature"}, {"--detach", "feature"}} {
		tree := &scriptedRepo{t: t, dir: filepath.Join(t.TempDir(), "linked"), at: r.at}
		r.git(append([]string{"worktree", "add", "--quiet", "--force", tree.dir}, args...)...)
		tree.commit("Ada", "ledger/one.go", "ledger one")
		_, got := tree.read("", GitOptions{})
		if diff := cmp.Diff(map[string]float64{"owner@x.com": 1, "ada@x.com": 1}, got); diff != "" {
			t.Errorf("worktree %v: commits read mismatch (-want +got):\n%s", args, diff)
		}
		r.git("worktree", "remove", "--force", tree.dir)
		r.git("branch", "--force", "feature", "main")
	}
	if _, got := r.read("", GitOptions{}); len(got) != 1 {
		t.Errorf("the main working copy read %v, want only its own branch", got)
	}
}

// TestGitRefreshReadsWhatGitLogLists compares the commits read since a mark
// with git's own answer over random histories with merges and dates in any
// order.
func TestGitRefreshReadsWhatGitLogLists(t *testing.T) {
	t.Parallel()
	r := newScriptedRepo(t)
	const commits = 120
	rng := rand.New(rand.NewPCG(7, 11))
	start := time.Now().Add(-90 * 24 * time.Hour).Unix()
	var in bytes.Buffer
	for i := 1; i <= commits; i++ {
		fmt.Fprintf(&in, "commit refs/heads/main\nmark :%d\ncommitter P <p@x.com> %d +0000\ndata 1\nx\n",
			i, start+rng.Int64N(80*24*3600))
		if i > 1 {
			fmt.Fprintf(&in, "from :%d\n", max(1, i-1-rng.IntN(6)))
		}
		if i > 3 && rng.IntN(3) == 0 {
			fmt.Fprintf(&in, "merge :%d\n", 1+rng.IntN(i-2))
		}
	}
	marks := filepath.Join(t.TempDir(), "marks")
	cmd := exec.Command("git", "fast-import", "--quiet", "--force", "--export-marks="+marks)
	cmd.Dir, cmd.Stdin = r.dir, &in
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(marks)
	if err != nil {
		t.Fatalf("read marks: %v", err)
	}
	hashes := strings.Fields(string(raw))
	repo, closeRepo, err := openRepo(r.dir)
	if err != nil {
		t.Fatalf("openRepo: %v", err)
	}
	defer func() { _ = closeRepo() }()
	g := NewGitHistory(GitOptions{})
	hist, err := newHistory(repo, *g.logWindow().Since)
	if err != nil {
		t.Fatalf("newHistory: %v", err)
	}
	for i := 0; i < 60; i++ {
		from, head := hashes[2*rng.IntN(commits)+1], hashes[2*rng.IntN(commits)+1]
		got, reached := scannedHashes(t, g, hist, head, from)
		isAncestor := exec.Command("git", "merge-base", "--is-ancestor", from, head)
		isAncestor.Dir = r.dir
		wantReached := isAncestor.Run() == nil
		revs := []string{"rev-list", "--no-merges", head}
		if wantReached {
			revs = append(revs, "^"+from)
		}
		want := strings.Fields(r.git(revs...))
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(want, got) || reached != wantReached {
			t.Fatalf("%s..%s read %d commits, reached %v, want %d, %v",
				from, head, len(got), reached, len(want), wantReached)
		}
	}
}

// scannedHashes returns the authored commits a scan of head since from keeps,
// and whether it found from in the history.
func scannedHashes(t *testing.T, g *GitHistory, hist *history, head, from string) ([]string, bool) {
	t.Helper()
	s, err := g.scanSince(context.Background(), hist, g.logWindow(), hashOf(t, head), nil, from)
	if err != nil {
		t.Fatalf("scanSince: %v", err)
	}
	out := make([]string, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j.Hash.String())
	}
	return out, s.reached
}

// TestGitScanLooksPastASlowClock checks a commit dated before the window does
// not hide the commits it was built on.
func TestGitScanLooksPastASlowClock(t *testing.T) {
	t.Parallel()
	r := newScriptedRepo(t)
	recent, old := time.Now().Add(-48*time.Hour), time.Now().AddDate(-3, 0, 0)
	r.at = recent
	r.commit("Ada", "ledger/one.go", "ledger one")
	r.at = old
	r.commit("Owner", "billing/a.go", "slow clock")
	r.at = recent
	r.commit("Owner", "billing/b.go", "clock set right")
	if _, got := r.read("", GitOptions{}); got["ada@x.com"] != 1 || got["owner@x.com"] != 1 {
		t.Errorf("commits read = %v, want the two inside the window", got)
	}
}
