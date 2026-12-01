package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/vault"
)

// TestStaleMarks verifies a mark is set once with its first time, cleared under every name
// given, and that clearing with no file creates none.
func TestStaleMarks(t *testing.T) {
	t.Parallel()
	early, late := selfAt, selfAt.Add(time.Hour)
	tests := []struct {
		Want     error
		Mark     []string
		Again    string
		Clear    []string
		WantMark map[string]time.Time
		WantFile bool
	}{{ // Test 0: A mark holds the subject and its time.
		Mark: []string{"billing"}, WantMark: map[string]time.Time{"billing": early}, WantFile: true,
	}, { // Test 1: Marking a marked subject keeps the first time.
		Mark: []string{"billing"}, Again: "billing",
		WantMark: map[string]time.Time{"billing": early}, WantFile: true,
	}, { // Test 2: Clearing takes the mark off every name given and leaves the others.
		Mark: []string{"billing", "ledger", "payments"}, Clear: []string{"billing", "payments"},
		WantMark: map[string]time.Time{"ledger": early}, WantFile: true,
	}, { // Test 3: Clearing with no file creates none.
		Clear: []string{"billing"},
	}, { // Test 4: A blank name is refused and nothing is written.
		Mark: []string{" "}, Want: ErrBadArgs,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			st := NewStore(Dir(t.TempDir()), nil)
			var err error
			for _, m := range test.Mark {
				if err = st.MarkStale(m, early); err != nil {
					break
				}
			}
			if !errors.Is(err, test.Want) {
				t.Fatalf("MarkStale error = %v, want %v", err, test.Want)
			}
			if test.Again != "" {
				if err := st.MarkStale(test.Again, late); err != nil {
					t.Fatalf("MarkStale again: %v", err)
				}
			}
			if test.Clear != nil {
				if err := st.ClearStale(test.Clear); err != nil {
					t.Fatalf("ClearStale: %v", err)
				}
			}
			_, statErr := os.Stat(st.Dir().Stale())
			if exists := statErr == nil; exists != test.WantFile {
				t.Errorf("file exists = %v, want %v", exists, test.WantFile)
			}
			r, err := st.LoadStale()
			if err != nil {
				t.Fatalf("LoadStale: %v", err)
			}
			if diff := cmp.Diff(test.WantMark, r.Subjects, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("marks mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestStaleMarked verifies a subject reads as marked by any of its names, with the oldest time.
func TestStaleMarked(t *testing.T) {
	t.Parallel()
	early, late := selfAt, selfAt.Add(time.Hour)
	r := &StaleRecord{Subjects: map[string]time.Time{"billing": late, "invoices": early}}
	tests := []struct {
		Names    []string
		WantAt   time.Time
		WantFind bool
	}{{ // Test 0: No name marked reads as unmarked.
		Names: []string{"ledger"},
	}, { // Test 1: The subject's own name.
		Names: []string{"billing"}, WantAt: late, WantFind: true,
	}, { // Test 2: A folded name, and the oldest time when several match.
		Names: []string{"billing", "invoices"}, WantAt: early, WantFind: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			at, ok := r.Marked(test.Names)
			if ok != test.WantFind || !at.Equal(test.WantAt) {
				t.Errorf("Marked = %v, %v, want %v, %v", at, ok, test.WantAt, test.WantFind)
			}
		})
	}
}

// TestStaleSealed verifies marks are sealed under a codec and plain without one, and that a
// rewrite seals and opens them.
func TestStaleSealed(t *testing.T) {
	t.Parallel()
	codec, err := vault.NewKeyCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatalf("NewKeyCipher: %v", err)
	}
	dir := Dir(t.TempDir())
	plain := NewStore(dir, nil)
	if err := plain.MarkStale("billing", selfAt); err != nil {
		t.Fatalf("MarkStale: %v", err)
	}
	raw, _ := os.ReadFile(dir.Stale())
	if vault.IsEncrypted(raw) || !bytes.Contains(raw, []byte("billing")) {
		t.Fatalf("plain store wrote a sealed file: %s", raw)
	}
	if err := plain.RewriteStale(codec); err != nil {
		t.Fatalf("RewriteStale seal: %v", err)
	}
	raw, _ = os.ReadFile(dir.Stale())
	if !vault.IsEncrypted(raw) || bytes.Contains(raw, []byte("billing")) {
		t.Fatalf("rewrite did not seal: %s", raw)
	}
	if _, err := plain.LoadStale(); !errors.Is(err, vault.ErrEncrypted) {
		t.Errorf("plain load of sealed marks error = %v, want %v", err, vault.ErrEncrypted)
	}
	sealed := plain.WithCodec(codec)
	if err := sealed.MarkStale("ledger", selfAt); err != nil {
		t.Fatalf("sealed MarkStale: %v", err)
	}
	if err := sealed.RewriteStale(nil); err != nil {
		t.Fatalf("RewriteStale open: %v", err)
	}
	r, err := plain.LoadStale()
	if err != nil {
		t.Fatalf("LoadStale after open: %v", err)
	}
	want := map[string]time.Time{"billing": selfAt, "ledger": selfAt}
	if diff := cmp.Diff(want, r.Subjects); diff != "" {
		t.Errorf("marks mismatch (-want +got):\n%s", diff)
	}
}

// TestForgetPersonDropsTheirMark verifies the shared purge drops a mark keyed by one of the
// person's labels and keeps every other mark.
func TestForgetPersonDropsTheirMark(t *testing.T) {
	t.Parallel()
	st := NewStore(Dir(t.TempDir()), nil)
	if err := st.SaveIndex(newSelfIndex()); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	for _, m := range []string{"billing", "jane-roe", "ann@x.com"} {
		if err := st.MarkStale(m, selfAt); err != nil {
			t.Fatalf("MarkStale %s: %v", m, err)
		}
	}
	ix, err := st.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	if err := st.LoadSources(ix); err != nil {
		t.Fatalf("LoadSources: %v", err)
	}
	if _, err := st.ForgetPerson(ix, ix.FindPerson("jane@x.com"), nil); err != nil {
		t.Fatalf("ForgetPerson: %v", err)
	}
	r, err := st.LoadStale()
	if err != nil {
		t.Fatalf("LoadStale: %v", err)
	}
	want := map[string]time.Time{"billing": selfAt, "ann@x.com": selfAt}
	if diff := cmp.Diff(want, r.Subjects); diff != "" {
		t.Errorf("marks mismatch (-want +got):\n%s", diff)
	}
}
