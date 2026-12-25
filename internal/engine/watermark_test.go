package engine

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/state"
)

// TestGitMarksReadOnceAfterShapeChange checks a repository last read under an
// older record shape is read in full once, and that the run after that full
// read resumes from where it stopped instead of reading in full again.
func TestGitMarksReadOnceAfterShapeChange(t *testing.T) {
	t.Parallel()
	mark := func(path, hash string, shape int) state.Watermark {
		return state.Watermark{
			Source: "git", Scope: "repo:" + path, Mark: hash, Complete: true, Shape: shape,
		}
	}
	tests := []struct {
		WantFirst  map[string]string
		WantSecond map[string]string
		Held       []state.Watermark
		Merge      bool
	}{{ // Test 0: An older shape reads in full, and the run after it resumes.
		Held:       []state.Watermark{mark("/a", "h1", gitShape-1)},
		Merge:      true,
		WantFirst:  nil,
		WantSecond: map[string]string{"/a": "saved"},
	}, { // Test 1: The current shape resumes at once.
		Held:       []state.Watermark{mark("/a", "h1", gitShape)},
		Merge:      true,
		WantFirst:  map[string]string{"/a": "h1"},
		WantSecond: map[string]string{"/a": "saved"},
	}, { // Test 2: One repository under an older shape reads the whole run in full.
		Held:       []state.Watermark{mark("/a", "h1", gitShape), mark("/b", "h2", 0)},
		Merge:      true,
		WantFirst:  nil,
		WantSecond: map[string]string{"/a": "saved", "/b": "saved"},
	}, { // Test 3: A run that is not a merge always reads in full.
		Held:  []state.Watermark{mark("/a", "h1", gitShape)},
		Merge: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			if err := os.WriteFile(dir.Index(), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			st := state.New()
			paths := make([]string, 0, len(test.Held))
			for _, wm := range test.Held {
				st.Set(wm)
				paths = append(paths, wm.Scope[len("repo:"):])
			}
			if err := NewStore(dir, nil).SaveState(st); err != nil {
				t.Fatal(err)
			}
			x := &Indexer{Dir: dir}
			first := x.gitMarks(test.Merge, paths)
			if diff := cmp.Diff(test.WantFirst, first, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("first run marks mismatch (-want +got):\n%s", diff)
			}
			saved := make(map[string]string, len(paths))
			for _, p := range paths {
				saved[p] = "saved"
			}
			if err := x.saveGitMarks(saved, nil, false, nil); err != nil {
				t.Fatal(err)
			}
			second := x.gitMarks(test.Merge, paths)
			if diff := cmp.Diff(test.WantSecond, second, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("second run marks mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestReplaceForgetsPositions verifies a run that replaces the index drops the
// positions of the sources it dropped, so adding one back reads it in full, and
// that a merge keeps them.
func TestReplaceForgetsPositions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Merge    bool
		WantKept bool
	}{{ // Test 0: A replace drops the other source's position.
		Merge: false, WantKept: false,
	}, { // Test 1: A merge keeps it.
		Merge: true, WantKept: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			site := selfJira(t, "bob@x.com", false)
			x := &Indexer{
				Dir: Dir(t.TempDir()), Now: func() time.Time { return selfAt },
				Creds: func(env string) string {
					if env == JiraTokenEnv {
						return "good"
					}
					return ""
				},
			}
			res := &testResumable{positions: map[string]connector.Position{"": {Cursor: selfAt}}}
			if err := x.savePositions("confluence", "all", false, false, res); err != nil {
				t.Fatalf("savePositions: %v", err)
			}
			run, err := IndexFromFlags("jira", []string{"--jira-server", "--jira-url=" + site})
			if err != nil {
				t.Fatalf("IndexFromFlags: %v", err)
			}
			run.Request.Merge = test.Merge
			if err := x.Index(context.Background(), run.Request); err != nil {
				t.Fatalf("Index: %v", err)
			}
			st, err := NewStore(x.Dir, nil).LoadState()
			if err != nil {
				t.Fatalf("LoadState: %v", err)
			}
			if _, ok := st.Get("confluence", "all"); ok != test.WantKept {
				t.Errorf("confluence position kept = %v, want %v", ok, test.WantKept)
			}
			if _, ok := st.Get("jira", "all"); !ok {
				t.Error("the run saved no position of its own")
			}
		})
	}
}
