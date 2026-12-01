package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Stale returns the path of the subjects the user marked out of date on this Mac.
func (d Dir) Stale() string { return filepath.Join(string(d), "stale.json") }

// StaleRecord holds the subjects the user marked out of date on this Mac. A mark holds a
// subject's name and when it was set, and nothing about any person. No ranking, count, or
// export reads it.
type StaleRecord struct {
	// Subjects maps a subject's name, as the index holds it, to when the user marked it.
	Subjects map[string]time.Time `json:"subjects,omitempty"`
}

// Marked returns when the earliest of names was marked, and false when none was.
func (r *StaleRecord) Marked(names []string) (time.Time, bool) {
	var first time.Time
	found := false
	for _, n := range names {
		at, ok := r.Subjects[n]
		if !ok {
			continue
		}
		if !found || at.Before(first) {
			first = at
		}
		found = true
	}
	return first, found
}

// readStale reads the marks at path under codec. A missing file is an empty record. With a
// nil codec a sealed file returns an error matching vault.ErrEncrypted, so the caller can
// point at the key.
func readStale(path string, codec vault.Codec) (*StaleRecord, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &StaleRecord{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("marks: read %s: %w", path, err)
	}
	if codec == nil {
		codec = vault.Plain{}
	}
	if raw, err = codec.Decode(raw); err != nil {
		return nil, fmt.Errorf("marks: decode %s: %w", path, err)
	}
	var r StaleRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("marks: parse %s: %w", path, err)
	}
	return &r, nil
}

// writeStale writes r to path atomically, sealed under codec when it is set.
func writeStale(path string, r *StaleRecord, codec vault.Codec) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("marks: encode: %w", err)
	}
	if codec != nil {
		if raw, err = codec.Encode(raw); err != nil {
			return fmt.Errorf("marks: seal: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("marks: %w", err)
	}
	if err := util.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("marks: write %s: %w", path, err)
	}
	return nil
}

// LoadStale reads the subjects the user marked out of date. A missing file is an empty
// record. It is sealed with the same codec as the index.
func (s *Store) LoadStale() (*StaleRecord, error) {
	return readStale(s.dir.Stale(), s.codec)
}

// RewriteStale re-persists existing marks under c, reading them with the store's codec, so
// a vault encrypt seals them and a decrypt opens them. A missing file is left missing.
func (s *Store) RewriteStale(c vault.Codec) error {
	if _, err := os.Stat(s.dir.Stale()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	r, err := s.LoadStale()
	if err != nil {
		return err
	}
	return writeStale(s.dir.Stale(), r, c)
}

// MarkStale marks the subject named name out of date at at. A subject already marked keeps
// the time it was first marked. The caller resolves name to the subject's name as the index
// holds it, and holds the index lock.
func (s *Store) MarkStale(name string, at time.Time) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: a mark needs a subject", ErrBadArgs)
	}
	r, err := s.LoadStale()
	if err != nil {
		return err
	}
	if _, ok := r.Subjects[name]; ok {
		return nil
	}
	if r.Subjects == nil {
		r.Subjects = map[string]time.Time{}
	}
	r.Subjects[name] = at.UTC()
	return writeStale(s.dir.Stale(), r, s.codec)
}

// ClearStale removes the mark on every one of names. Names that hold no mark change nothing,
// and a missing file is left missing. The caller holds the index lock.
func (s *Store) ClearStale(names []string) error {
	_, err := s.dropStale(func(name string) bool { return slices.Contains(names, name) })
	return err
}

// ForgetStale drops any mark keyed by one of a purged person's labels, compared in the form
// the index keys subjects by, so no mark is ever keyed by a person who was forgotten. It
// reports whether any went. A missing file is left missing. The caller holds the index lock.
func (s *Store) ForgetStale(labels []string) (bool, error) {
	set := make(map[string]bool, len(labels))
	for _, l := range labels {
		if v := index.CanonicalTopic(strings.TrimSpace(l)); v != "" {
			set[v] = true
		}
	}
	return s.dropStale(func(name string) bool { return set[index.CanonicalTopic(name)] })
}

// dropStale removes every mark whose subject gone reports, writes the file back only when
// one went, and reports whether any did. A missing file is left missing.
func (s *Store) dropStale(gone func(name string) bool) (bool, error) {
	if _, err := os.Stat(s.dir.Stale()); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	r, err := s.LoadStale()
	if err != nil {
		return false, err
	}
	before := len(r.Subjects)
	maps.DeleteFunc(r.Subjects, func(name string, _ time.Time) bool { return gone(name) })
	if len(r.Subjects) == before {
		return false, nil
	}
	return true, writeStale(s.dir.Stale(), r, s.codec)
}
