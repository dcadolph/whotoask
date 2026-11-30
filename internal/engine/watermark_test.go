package engine

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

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
		Held:       []state.Watermark{mark("/a", "h1", 0)},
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
			if err := x.saveGitMarks(saved); err != nil {
				t.Fatal(err)
			}
			second := x.gitMarks(test.Merge, paths)
			if diff := cmp.Diff(test.WantSecond, second, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("second run marks mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
