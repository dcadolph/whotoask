package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// History returns the path of the questions the app kept as asked on this Mac.
func (d Dir) History() string { return filepath.Join(string(d), "history.json") }

// MaxHistory is the most questions history keeps. The oldest goes when a new one comes.
const MaxHistory = 500

// HistoryEntry is one question asked in the app and when it was kept.
type HistoryEntry struct {
	// Question is the question, as normalized.
	Question string `json:"question"`
	// At is when the question was last kept.
	At time.Time `json:"at"`
}

// HistoryRecord holds the questions asked in the app, newest first. It never holds a
// question that names a person, since the caller checks each one before keeping it. No
// ranking, count, or export reads it.
type HistoryRecord struct {
	// Entries are the kept questions, newest first.
	Entries []HistoryEntry `json:"entries,omitempty"`
}

// Add keeps q, normalized, at the top with the time at. A question already kept, ignoring
// case, moves to the top as newly typed, with the new time. A question that is blank or too
// long to keep changes nothing. The oldest entries past MaxHistory go.
func (r *HistoryRecord) Add(q string, at time.Time) {
	q, err := cleanAsk(q)
	if err != nil {
		return
	}
	r.Remove(q)
	r.Entries = slices.Insert(r.Entries, 0, HistoryEntry{Question: q, At: at.UTC()})
	if len(r.Entries) > MaxHistory {
		r.Entries = r.Entries[:MaxHistory]
	}
}

// Remove drops the entry that is the same question as q and reports whether one went.
func (r *HistoryRecord) Remove(q string) bool {
	before := len(r.Entries)
	r.Entries = slices.DeleteFunc(r.Entries, func(e HistoryEntry) bool {
		return sameAsk(e.Question, q)
	})
	return len(r.Entries) != before
}

// LoadHistory reads the kept questions. A missing file is an empty record. It is sealed
// with the same codec as the index.
func (s *Store) LoadHistory() (*HistoryRecord, error) {
	return readSealed[HistoryRecord](s.dir.History(), s.codec, "history")
}

// UpdateHistory runs edit on the history record under the record's own lock and writes it
// back when edit succeeded and changed it. It never takes the index lock. It returns the
// record as written, or as loaded when nothing changed.
func (s *Store) UpdateHistory(edit func(*HistoryRecord) error) (*HistoryRecord, error) {
	return updateSealed(s.dir.History(), s.codec, "history", edit)
}

// ClearHistory removes the history file under its lock. A missing file stays missing.
func (s *Store) ClearHistory() error {
	path := s.dir.History()
	unlock, err := util.LockFile(path + util.LockSuffix)
	if err != nil {
		return fmt.Errorf("history: %w", err)
	}
	defer unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("history: remove %s: %w", path, err)
	}
	return nil
}

// RewriteHistory re-persists the history record under c, reading it with the store's codec,
// so a vault encrypt seals it and a decrypt opens it. A missing file is left missing.
func (s *Store) RewriteHistory(c vault.Codec) error {
	return rewriteSealed[HistoryRecord](s.dir.History(), s.codec, c, "history")
}

// ForgetHistory drops every kept question that names one of a purged person's terms and
// returns how many went. A missing file is left missing.
func (s *Store) ForgetHistory(terms map[string]bool) (int, error) {
	removed := 0
	_, err := s.UpdateHistory(func(r *HistoryRecord) error {
		before := len(r.Entries)
		r.Entries = slices.DeleteFunc(r.Entries, func(e HistoryEntry) bool {
			return namesTerms(e.Question, terms)
		})
		removed = before - len(r.Entries)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}
