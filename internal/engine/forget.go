package engine

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/fact"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
	"github.com/dcadolph/whotoask/internal/util"
)

// ForgetReport counts what one purge removed. It names nobody, since the
// person is on the exclusion list by the time it is read.
type ForgetReport struct {
	// Records is how many index records went.
	Records int
	// Mentions is how many references to the person were stripped.
	Mentions int
	// Dropped is how many conversations went whole.
	Dropped int
	// Edited is how many conversations lost the person and kept the rest.
	Edited int
	// Facts is how many recorded facts went.
	Facts int
	// Changes is how many change log entries were edited or dropped.
	Changes int
	// Votes is how many feedback votes went.
	Votes int
	// Self reports whether the record tied to the user named the person.
	Self bool
	// Saved is how many pins, saved asks, and page items went.
	Saved int
	// History is how many questions kept in history went.
	History int
}

// ForgetPerson purges p from everything whotoask stores in the directory: the
// index ix, which the caller loaded with its sources, the conversations eps,
// or the stored ones when eps is nil, the recorded facts, the change log, the
// feedback votes, the record tied to the user, any out-of-date mark keyed by one
// of their labels, every pin, saved ask, page item, and history question that
// names them, and any temporary file a killed write left. Every identifier p was
// known by goes on the exclusion list first, so a purge that stops partway still
// keeps them out of the next index, which finishes the job. It refuses with
// ErrSample on sample data. The caller holds the index lock.
func (s *Store) ForgetPerson(ix *index.Index, p *model.Person, eps *episode.Store) (ForgetReport, error) {
	var rep ForgetReport
	// The index follows its alias table to addresses p no longer shows, and the
	// other stores can still hold what was kept under one of those.
	ids, names := ix.ForgetIDs(p), ix.ForgetNames(p)
	purgeIDs := append([]model.ID{p.ID}, p.Identities...)
	for _, id := range ids {
		if !slices.Contains(purgeIDs, model.ID(id)) {
			purgeIDs = append(purgeIDs, model.ID(id))
		}
	}
	labels := personLabels(p, purgeIDs)
	if err := s.Exclude(ids, names...); err != nil {
		return rep, err
	}
	if err := s.dir.RemoveTemps(); err != nil {
		return rep, err
	}
	res := ix.Forget(p)
	rep.Records, rep.Mentions = res.Records, res.Mentions
	if err := s.SaveIndex(ix); err != nil {
		return rep, err
	}
	if eps == nil {
		var err error
		if eps, err = s.LoadEpisodes(); err != nil {
			return rep, err
		}
	}
	// One pass over the whole identity set. Passing the identities one at a
	// time let a later pass read an episode already edited by an earlier one as
	// a one-person conversation, and drop a bystander with it.
	rep.Dropped, rep.Edited = eps.ForgetPerson(purgeIDs)
	if err := s.SaveEpisodes(eps); err != nil {
		return rep, err
	}
	var err error
	if rep.Facts, err = s.ForgetFacts(purgeIDs); err != nil {
		return rep, err
	}
	if rep.Changes, err = s.ForgetChanges(changeLabels(labels, names, purgeIDs)); err != nil {
		return rep, err
	}
	if rep.Votes, err = s.ForgetVotes(purgeIDs); err != nil {
		return rep, err
	}
	if rep.Self, err = s.ForgetSelf(purgeIDs); err != nil {
		return rep, err
	}
	if _, err = s.ForgetStale(labels); err != nil {
		return rep, err
	}
	terms := personTerms(p, names, purgeIDs)
	if rep.Saved, err = s.ForgetSaved(labels, terms); err != nil {
		return rep, err
	}
	rep.History, err = s.ForgetHistory(terms)
	return rep, err
}

