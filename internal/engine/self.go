package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// SelfPicked is how a record picked by hand says it was tied.
const SelfPicked = "picked"

// Self returns the path of the record of which person in the index is the user.
func (d Dir) Self() string { return filepath.Join(string(d), "self.json") }

// SelfEntry is one answer to who the user is: the person it named and when.
type SelfEntry struct {
	// Person is the canonical id of the person named when the answer was saved.
	Person string `json:"person"`
	// At is when the answer was saved.
	At time.Time `json:"at"`
}

// SelfRecord holds every answer to who the user is, kept apart per source so
// two sign-ins naming two different people are caught rather than one of them
// winning.
type SelfRecord struct {
	// Sources maps a source name to the person its sign-in named.
	Sources map[string]SelfEntry `json:"sources,omitempty"`
	// Picked is the person the user picked by hand, nil when none was.
	Picked *SelfEntry `json:"picked,omitempty"`
}

// SelfTie is who the user is in one index and how that is known. A zero Person
// means no record is tied.
type SelfTie struct {
	// Person is the canonical id of the user's own record, empty when none is tied.
	Person model.ID
	// Via names the sources whose sign-ins tied the record, sorted, or holds
	// SelfPicked for a hand pick. It is empty when no record is tied.
	Via []string
	// At is when the newest answer behind the tie was saved.
	At time.Time
	// Conflict names the sources, sorted, whose sign-ins name different people,
	// so no record is tied. It is empty otherwise.
	Conflict []string
}

// live maps the person e named through ix's joins, and reports false when that
// person is no longer in ix or is a team of record. An address the joins do not
// key a person by still names the one person whose email it is, as forget finds
// a person, and names nobody when several share it.
func live(ix *index.Index, e SelfEntry) (model.ID, bool) {
	key := strings.TrimSpace(e.Person)
	if key == "" {
		return "", false
	}
	p := ix.Graph.People[ix.CanonicalID(model.ID(key))]
	if p == nil {
		p = ix.Graph.People[ix.CanonicalID(model.ID(strings.ToLower(key)))]
	}
	if p == nil && strings.Contains(key, "@") {
		p = byEmail(ix, util.NormalizeEmail(key))
	}
	if p == nil || p.ID.IsTeam() {
		return "", false
	}
	return p.ID, true
}

// byEmail returns the one person in ix whose normalized email is email, nil
// when nobody or several people hold it.
func byEmail(ix *index.Index, email string) *model.Person {
	var found *model.Person
	for _, p := range ix.Graph.People {
		if util.NormalizeEmail(p.Email) != email {
			continue
		}
		if found != nil {
			return nil
		}
		found = p
	}
	return found
}

// Tie reads who the user is from r against ix. Each answer is mapped through
// the index's current joins, and an answer naming someone no longer in ix
// counts for nothing. The sign-ins win over a hand pick: when they all name one
// person that person is the tie, and when they name several nobody is. A hand
// pick ties the record only when no sign-in names anyone.
func (r *SelfRecord) Tie(ix *index.Index) SelfTie {
	if r == nil {
		return SelfTie{}
	}
	named := map[model.ID][]string{}
	var newest time.Time
	for _, source := range slices.Sorted(maps.Keys(r.Sources)) {
		e := r.Sources[source]
		id, ok := live(ix, e)
		if !ok {
			continue
		}
		named[id] = append(named[id], source)
		if e.At.After(newest) {
			newest = e.At
		}
	}
	switch len(named) {
	case 0:
	case 1:
		for id, via := range named {
			return SelfTie{Person: id, Via: via, At: newest}
		}
	default:
		var all []string
		for _, via := range named {
			all = append(all, via...)
		}
		slices.Sort(all)
		return SelfTie{Conflict: all}
	}
	if r.Picked != nil {
		if id, ok := live(ix, *r.Picked); ok {
			return SelfTie{Person: id, Via: []string{SelfPicked}, At: r.Picked.At}
		}
	}
	return SelfTie{}
}

