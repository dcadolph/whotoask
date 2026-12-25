// Keeping credentials out of the index, and taking out the ones an earlier
// version let in.

package index

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
)

// scrubRecords strips credential-shaped substrings from every prose field
// before anything downstream sees it: the postings, the stored source
// records, and every answer derive from the scrubbed copy. People paste keys
// into chat and tickets, and a who-knows-what index must never double as a
// where-the-secrets-are index. The connectors scrub what they split into
// topics, and a topic that still holds a credential, such as a label somebody
// made of one, is dropped here.
func scrubRecords(records []connector.Record) []connector.Record {
	out := make([]connector.Record, len(records))
	seen := make(secretTopics)
	for i, rec := range records {
		rec.Text, _ = text.Scrub(rec.Text)
		out[i], _ = seen.scrub(rec)
	}
	return out
}

// scrubHeld takes the credentials out of the records already held, which an
// earlier version may have stored, and reports whether it found any. Their text
// is gone and only its search terms are left, so a term goes when it is a
// credential on its own.
func (ix *Index) scrubHeld() bool {
	found := false
	seen := make(secretTopics)
	for _, recs := range ix.sources {
		for i, rec := range recs {
			clean, changed := seen.scrub(rec)
			if slices.ContainsFunc(clean.Terms, text.IsSecretTerm) {
				clean.Terms = slices.DeleteFunc(slices.Clone(clean.Terms), text.IsSecretTerm)
				changed = true
			}
			if changed {
				recs[i], found = clean, true
			}
		}
	}
	return found
}

// ScrubStored takes the credentials an earlier version stored out of the index
// and its source records, and rebuilds the index without them. It reports
// whether there were any, and changes nothing when there were none. A save after
// it keeps the time the index was built, since no source was read. Call
// LoadSources first, and join identities again after it reports true.
func (ix *Index) ScrubStored() bool {
	if !ix.scrubHeld() {
		return false
	}
	// Everybody's weight is worked out as it was when the index was built, so the
	// clean moves nobody up or down.
	now := ix.now
	if !ix.builtAt.IsZero() {
		ix.now = func() time.Time { return ix.builtAt }
	}
	ix.rebuild()
	ix.now = now
	ix.keepBuiltAt = true
	return true
}

// DropSources lets go of the source records, as in an index loaded to answer
// questions, so a save leaves the ones on disk alone.
func (ix *Index) DropSources() { ix.sources = nil }

// StripStored takes the credentials an earlier version stored out of the loaded
// index itself, for when its source records cannot be read and it cannot be
// rebuilt. Nothing it leaves shows or matches one. It is for answering questions
// only: ScrubStored cleans what is saved.
func (ix *Index) StripStored() {
	seen := make(secretTopics)
	gone := make(map[model.ID]bool)
	words := make(map[string]bool)
	note := func(topic string) bool {
		if !seen.holds(topic) {
			return false
		}
		gone[topicID(topic)] = true
		for _, tok := range tokenize(topic) {
			words[stem(tok)] = strings.ContainsAny(tok, "0123456789") || words[stem(tok)]
		}
		return true
	}
	scrub := func(s *string) { *s, _ = text.Scrub(*s) }
	for _, pt := range ix.texts {
		pt.Topics = slices.DeleteFunc(pt.Topics, note)
		for i := range pt.Titles {
			scrub(&pt.Titles[i])
		}
	}
	for _, ct := range ix.channelTexts {
		ct.Topics = slices.DeleteFunc(ct.Topics, note)
		scrub(&ct.Topic)
	}
	for id, topic := range ix.Graph.Topics {
		if note(string(id)) || note(topic.Name) {
			gone[id] = true
		}
	}
	drop := func(id model.ID) bool { return gone[id] }
	for id := range gone {
		delete(ix.Graph.Topics, id)
		delete(ix.topicVecs, id)
	}
	for _, topic := range ix.Graph.Topics {
		maps.DeleteFunc(topic.Near, func(id model.ID, _ model.Tie) bool { return gone[id] })
	}
	for _, p := range ix.Graph.People {
		scrub(&p.Title)
		for _, held := range []map[model.ID]float64{p.Topics, p.Recent, p.Direct, p.Stated} {
			maps.DeleteFunc(held, func(id model.ID, _ float64) bool { return gone[id] })
		}
		maps.DeleteFunc(p.Quiet, func(id model.ID, _ bool) bool { return gone[id] })
		p.Owns = slices.DeleteFunc(p.Owns, drop)
	}
	for _, ch := range ix.Graph.Channels {
		scrub(&ch.Topic)
		maps.DeleteFunc(ch.Topics, func(id model.ID, _ float64) bool { return gone[id] })
	}
	for _, postings := range []map[string]map[model.ID]float64{ix.postings, ix.channelPostings} {
		maps.DeleteFunc(postings, func(term string, _ map[model.ID]float64) bool {
			return words[term] || text.IsSecretTerm(term)
		})
	}
	ix.refreshStats()
}

// secretTopics remembers which topics hold a credential, since a record repeats
// a topic once for every time it was worked on.
type secretTopics map[string]bool

// holds reports whether a topic holds a credential.
func (s secretTopics) holds(topic string) bool {
	secret, known := s[topic]
	if !known {
		_, found := text.Scrub(topic)
		secret = found > 0 || text.HoldsSecret(topic)
		s[topic] = secret
	}
	return secret
}

// scrub returns rec with its title scrubbed and every topic that holds a
// credential left out, and reports whether anything changed. It never writes
// to what rec shares with its caller.
func (s secretTopics) scrub(rec connector.Record) (connector.Record, bool) {
	title, found := text.Scrub(rec.Title)
	rec.Title = title
	changed := found > 0
	for _, list := range []*[]string{&rec.Topics, &rec.WeakTopics, &rec.RecentTopics, &rec.DirectTopics} {
		if slices.ContainsFunc(*list, s.holds) {
			*list = slices.DeleteFunc(slices.Clone(*list), s.holds)
			changed = true
		}
	}
	for topic := range rec.TopicTimes {
		if !s.holds(topic) {
			continue
		}
		kept := make(connector.TopicTimes, len(rec.TopicTimes))
		for top, at := range rec.TopicTimes {
			if !s.holds(top) {
				kept[top] = at
			}
		}
		rec.TopicTimes, changed = kept, true
		break
	}
	if rec.Kind == connector.KindTopic && s.holds(rec.Name) {
		// A subject with no name is one the index leaves out.
		rec.Name, rec.Links, rec.Folders = "", nil, nil
		changed = true
	}
	linked := func(l connector.TopicLink) bool { return s.holds(l.To) }
	if slices.ContainsFunc(rec.Links, linked) {
		rec.Links = slices.DeleteFunc(slices.Clone(rec.Links), linked)
		changed = true
	}
	return rec, changed
}
