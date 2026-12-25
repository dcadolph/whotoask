package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/engine"
)

// writePeople writes an org chart of n people whose addresses start with prefix.
func writePeople(t *testing.T, path, prefix string, n int) {
	t.Helper()
	var b strings.Builder
	b.WriteString("name,email,topics\n")
	for i := range n {
		fmt.Fprintf(&b, "%s P%d,%s%d@x.com,topic%d\n", prefix, i, prefix, i, i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// heldPeople returns how many people the handle's index holds.
func heldPeople(t *testing.T, h *Handle) int {
	t.Helper()
	raw, err := h.Status(3000)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		People int `json:"people"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v.People
}

// TestSmallerPickReplaces verifies picking a smaller file takes the place of the bigger
// one, with and without the --full a person's own run carries, while the same file
// coming back much smaller or empty keeps what the index holds, in words an app can show.
func TestSmallerPickReplaces(t *testing.T) {
	t.Parallel()
	for _, full := range []string{"", "\n--full"} {
		dir := t.TempDir()
		company, team := filepath.Join(dir, "company.csv"), filepath.Join(dir, "team.csv")
		writePeople(t, company, "all", 50)
		writePeople(t, team, "few", 5)
		h, err := Open(filepath.Join(dir, "data"), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Index("org-csv", "--file\n"+company+full, 1000, false); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Index("org-csv", "--file\n"+team+full, 2000, false); err != nil {
			t.Errorf("full %q: picking a smaller file: %v", full, err)
		}
		if got := heldPeople(t, h); got != 5 {
			t.Errorf("full %q: held %d people, want the 5 of the new file", full, got)
		}
		// The app stops refreshing the old pick once the new one is in.
		if err := h.ForgetScopes("org-csv", "file:"+team); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{1, 0} {
			writePeople(t, team, "few", n)
			want := []error{engine.ErrNoRecords, engine.ErrShrunkSource}[n]
			_, err := h.Index("org-csv", "--file\n"+team+full, 3000, false)
			if !errors.Is(err, want) {
				t.Fatalf("full %q: %d people left: error = %v, want %v", full, n, err, want)
			}
			said := strings.TrimPrefix(err.Error(), "core: index org-csv: ")
			if strings.Contains(said, "--") || strings.Contains(said, "messages above") || !strings.HasPrefix(said, "found ") {
				t.Errorf("full %q: an app shows %q", full, said)
			}
			raw, err := h.Refresh("", 4000, true, false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(raw, `"ok":false`) {
				t.Errorf("full %q: refresh with %d people left = %s, want it not ok", full, n, raw)
			}
			if got := heldPeople(t, h); got != 5 {
				t.Errorf("full %q: held %d people after a read of %d, want the 5 from before", full, got, n)
			}
		}
	}
}
