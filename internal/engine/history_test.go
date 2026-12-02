package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/vault"
)

// historyAt returns the clock minute i after selfAt.
func historyAt(i int) time.Time { return selfAt.Add(time.Duration(i) * time.Minute) }

// fullHistory returns MaxHistory entries, newest first, the newest kept at minute MaxHistory.
func fullHistory() []HistoryEntry {
	entries := make([]HistoryEntry, 0, MaxHistory)
	for i := MaxHistory; i > 0; i-- {
		entries = append(entries, HistoryEntry{Question: fmt.Sprintf("question %d", i), At: historyAt(i)})
	}
	return entries
}

// TestHistoryRecord verifies a kept question goes on top in normal form, a same question
// moves up with its new time, a question too long or blank is skipped, and the oldest goes
// past the limit.
func TestHistoryRecord(t *testing.T) {
	t.Parallel()
	older := []HistoryEntry{
		{Question: "who owns ledger", At: historyAt(2)},
		{Question: "who runs terraform", At: historyAt(1)},
	}
	tests := []struct {
		Start       []HistoryEntry
		Question    string
		At          time.Time
		WantEntries []HistoryEntry
	}{{ // Test 0: The first question is kept in normal form, its time in UTC.
		Question: "  who runs\tterraform ", At: historyAt(1).In(time.FixedZone("CST", -6*3600)),
		WantEntries: []HistoryEntry{{Question: "who runs terraform", At: historyAt(1)}},
	}, { // Test 1: A new question goes on top.
		Start: older, Question: "who knows billing", At: historyAt(3),
		WantEntries: append([]HistoryEntry{{Question: "who knows billing", At: historyAt(3)}}, older...),
	}, { // Test 2: A same question ignoring case moves to the top as typed, with the new time.
		Start: older, Question: "Who runs Terraform", At: historyAt(3),
		WantEntries: []HistoryEntry{
			{Question: "Who runs Terraform", At: historyAt(3)},
			{Question: "who owns ledger", At: historyAt(2)},
		},
	}, { // Test 3: A question too long to keep changes nothing.
		Start: older, Question: strings.Repeat("a", MaxAskLen+1), At: historyAt(3),
		WantEntries: older,
	}, { // Test 4: A blank question changes nothing.
		Start: older, Question: " \n ", At: historyAt(3), WantEntries: older,
	}, { // Test 5: Past the limit the oldest goes.
		Start: fullHistory(), Question: "one more", At: historyAt(MaxHistory + 1),
		WantEntries: append([]HistoryEntry{{Question: "one more", At: historyAt(MaxHistory + 1)}},
			fullHistory()[:MaxHistory-1]...),
	}, { // Test 6: A same question at the limit moves up and nothing else goes.
		Start: fullHistory(), Question: "question 1", At: historyAt(MaxHistory + 1),
		WantEntries: append([]HistoryEntry{{Question: "question 1", At: historyAt(MaxHistory + 1)}},
			fullHistory()[:MaxHistory-1]...),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := &HistoryRecord{Entries: append([]HistoryEntry(nil), test.Start...)}
			r.Add(test.Question, test.At)
			if diff := cmp.Diff(test.WantEntries, r.Entries, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("entries mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHistoryClear verifies one question is removed by its normal form, a clear removes the
// file, and a clear or a remove with no file leaves it missing.
func TestHistoryClear(t *testing.T) {
	t.Parallel()
	st := NewStore(Dir(t.TempDir()), nil)
	if err := st.ClearHistory(); err != nil {
		t.Fatalf("ClearHistory with no file: %v", err)
	}
	if _, err := st.UpdateHistory(func(r *HistoryRecord) error {
		r.Remove("who runs terraform")
		return nil
	}); err != nil {
		t.Fatalf("remove with no file: %v", err)
	}
	if _, err := os.Stat(st.Dir().History()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a clear or remove with no file created one: %v", err)
	}
	if _, err := st.UpdateHistory(func(r *HistoryRecord) error {
		r.Add("who runs terraform", historyAt(1))
		r.Add("who owns ledger", historyAt(2))
		return nil
	}); err != nil {
		t.Fatalf("UpdateHistory: %v", err)
	}
	var removed, again bool
	got, err := st.UpdateHistory(func(r *HistoryRecord) error {
		removed = r.Remove(" WHO runs  terraform")
		again = r.Remove("who runs terraform")
		return nil
	})
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !removed || again {
		t.Errorf("Remove reported %t then %t, want true then false", removed, again)
	}
	want := []HistoryEntry{{Question: "who owns ledger", At: historyAt(2)}}
	if diff := cmp.Diff(want, got.Entries); diff != "" {
		t.Errorf("entries after remove mismatch (-want +got):\n%s", diff)
	}
	if err := st.ClearHistory(); err != nil {
		t.Fatalf("ClearHistory: %v", err)
	}
	if _, err := os.Stat(st.Dir().History()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a clear left the file: %v", err)
	}
	empty, err := st.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory after clear: %v", err)
	}
	if len(empty.Entries) != 0 {
		t.Errorf("history after clear holds %d entries", len(empty.Entries))
	}
}

// TestHistorySealed verifies kept questions are sealed under a codec and plain without one,
// and that a rewrite seals and opens them.
func TestHistorySealed(t *testing.T) {
	t.Parallel()
	codec, err := vault.NewKeyCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatalf("NewKeyCipher: %v", err)
	}
	dir := Dir(t.TempDir())
	plain := NewStore(dir, nil)
	add := func(st *Store, q string, at time.Time) {
		t.Helper()
		if _, err := st.UpdateHistory(func(r *HistoryRecord) error {
			r.Add(q, at)
			return nil
		}); err != nil {
			t.Fatalf("UpdateHistory: %v", err)
		}
	}
	add(plain, "who runs plantedplain", historyAt(1))
	raw, _ := os.ReadFile(dir.History())
	if vault.IsEncrypted(raw) || !bytes.Contains(raw, []byte("plantedplain")) {
		t.Fatalf("plain store wrote a sealed file: %s", raw)
	}
	if err := plain.RewriteHistory(codec); err != nil {
		t.Fatalf("RewriteHistory seal: %v", err)
	}
	raw, _ = os.ReadFile(dir.History())
	if !vault.IsEncrypted(raw) || bytes.Contains(raw, []byte("plantedplain")) {
		t.Fatalf("rewrite did not seal: %s", raw)
	}
	if _, err := plain.LoadHistory(); !errors.Is(err, vault.ErrEncrypted) {
		t.Errorf("plain load of sealed history error = %v, want %v", err, vault.ErrEncrypted)
	}
	sealed := plain.WithCodec(codec)
	add(sealed, "who runs plantedsealed", historyAt(2))
	raw, _ = os.ReadFile(dir.History())
	if !vault.IsEncrypted(raw) || bytes.Contains(raw, []byte("plantedsealed")) {
		t.Fatalf("sealed update wrote plain text: %s", raw)
	}
	if err := sealed.RewriteHistory(nil); err != nil {
		t.Fatalf("RewriteHistory open: %v", err)
	}
	got, err := plain.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory after open: %v", err)
	}
	want := []HistoryEntry{
		{Question: "who runs plantedsealed", At: historyAt(2)},
		{Question: "who runs plantedplain", At: historyAt(1)},
	}
	if diff := cmp.Diff(want, got.Entries); diff != "" {
		t.Errorf("entries mismatch (-want +got):\n%s", diff)
	}
	if err := NewStore(Dir(t.TempDir()), nil).RewriteHistory(codec); err != nil {
		t.Errorf("RewriteHistory of a missing file: %v", err)
	}
}
