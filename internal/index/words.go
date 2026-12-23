// The words a question is searched by, with common words left out unless the
// index knows them as a name.

package index

import (
	"slices"
	"strings"
	"sync"

	"github.com/dcadolph/whotoask/internal/text"
)

// namedWords holds the common words an index uses as a name. It is worked out
// on the first question that has a common word in it, since most have none.
type namedWords struct {
	// once guards words, which concurrent searches may ask for first.
	once sync.Once
	// words are the stems of the common words some name in the index holds.
	words map[string]bool
}

// queryWords returns the words of query to search by. A common word is left
// out, since it matches whoever happened to write it and explains nothing,
// unless the index holds it as a name. A question of nothing but common words
// keeps them all, because they are then all there is to go on.
func (ix *Index) queryWords(query string) []string {
	words := tokenize(query)
	kept := make([]string, 0, len(words))
	for _, w := range words {
		if !text.Common(w) || ix.isNamed(w) {
			kept = append(kept, w)
		}
	}
	if len(kept) == 0 {
		return words
	}
	return kept
}

// isNamed reports whether the common word is part of the name of a person,
// team, channel, or subject in the index.
func (ix *Index) isNamed(word string) bool {
	if ix.named == nil {
		return false
	}
	ix.named.once.Do(func() { ix.named.words = ix.commonNames() })
	return ix.named.words[stem(word)]
}

// commonNames returns the stem of every common word found in a name the index
// holds: people, teams, channels, declared subjects, and the subjects, titles,
// and teams on each person's record. A channel's description and the prose
// people wrote are not names, so a common word there keeps nothing.
func (ix *Index) commonNames() map[string]bool {
	out := make(map[string]bool)
	seen := make(map[string]bool)
	note := func(names ...string) {
		for _, name := range names {
			if seen[name] {
				continue
			}
			seen[name] = true
			for _, w := range tokenize(strings.ReplaceAll(name, "_", " ")) {
				if text.Common(w) {
					out[stem(w)] = true
				}
			}
		}
	}
	for id, p := range ix.Graph.People {
		note(p.Name)
		if id.IsTeam() {
			note(handleWords(id)...)
		}
	}
	for _, t := range ix.Graph.Teams {
		note(t.Name)
	}
	for _, t := range ix.Graph.Topics {
		if t.Salient() {
			note(string(t.ID))
		}
	}
	for _, pt := range ix.texts {
		note(slices.Concat(pt.Topics, pt.Titles, pt.Teams)...)
	}
	for _, ct := range ix.channelTexts {
		note(ct.Name)
		note(ct.Topics...)
	}
	return out
}
