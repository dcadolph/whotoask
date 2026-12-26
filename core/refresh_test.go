package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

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

// TestRefreshSaysWhatItHeld verifies a refresh of Microsoft Teams within a day of the
// last read says it held it and until when, since it has no result to give.
func TestRefreshSaysWhatItHeld(t *testing.T) {
	t.Parallel()
	_, authority := testTeamsGraph(t)
	h, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	h.SetSecrets(newLockedSecrets(map[string]string{engine.TeamsAuthorityEnv: authority, engine.GraphURLEnv: authority}))
	authURL, err := h.TeamsSignInStart("tenant-1", "client-1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := h.TeamsSignInFinish(signInPage(t, authURL), now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Index("teams", "", now.Unix(), false); err != nil {
		t.Fatal(err)
	}
	refresh := func(at time.Time) refreshView {
		t.Helper()
		raw, err := h.Refresh("", at.Unix(), true, false)
		if err != nil {
			t.Fatal(err)
		}
		var v refreshView
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := refresh(now.Add(7 * time.Hour))
	want := []heldScope{{
		Source: "teams", Scope: "standard", Until: now.Add(24 * time.Hour).UTC().Format(time.RFC3339),
	}}
	if diff := cmp.Diff(want, v.Held); diff != "" || !v.OK || len(v.Results) != 0 {
		t.Errorf("ok %v with %d results, held mismatch (-want +got):\n%s", v.OK, len(v.Results), diff)
	}
	if v := refresh(now.Add(25 * time.Hour)); v.Held != nil || len(v.Results) != 1 {
		t.Errorf("a day later held %v with %d results, want none held and one read", v.Held, len(v.Results))
	}
}

// lineGate stops a run at its first line of progress until out is closed.
type lineGate struct {
	// in hears the first line.
	in chan struct{}
	// out lets the run go on.
	out chan struct{}
}

// newLineGate returns a gate that is shut.
func newLineGate() *lineGate { return &lineGate{in: make(chan struct{}, 1), out: make(chan struct{})} }

// Line says the run is going and waits to be let through.
func (g *lineGate) Line(string) {
	select {
	case g.in <- struct{}{}:
	default:
	}
	<-g.out
}

// TestLookDuringRefreshMissesNothing verifies what a refresh saves shows on the next
// look, when the last one closed while the refresh was going, and only until then.
func TestLookDuringRefreshMissesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := filepath.Join(dir, "people.csv")
	writePeople(t, csv, "ann", 1)
	h, err := Open(filepath.Join(dir, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Index("org-csv", "--file\n"+csv, time.Now().Unix(), false); err != nil {
		t.Fatal(err)
	}
	writePeople(t, csv, "ann", 2)
	gate := newLineGate()
	h.SetProgress(gate)
	done := make(chan error, 1)
	go func() {
		_, err := h.Refresh("", time.Now().Unix(), true, false)
		done <- err
	}()
	<-gate.in
	time.Sleep(1100 * time.Millisecond)
	look := time.Now().Unix()
	close(gate.out)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		Since int64
		Want  bool
	}{{Since: look, Want: true}, {Since: time.Now().Unix() + 1, Want: false}} {
		raw, err := h.ChangesSince(test.Since)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(raw, "ann P1"); got != test.Want {
			t.Errorf("a look %d s after the one during the run shows who joined: %v, want %v\n%s",
				test.Since-look, got, test.Want, raw)
		}
	}
}

// TestSavedAt verifies the stamp of what a run saves is a whole second later than any
// look before it.
func TestSavedAt(t *testing.T) {
	t.Parallel()
	pinned := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		Now   func(wall time.Time) time.Time
		Began time.Duration
		Want  func(wall time.Time) time.Time
	}{{ // Test 0: A clock ahead of the machine's moves on by as long as the run took.
		Now: func(time.Time) time.Time { return pinned }, Began: -10 * time.Second,
		Want: func(time.Time) time.Time { return pinned.Add(10 * time.Second) },
	}, { // Test 1: A call that waited a minute for its turn is stamped by the machine's clock.
		Now:  func(wall time.Time) time.Time { return wall.Add(-time.Minute) },
		Want: func(wall time.Time) time.Time { return wall },
	}, { // Test 2: A clock nothing like the machine's is left alone.
		Now:  func(time.Time) time.Time { return pinned.AddDate(-20, 0, 0) },
		Want: func(time.Time) time.Time { return pinned.AddDate(-20, 0, 0) },
	}}
	for testNum, test := range tests {
		wall := time.Now()
		got := savedAt(test.Now(wall), wall.Add(test.Began))
		from := test.Want(wall)
		if to := from.Add(time.Since(wall) + time.Second); !got.After(from) || got.After(to) || got.Nanosecond() != 0 {
			t.Errorf("test %d: savedAt = %v, want a whole second after %v and up to %v", testNum, got, from, to)
		}
	}
}

// TestMarkDuringRefresh verifies marking a subject out of date, and taking the mark off,
// does not wait for a refresh that is still reading.
func TestMarkDuringRefresh(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := filepath.Join(dir, "people.csv")
	writePeople(t, csv, "ann", 3)
	h, err := Open(filepath.Join(dir, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Index("org-csv", "--file\n"+csv, 1000, false); err != nil {
		t.Fatal(err)
	}
	gate := newLineGate()
	h.SetProgress(gate)
	refreshed := make(chan error, 1)
	go func() {
		_, err := h.Refresh("", 2000, true, false)
		refreshed <- err
	}()
	<-gate.in
	marked := make(chan error, 1)
	go func() {
		_, markErr := h.MarkSubject("topic1", 2001)
		_, clearErr := h.UnmarkSubject("topic1")
		_, againErr := h.MarkSubject("topic2", 2002)
		marked <- errors.Join(markErr, clearErr, againErr)
	}()
	select {
	case err := <-marked:
		if err != nil {
			t.Errorf("marks during a refresh: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the mark waits for the refresh")
	}
	close(gate.out)
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"topic1": false, "topic2": true} {
		raw, err := h.Subject(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(raw, `"marked":`); got != want {
			t.Errorf("%s marked = %v after the refresh, want %v", name, got, want)
		}
	}
}
