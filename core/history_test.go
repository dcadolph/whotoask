package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
)

// decodeHistory decodes raw as History returns it.
func decodeHistory(t *testing.T, raw string) historyView {
	t.Helper()
	var v historyView
	decodeStrict(t, raw, &v)
	return v
}

// TestHandleHistory verifies RecordAsk keeps a subject question in normal form with its time,
// moves a same question up, skips without error a question too long or naming a person and
// writes nothing then, refuses a blank one, and that RemoveFromHistory and ClearHistory take
// questions off.
func TestHandleHistory(t *testing.T) {
	t.Parallel()
	if _, err := (&Handle{}).History(); !errors.Is(err, errNotOpen) {
		t.Errorf("History on an unopened handle error = %v, want %v", err, errNotOpen)
	}
	bare, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatalf("Open with no index: %v", err)
	}
	if raw, err := bare.History(); err != nil || raw != `{"entries":[]}` {
		t.Errorf("History with nothing kept = %s, %v; want an empty list", raw, err)
	}
	if _, err := bare.RecordAsk("who runs terraform", 1000); !errors.Is(err, errNoIndex) {
		t.Errorf("RecordAsk with no index error = %v, want %v", err, errNoIndex)
	}

	h, dir := openDemo(t)
	skipped := []string{
		"Angela Malone", "is angela around today", "where does malone sit",
		"send it to angela@example.com", "what is angela's team on", "ask kevin about retries",
		strings.Repeat("a", engine.MaxAskLen+1),
	}
	for testNum, q := range skipped {
		raw, err := h.RecordAsk(q, 1000)
		if err != nil || raw != `{"kept":false}` {
			t.Errorf("test %d: RecordAsk(%q) = %s, %v; want not kept", testNum, q, raw, err)
		}
	}
	if _, err := h.RecordAsk(" \n ", 1000); !errors.Is(err, engine.ErrBadArgs) {
		t.Errorf("RecordAsk of a blank question error = %v, want %v", err, engine.ErrBadArgs)
	}
	if _, err := os.Stat(engine.Dir(dir).History()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a skipped question wrote the history file: %v", err)
	}

	at := func(sec int64) string { return time.Unix(sec, 0).UTC().Format(time.RFC3339) }
	for i, q := range []string{"who  runs terraform", "who knows billing retries", "Who runs terraform"} {
		raw, err := h.RecordAsk(q, 1000+int64(i)*60)
		if err != nil || raw != `{"kept":true}` {
			t.Fatalf("RecordAsk(%q) = %s, %v; want kept", q, raw, err)
		}
	}
	raw, err := h.History()
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	want := historyView{Entries: []historyRow{
		{Question: "Who runs terraform", At: at(1120)}, {Question: "who knows billing retries", At: at(1060)},
	}}
	if diff := cmp.Diff(want, decodeHistory(t, raw)); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
	if raw, err = h.RemoveFromHistory("WHO RUNS TERRAFORM"); err != nil {
		t.Fatalf("RemoveFromHistory: %v", err)
	}
	want = historyView{Entries: []historyRow{{Question: "who knows billing retries", At: at(1060)}}}
	if diff := cmp.Diff(want, decodeHistory(t, raw)); diff != "" {
		t.Errorf("history after remove mismatch (-want +got):\n%s", diff)
	}
	if raw, err = h.ClearHistory(); err != nil || raw != `{"entries":[]}` {
		t.Errorf("ClearHistory = %s, %v; want an empty list", raw, err)
	}
	if _, err := os.Stat(engine.Dir(dir).History()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a clear left the history file: %v", err)
	}
	if raw, err = h.History(); err != nil || raw != `{"entries":[]}` {
		t.Errorf("History after clear = %s, %v; want an empty list", raw, err)
	}
	if _, err := h.ClearHistory(); err != nil {
		t.Errorf("ClearHistory with no file: %v", err)
	}
}
