package engine

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/fact"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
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
}

// ForgetPerson purges p from everything whotoask stores in the directory: the
// index ix, which the caller loaded with its sources, the conversations eps,
// or the stored ones when eps is nil, the recorded facts, the change log, the
// feedback votes, the record tied to the user, and any out-of-date mark keyed by
// one of their labels. Every identifier p was known
// by goes on the exclusion list first, so a purge that stops partway still
// keeps them out of the next index, which finishes the job. It refuses with
// ErrSample on sample data. The caller holds the index lock.
func (s *Store) ForgetPerson(ix *index.Index, p *model.Person, eps *episode.Store) (ForgetReport, error) {
	var rep ForgetReport
	purgeIDs := append([]model.ID{p.ID}, p.Identities...)
	labels := changeLabels(p, purgeIDs)
	if err := s.Exclude(ix.ForgetIDs(p)); err != nil {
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
	if rep.Changes, err = s.ForgetChanges(labels); err != nil {
		return rep, err
	}
	if rep.Votes, err = s.ForgetVotes(purgeIDs); err != nil {
		return rep, err
	}
	if rep.Self, err = s.ForgetSelf(purgeIDs); err != nil {
		return rep, err
	}
	_, err = s.ForgetStale(labels)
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

// changeLabels returns every label the change log can show for p: the name,
// the email in its stored and normalized forms, and each identity.
func changeLabels(p *model.Person, ids []model.ID) []string {
	labels := []string{p.Name, p.Email, util.NormalizeEmail(p.Email)}
	for _, id := range ids {
		labels = append(labels, string(id))
	}
	return labels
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
