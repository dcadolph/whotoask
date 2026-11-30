package connector

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestWalkIsIndependentOfWorkerCount checks dividing the walk across workers
// changes only how long it takes. Splitting the work would be worthless if the
// answer depended on how many pieces it was split into, and a difference here
// would mean somebody's expertise appears or disappears with the core count of
// whatever machine indexed them.
func TestWalkIsIndependentOfWorkerCount(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "--quiet", "-b", "main")

	// Several authors touching overlapping areas, so the merge across workers
	// has something to actually merge.
	authors := []struct{ name, email string }{
		{"Ada", "ada@corp.com"}, {"Bo", "bo@corp.com"}, {"Cy", "cy@corp.com"},
	}
	areas := []string{"billing", "ledger", "kafka", "vault", "search"}
	for i := range 60 {
		a := authors[i%len(authors)]
		area := areas[i%len(areas)]
		sub := filepath.Join(dir, area)
		if err := os.MkdirAll(sub, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		file := filepath.Join(sub, fmt.Sprintf("f%d.go", i%4))
		if err := os.WriteFile(file, []byte(fmt.Sprintf("package x // %d\n", i)), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		gitRun(t, dir, "add", ".")
		cmd := exec.Command("git", "commit", "--quiet", "-m", "work on "+area)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME="+a.name, "GIT_AUTHOR_EMAIL="+a.email,
			"GIT_COMMITTER_NAME="+a.name, "GIT_COMMITTER_EMAIL="+a.email)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("commit %d: %v: %s", i, err, out)
		}
	}

	read := func(t *testing.T, workers int) []Record {
		t.Helper()
		var log bytes.Buffer
		recs, err := NewGitHistory(GitOptions{
			Paths: []string{dir}, SinceDays: 3650, Workers: workers, Log: &log,
		}).Fetch(context.Background())
		if err != nil {
			t.Fatalf("fetch with %d workers: %v", workers, err)
		}
		// A commit the walk could not read changes the answer for a reason
		// that has nothing to do with the worker count, so say which.
		if strings.Contains(log.String(), "could not be read") {
			t.Fatalf("fetch with %d workers skipped commits:\n%s", workers, log.String())
		}
		sort.Slice(recs, func(i, j int) bool {
			if recs[i].Email != recs[j].Email {
				return recs[i].Email < recs[j].Email
			}
			return recs[i].Name < recs[j].Name
		})
		for i := range recs {
			sort.Strings(recs[i].Topics)
			sort.Strings(recs[i].WeakTopics)
		}
		return recs
	}

	want := read(t, 1)
	if got := len(authorsOf(want)); got != len(authors) {
		t.Fatalf("read %d authors, want %d", got, len(authors))
	}
	for _, workers := range []int{2, 3, 8, 16} {
		t.Run(fmt.Sprintf("%d workers", workers), func(t *testing.T) {
			if diff := cmp.Diff(want, read(t, workers), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("walking with %d workers differs from walking with one (-one +%d):\n%s",
					workers, workers, diff)
			}
		})
	}
}

// TestAuthorKeepsTheNameTheyUseMost checks one mis-attributed commit cannot
// rename somebody. Real repositories carry them: a merge lands under the wrong
// author, or a machine is configured with somebody else's name for a day. Taking
// the most recent name let a single such commit rename a person with sixteen
// hundred commits of their own, and the directory then showed one maintainer
// under another maintainer's address.
func TestAuthorKeepsTheNameTheyUseMost(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "--quiet", "-b", "main")

	commit := func(i int, who string) {
		file := filepath.Join(dir, "billing", fmt.Sprintf("f%d.go", i))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(file, []byte(fmt.Sprintf("package x // %d\n", i)), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		gitRun(t, dir, "add", ".")
		cmd := exec.Command("git", "commit", "--quiet", "-m", "work")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME="+who, "GIT_AUTHOR_EMAIL=real@corp.com",
			"GIT_COMMITTER_NAME="+who, "GIT_COMMITTER_EMAIL=real@corp.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("commit %d: %v: %s", i, err, out)
		}
	}
	for i := range 8 {
		commit(i, "Real Owner")
	}
	// The stray one lands last, which is exactly when taking the latest name
	// goes wrong.
	commit(8, "Someone Else")

	recs, err := NewGitHistory(GitOptions{Paths: []string{dir}, SinceDays: 3650}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	recs = authorsOf(recs)
	if len(recs) != 1 {
		t.Fatalf("got %d records, want one author", len(recs))
	}
	if recs[0].Name != "Real Owner" {
		t.Errorf("name = %q, want the name used for eight of nine commits", recs[0].Name)
	}
}
