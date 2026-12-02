package core

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// historyRow is one kept question in the JSON History returns.
type historyRow struct {
	// Question is the question, as normalized.
	Question string `json:"question"`
	// At is when the question was last kept, RFC 3339 in UTC.
	At string `json:"at"`
}

// historyView is the JSON shape History returns. It holds no person and no count.
type historyView struct {
	// Entries are the kept questions, newest first.
	Entries []historyRow `json:"entries"`
}

// recordedView is the JSON shape RecordAsk returns.
type recordedView struct {
	// Kept reports whether the question was kept.
	Kept bool `json:"kept"`
}

// historyJSON encodes r as History returns it.
func historyJSON(r *engine.HistoryRecord) (string, error) {
	v := historyView{Entries: []historyRow{}}
	for _, e := range r.Entries {
		v.Entries = append(v.Entries, historyRow{Question: e.Question, At: e.At.UTC().Format(time.RFC3339)})
	}
	return toJSON(v)
}

// History returns the questions kept on this Mac, newest first, each with when it was last kept.
func (h *Handle) History() (out string, err error) {
	defer rescue("history", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.store.LoadHistory()
	if err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return historyJSON(r)
}

// RecordAsk keeps question, normalized, at the top of history at nowUnix, the host's clock in
// seconds since the Unix epoch, and returns whether it was kept. A question already kept moves to
// the top. A question too long to keep or that names a person is not kept, writes nothing, and is
// not an error. It refuses a blank question.
func (h *Handle) RecordAsk(question string, nowUnix int64) (out string, err error) {
	defer rescue("record ask", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	q := engine.NormalizeAsk(question)
	if q == "" {
		return "", fmt.Errorf("core: %w: a question to keep is blank", engine.ErrBadArgs)
	}
	if utf8.RuneCountInString(q) > engine.MaxAskLen || resolve.NamesPerson(l.eng.Index(), q) {
		return toJSON(recordedView{})
	}
	if _, err := h.store.UpdateHistory(func(r *engine.HistoryRecord) error {
		r.Add(q, time.Unix(nowUnix, 0))
		return nil
	}); err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return toJSON(recordedView{Kept: true})
}

// RemoveFromHistory drops the kept question that is the same as question and returns what
// History returns.
func (h *Handle) RemoveFromHistory(question string) (out string, err error) {
	defer rescue("remove from history", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.store.UpdateHistory(func(r *engine.HistoryRecord) error {
		r.Remove(strings.TrimSpace(question))
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return historyJSON(r)
}

// ClearHistory deletes every kept question on this Mac and returns what History returns, which
// is then empty.
func (h *Handle) ClearHistory() (out string, err error) {
	defer rescue("clear history", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	if err := h.store.ClearHistory(); err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return historyJSON(&engine.HistoryRecord{})
}
