package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadingShowsNoStoredCredential verifies the commands that answer from an index
// 5.2.1 saved never print a credential it stored, though no run has cleaned the
// files yet, and leave the files alone.
func TestReadingShowsNoStoredCredential(t *testing.T) {
	t.Parallel()
	const key = "akiaiosfodnn7example"
	dir := t.TempDir()
	stored := map[string]string{}
	for _, name := range []string{"index.json", "index.sources.json", "episodes.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "core", "testdata", "index-5.2.1", name))
		if err != nil {
			t.Fatal(err)
		}
		held := strings.ReplaceAll(string(raw), `"dunning-retry"`, `"`+key+`"`)
		held = strings.ReplaceAll(held, "Fix billing retry backoff", "Rotate "+strings.ToUpper(key))
		stored[name] = held
		if err := os.WriteFile(filepath.Join(dir, name), []byte(held), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(stored["index.json"], key) || !strings.Contains(strings.ToLower(stored["episodes.json"]), key) {
		t.Fatal("the fixture holds no credential to begin with")
	}
	for _, args := range [][]string{
		{"me", "pick", "angela@example.com"},
		{"ask", "who knows billing"}, {"ask", "--json", "who knows billing"}, {"search", "billing"},
		{"search", "--json", "billing"}, {"recall", "billing"}, {"recall", "--human", "billing"}, {"recall", "rotate"}, {"directory"}, {"risk"}, {"related", "billing"}, {"ownership"}, {"near"}, {"identity"},
	} {
		out, errOut, err := runCmd(t, append(args, "--data-dir", dir)...)
		if err != nil && strings.Contains(err.Error(), "unknown") {
			t.Errorf("%v: %v", args, err)
		}
		if shown := strings.ToLower(string(out) + string(errOut)); strings.Contains(shown, key) {
			t.Errorf("%v shows the credential:\n%s", args, shown)
		}
	}
	for name, want := range stored {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("reading changed %s: %v", name, err)
		}
	}
}
