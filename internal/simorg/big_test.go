package simorg

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dcadolph/whotoask/internal/index"
)

// bigBuild is the large company's index, built once for the whole package and saved, so each
// test loads its own copy instead of spending a minute building the company again.
var bigBuild struct { //nolint:gochecknoglobals // Built once, read by every test.
	// once guards the one build.
	once sync.Once
	// dir holds the build and the saved index, removed when the package's tests end.
	dir string
	// err is why the build failed, nil when it worked.
	err error
}

// TestMain runs the package's tests, then removes the shared build.
func TestMain(m *testing.M) {
	code := m.Run()
	if bigBuild.dir != "" {
		_ = os.RemoveAll(bigBuild.dir)
	}
	os.Exit(code)
}

// bigPath is where the shared build's index is saved.
func bigPath() string {
	return filepath.Join(bigBuild.dir, "saved", "index.json")
}

// bigIndex returns a copy of the large company's index of its own, with its source records,
// building the company on first use. It loads the index the way the app does, from the saved
// file.
func bigIndex(t testing.TB) *index.Index {
	t.Helper()
	bigBuild.once.Do(func() {
		dir, err := os.MkdirTemp("", "simorg-big-")
		if err != nil {
			bigBuild.err = err
			return
		}
		bigBuild.dir = dir
		ix, err := BuildBigIndex(dir)
		if err != nil {
			bigBuild.err = err
			return
		}
		bigBuild.err = ix.Save(bigPath())
	})
	if bigBuild.err != nil {
		t.Fatalf("build the large company: %v", bigBuild.err)
	}
	ix, err := index.Load(bigPath())
	if err != nil {
		t.Fatalf("load the large company: %v", err)
	}
	if err := ix.LoadSources(bigPath()); err != nil {
		t.Fatalf("load the large company's sources: %v", err)
	}
	return ix
}