// readSelf reads the record at path under codec. A missing file is an empty
// record. With a nil codec a sealed file returns an error matching
// vault.ErrEncrypted, so the caller can point at the key.
func readSelf(path string, codec vault.Codec) (*SelfRecord, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &SelfRecord{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("own record: read %s: %w", path, err)
	}
	if codec == nil {
		codec = vault.Plain{}
	}
	if raw, err = codec.Decode(raw); err != nil {
		return nil, fmt.Errorf("own record: decode %s: %w", path, err)
	}
	var r SelfRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("own record: parse %s: %w", path, err)
	}
	return &r, nil
}

// writeSelf writes r to path atomically, sealed under codec when it is set.
func writeSelf(path string, r *SelfRecord, codec vault.Codec) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("own record: encode: %w", err)
	}
	if codec != nil {
		if raw, err = codec.Encode(raw); err != nil {
			return fmt.Errorf("own record: seal: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("own record: %w", err)
	}
	if err := util.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("own record: write %s: %w", path, err)
	}
	return nil
}

// LoadSelf reads the record of who the user is. A missing file is an empty
// record. It is sealed with the same codec as the index, since it says which
// person in the index sits at this Mac.
func (s *Store) LoadSelf() (*SelfRecord, error) {
	return readSelf(s.dir.Self(), s.codec)
}

// OwnRecord returns the person in ix tied to the user: the one a GitHub, Jira, or Confluence
// sign-in names, or the one picked by hand when none does. It is the one identity recall and
// near answer for, on every surface. With no record tied it returns an error matching
// ErrNoIdentity that says how one gets tied, and when sign-ins name different people the
// error names the sources.
func (s *Store) OwnRecord(ix *index.Index) (model.ID, error) {
	r, err := s.LoadSelf()
	if err != nil {
		return "", err
	}
	tie := r.Tie(ix)
	switch {
	case len(tie.Conflict) > 0:
		return "", fmt.Errorf("%w: your sign-ins to %s name different people: "+
			"index each of them with your own sign-in", ErrNoIdentity, strings.Join(tie.Conflict, " and "))
	case tie.Person == "":
		return "", fmt.Errorf("%w: index GitHub, Jira, or Confluence with your own sign-in, "+
			"or pick yours once with whotoask me pick EMAIL or under My record in the Mac app", ErrNoIdentity)
	}
	return tie.Person, nil
}

// SaveSelf writes the record of who the user is under the store's codec.
func (s *Store) SaveSelf(r *SelfRecord) error {
	return writeSelf(s.dir.Self(), r, s.codec)
}

