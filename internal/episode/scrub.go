package episode

import (
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/text"
)

// scrubEpisode takes the credentials out of everything an episode carries in
// plain words: its title, its place, its body, and the messages kept with it.
// It returns how many it found. The messages are copied before one changes, so
// a caller's slice is never written to.
func scrubEpisode(ep *Episode) int {
	total := 0
	for _, field := range []*string{&ep.Title, &ep.Place, &ep.Body} {
		clean, found := text.Scrub(*field)
		*field, total = clean, total+found
	}
	copied := false
	for i, n := range ep.Archive {
		clean, found := text.Scrub(n.Text)
		if found == 0 {
			continue
		}
		if !copied {
			ep.Archive, copied = slices.Clone(ep.Archive), true
		}
		ep.Archive[i].Text = clean
		total += found
	}
	return total
}

// ScrubStored takes the credentials an earlier version stored out of every
// episode and out of the search terms, and reports whether there were any. The
// body of an episode is not stored, so what it gave the search terms is judged
// one term at a time: a term goes when it came from a credential in the title,
// the place, or a kept message, or when it is a credential on its own.
func (s *Store) ScrubStored() bool {
	changed := false
	for _, ep := range s.episodes {
		clean := *ep
		if scrubEpisode(&clean) == 0 {
			continue
		}
		kept := make(map[string]bool)
		for _, term := range text.Terms(searchText(&clean, "")) {
			kept[term] = true
		}
		for _, term := range text.Terms(searchText(ep, "")) {
			if !kept[term] {
				s.dropTerm(term, ep.ID)
			}
		}
		*ep = clean
		changed = true
	}
	for term, posting := range s.postings {
		if !text.IsSecretTerm(term) {
			continue
		}
		for id := range posting {
			s.dropTerm(term, id)
		}
		changed = true
	}
	return changed
}

// dropTerm removes one term of one episode from the search index.
func (s *Store) dropTerm(term, id string) {
	delete(s.postings[term], id)
	if len(s.postings[term]) == 0 {
		delete(s.postings, term)
	}
	if terms, ok := s.termsOf[id]; ok {
		s.termsOf[id] = slices.DeleteFunc(terms, func(t string) bool { return t == term })
	}
}

// searchText returns the text an episode is found by: body, which is only at
// hand when the episode is added, with its title, its place, and the messages
// kept with it.
func searchText(ep *Episode, body string) string {
	return strings.TrimSpace(body + " " + ep.Text() + " " + ep.ArchiveText())
}