// ForgetVotes removes every feedback vote cast on one of ids and reports how
// many went. A vote stores the voted person's identifier, so a purge that left
// it would keep them on disk. A blank identity is skipped, since an empty
// filter matches every vote, and a missing file is left missing, so a purge
// never creates one.
func (s *Store) ForgetVotes(ids []model.ID) (int, error) {
	if _, err := os.Stat(s.dir.Feedback()); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	store, err := s.LoadFeedback()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range ids {
		person := strings.TrimSpace(string(id))
		if person == "" {
			continue
		}
		n, err := store.Clear(feedback.Filter{Person: person})
		removed += n
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// ForgetFacts removes every recorded fact naming one of ids and reports how
// many went. Facts survive re-indexing by design, so a purge that left them
// would keep answering questions about the person forever.
func (s *Store) ForgetFacts(ids []model.ID) (int, error) {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		if v := strings.ToLower(strings.TrimSpace(string(id))); v != "" {
			set[v] = true
		}
	}
	store, err := s.LoadFacts()
	if err != nil {
		return 0, err
	}
	return store.ForgetMatching(func(f fact.Fact) bool {
		return factRefNames(f.Subject, set) || factRefNames(f.Object, set)
	})
}

// ForgetChanges strips labels from the change log, so the history of who
// joined and left stops naming the person, and returns how many entries it
// edited or dropped.
func (s *Store) ForgetChanges(labels []string) (int, error) {
	entries, err := s.LoadChanges()
	if err != nil {
		return 0, err
	}
	kept, edited := ForgetChangeLabels(entries, labels)
	if edited == 0 {
		return 0, nil
	}
	return edited, s.SaveChanges(kept)
}

// personLabels returns every label a subject can be keyed by for p: the name,
// the email in its stored and normalized forms, and each identity.
func personLabels(p *model.Person, ids []model.ID) []string {
	labels := []string{p.Name, p.Email, util.NormalizeEmail(p.Email)}
	for _, id := range ids {
		labels = append(labels, string(id))
	}
	return labels
}

// changeLabels returns every label the change log can show for a person: labels,
// the full names their sources gave them, and each identity in ids as a bare
// handle, with and without its @, since a person known by a handle alone joins
// the log under it.
func changeLabels(labels, names []string, ids []model.ID) []string {
	out := slices.Concat(labels, names)
	for _, id := range ids {
		if _, handle, ok := strings.Cut(string(id), ":"); ok {
			handle = strings.TrimPrefix(handle, "@")
			out = append(out, handle, "@"+handle)
		}
	}
	return out
}

// canonicalLabels returns labels in the form the index keys subjects by, so a
// subject keyed by a purged person's name or address is found however it was
// spelled.
func canonicalLabels(labels []string) map[string]bool {
	set := make(map[string]bool, len(labels))
	for _, l := range labels {
		if v := index.CanonicalTopic(strings.TrimSpace(l)); v != "" {
			set[v] = true
		}
	}
	return set
}

// personTermLen is the shortest part of a purged person's name that a question
// is checked for, the same floor the person check in resolve reads.
const personTermLen = 3

// personTerms returns the words a question names p by: every part of the name
// of three bytes or more, every full name in names, the email and its mailbox
// name, and each identity with any kind cut off, all lowercased.
func personTerms(p *model.Person, names []string, ids []model.ID) map[string]bool {
	terms := map[string]bool{}
	for _, name := range names {
		terms[strings.ToLower(name)] = true
	}
	for _, tok := range text.Tokenize(text.FoldName(p.Name)) {
		if len(tok) >= personTermLen {
			terms[tok] = true
		}
	}
	if email := strings.ToLower(strings.TrimSpace(p.Email)); email != "" {
		terms[email] = true
		if local, _, _ := strings.Cut(email, "@"); local != "" {
			terms[local] = true
		}
	}
	for _, id := range ids {
		v := strings.ToLower(strings.TrimSpace(string(id)))
		if _, rest, ok := strings.Cut(v, ":"); ok {
			v = rest
		}
		if v != "" {
			terms[v] = true
		}
	}
	return terms
}

// namesTerms reports whether question q names a person through terms: one of
// its words is a term, or it holds the whole of a term of several words, such as
// a full name, or a term that is an address.
func namesTerms(q string, terms map[string]bool) bool {
	for _, tok := range text.Tokenize(text.FoldName(q)) {
		if terms[tok] {
			return true
		}
	}
	lower := strings.ToLower(q)
	for term := range terms {
		if strings.Contains(term, "@") && strings.Contains(lower, term) || text.HoldsName(q, term) {
			return true
		}
	}
	return false
}

// factRefNames reports whether a fact reference names one of the purged
// identities. References are kind:name by convention, so both the whole
// reference and the part after the kind are compared.
func factRefNames(ref string, ids map[string]bool) bool {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if ids[ref] {
		return true
	}
	if i := strings.IndexByte(ref, ':'); i >= 0 && ids[ref[i+1:]] {
		return true
	}
	return false
}