// RewriteSelf re-persists an existing record under c, reading it with the
// store's codec, so a vault encrypt seals it and a decrypt opens it. A missing
// record is left missing.
func (s *Store) RewriteSelf(c vault.Codec) error {
	if _, err := os.Stat(s.dir.Self()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	r, err := s.LoadSelf()
	if err != nil {
		return err
	}
	return writeSelf(s.dir.Self(), r, c)
}

// ClaimSelf records the person id names in ix as the user's own record, picked
// by hand. It is allowed once per data directory and only while no sign-in
// names anyone, tied or in conflict. It refuses with ErrSample on sample data,
// ErrSelfTied when a sign-in names someone, ErrSelfPicked when a pick exists,
// and ErrBadArgs when id is not a person in ix. The caller holds the index lock.
func (s *Store) ClaimSelf(ix *index.Index, id string, at time.Time) error {
	loadedAt, err := s.LoadSample()
	if err != nil {
		return err
	}
	if !loadedAt.IsZero() {
		return ErrSample
	}
	r, err := s.LoadSelf()
	if err != nil {
		return err
	}
	tie := r.Tie(ix)
	if len(tie.Conflict) > 0 || (tie.Person != "" && !slices.Contains(tie.Via, SelfPicked)) {
		return ErrSelfTied
	}
	if r.Picked != nil {
		return ErrSelfPicked
	}
	person, ok := live(ix, SelfEntry{Person: strings.TrimSpace(id)})
	if !ok {
		return fmt.Errorf("%w: no person in the index has that email or id", ErrBadArgs)
	}
	r.Picked = &SelfEntry{Person: string(person), At: at.UTC()}
	return s.SaveSelf(r)
}

// ForgetSelf drops every answer that named one of ids, so a purged person is no
// longer anyone's own record, and reports whether any did. A missing record is
// left missing. The caller holds the index lock.
func (s *Store) ForgetSelf(ids []model.ID) (bool, error) {
	if _, err := os.Stat(s.dir.Self()); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	r, err := s.LoadSelf()
	if err != nil {
		return false, err
	}
	gone := func(e SelfEntry) bool {
		return slices.ContainsFunc(ids, func(id model.ID) bool { return strings.EqualFold(string(id), e.Person) })
	}
	before := len(r.Sources)
	maps.DeleteFunc(r.Sources, func(_ string, e SelfEntry) bool { return gone(e) })
	dropped := len(r.Sources) != before
	if r.Picked != nil && gone(*r.Picked) {
		r.Picked = nil
		dropped = true
	}
	if !dropped {
		return false, nil
	}
	return true, s.SaveSelf(r)
}

// selfNamed returns the people in ix that ids name, sorted. A team of record and
// an identifier the index does not hold name nobody.
func selfNamed(ix *index.Index, ids []string) []model.ID {
	var out []model.ID
	for _, raw := range ids {
		if id, ok := live(ix, SelfEntry{Person: raw}); ok {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// tieSelf asks src whose credential it holds and saves the person that names in
// ix as source's answer to who the user is. It runs after the fold, so it can
// never fail an index: a failed call warns and leaves the earlier answer alone.
// An answer naming nobody in ix, or more than one person, clears the source's
// answer. Sample data is never tied. Nothing it logs names the person.
func (x *Indexer) tieSelf(ctx context.Context, source string, src connector.SelfSource, ix *index.Index) {
	ids, err := src.Self(ctx)
	if err != nil {
		if ctx.Err() == nil {
			fmt.Fprintf(x.log(), "warning: %s did not say whose sign-in this is, so your own record is left as it was: %v\n",
				source, err)
		}
		return
	}
	if err := x.saveSelfAnswer(source, selfNamed(ix, ids)); err != nil {
		fmt.Fprintf(x.log(), "warning: could not save which record is yours: %v\n", err)
	}
}

// saveSelfAnswer saves source's answer to who the user is under the index lock:
// the one person named, or no answer when named holds none or several.
func (x *Indexer) saveSelfAnswer(source string, named []model.ID) error {
	unlock, err := util.LockFile(x.Dir.Index() + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	// A wipe since the fold took the record too, and it stays gone.
	if !x.indexExists() {
		return nil
	}
	st, err := x.store()
	if err != nil {
		return err
	}
	if loadedAt, err := st.LoadSample(); err != nil || !loadedAt.IsZero() {
		return err
	}
	r, err := st.LoadSelf()
	if err != nil {
		return err
	}
	if r.Sources == nil {
		r.Sources = map[string]SelfEntry{}
	}
	_, had := r.Sources[source]
	switch len(named) {
	case 1:
		r.Sources[source] = SelfEntry{Person: string(named[0]), At: x.now().UTC()}
		fmt.Fprintf(x.log(), "your %s sign-in names your own record in the index\n", source)
	case 0:
		if !had {
			return nil
		}
		delete(r.Sources, source)
		fmt.Fprintf(x.log(), "your %s sign-in names nobody in the index\n", source)
	default:
		delete(r.Sources, source)
		fmt.Fprintf(x.log(), "your %s sign-in names more than one person in the index, so it ties no record\n", source)
	}
	return st.SaveSelf(r)
}
