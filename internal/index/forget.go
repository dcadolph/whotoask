package index

import (
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
	"github.com/dcadolph/whotoask/internal/util"
)

// ForgetResult reports what purging a person removed.
type ForgetResult struct {
	// Records is how many stored source records were dropped.
	Records int
	// Mentions is how many references to the person were removed from other
	// records, such as channel member lists.
	Mentions int
}

// Forget removes a person from the index: every source record that is theirs,
// and every reference to them in other records, then rebuilds. The next save
// persists an index with no trace of them. An identifier forget lists in the
// exclusion list keeps them out of every later index.
func (ix *Index) Forget(p *model.Person) ForgetResult {
	ids := ix.forgetIDs(p, ix.aliasGroups())
	names := ix.nameKeys(p, ids)
	return ix.forgetSet(ids, func(s string) bool { return ids[s] || names[s] })
}

// ForgetMatching purges every person holding an identifier has claims, the way
// Forget purges one, and returns what went with the sorted identifiers those
// people were known by. A person joined to a claimed identifier is purged whole,
// so an address that reached the index under a join is caught with the rest. A
// stored mention of a claimed identifier is stripped even when nobody in the
// graph holds it, such as a channel member with no record of their own. A nil
// has purges nothing.
func (ix *Index) ForgetMatching(has func(string) bool) (ForgetResult, []string) {
	if has == nil {
		return ForgetResult{}, nil
	}
	ids, names := make(map[string]bool), make(map[string]bool)
	groups := ix.aliasGroups()
	for _, p := range ix.Graph.People {
		if p.ID.IsTeam() {
			continue
		}
		pids := ix.forgetIDs(p, groups)
		for id := range pids {
			if has(id) {
				maps.Copy(ids, pids)
				maps.Copy(names, ix.nameKeys(p, pids))
				break
			}
		}
	}
	if len(ids) == 0 && !ix.holdsMatching(has) {
		return ForgetResult{}, nil
	}
	res := ix.forgetSet(ids, func(s string) bool { return ids[s] || names[s] || has(s) })
	return res, slices.Sorted(maps.Keys(ids))
}

// holdsMatching reports whether any stored record belongs to someone has
// claims or mentions them. It changes nothing.
func (ix *Index) holdsMatching(has func(string) bool) bool {
	named := managerNamer(maps.Values(ix.sources), has)
	for _, recs := range ix.sources {
		for _, rec := range recs {
			if recordIsPerson(rec, has) || stripMentions(&rec, has, named) > 0 {
				return true
			}
		}
	}
	return false
}

// ForgetIDs returns every identifier the person is known by, trimmed and
// lowercased, sorted: their id, email, joined identities, and every alias the
// index holds for them. These are the identifiers a purge matches on.
func (ix *Index) ForgetIDs(p *model.Person) []string {
	return slices.Sorted(maps.Keys(ix.forgetIDs(p, ix.aliasGroups())))
}

// ForgetNames returns every full name the person's own stored records give them,
// sorted, with the name the index shows. Two sources can spell one person two
// ways, and the index shows only one of the spellings.
func (ix *Index) ForgetNames(p *model.Person) []string {
	return slices.Sorted(maps.Keys(ix.forgetNames(p, ix.forgetIDs(p, ix.aliasGroups()))))
}

// forgetNames is ForgetNames for the person known by ids.
func (ix *Index) forgetNames(p *model.Person, ids map[string]bool) map[string]bool {
	names := make(map[string]bool)
	add := func(name string) {
		if name = strings.TrimSpace(name); text.HoldsName(name, name) {
			names[name] = true
		}
	}
	add(p.Name)
	for _, recs := range ix.sources {
		for _, rec := range recs {
			if recordIsPerson(rec, func(s string) bool { return ids[s] }) {
				add(rec.Name)
			}
		}
	}
	return names
}

// nameKeys returns the NameKey of every full name of the person known by ids.
func (ix *Index) nameKeys(p *model.Person, ids map[string]bool) map[string]bool {
	keys := make(map[string]bool)
	for name := range ix.forgetNames(p, ids) {
		keys[NameKey(name)] = true
	}
	return keys
}

// NameKey returns the key a full name is matched under where a source gives a
// person by name alone, such as a manager column. Its prefix keeps it apart from
// every identifier, so a name never claims an account. A name of one word has no
// key, since it can be anybody's.
func NameKey(name string) string {
	if !text.HoldsName(name, name) {
		return ""
	}
	return "name:" + strings.Join(strings.Fields(text.FoldName(name)), " ")
}

// managerNamer returns a function reporting whether a manager column that holds
// a name names a person has claims. A name somebody else in sources also goes by
// is not claimed, since the column may mean them.
func managerNamer(
	sources iter.Seq[[]connector.Record], has func(string) bool,
) func(manager string) bool {
	held := make(map[string]bool)
	for recs := range sources {
		for _, rec := range recs {
			if rec.Kind == connector.KindPerson && !recordIsPerson(rec, has) {
				held[NameKey(rec.Name)] = true
			}
		}
	}
	return func(manager string) bool {
		key := NameKey(manager)
		return key != "" && !held[key] && has(key)
	}
}

// ExcludeRecords drops every person record has claims and strips claimed
// identifiers from the rest, as a purge strips them, before the records reach
// an index. has is asked about identifiers, and about full names as NameKey
// gives them. It returns the kept records and what it removed. The records passed
// in are not modified. A nil has keeps every record as it is.
func ExcludeRecords(recs []connector.Record, has func(string) bool) ([]connector.Record, ForgetResult) {
	if has == nil {
		return recs, ForgetResult{}
	}
	var res ForgetResult
	named := managerNamer(slices.Values([][]connector.Record{recs}), has)
	kept := make([]connector.Record, 0, len(recs))
	for _, rec := range recs {
		if recordIsPerson(rec, has) {
			res.Records++
			continue
		}
		res.Mentions += stripMentions(&rec, has, named)
		kept = append(kept, rec)
	}
	return kept, res
}

// forgetSet purges the identifiers in ids from the index: every stored record
// has claims as a person, every mention has claims in another record, the
// alias table, the embedding vectors, and the join ledger, then rebuilds.
func (ix *Index) forgetSet(ids map[string]bool, has func(string) bool) ForgetResult {
	var res ForgetResult
	named := managerNamer(maps.Values(ix.sources), has)
	for name, recs := range ix.sources {
		kept := make([]connector.Record, 0, len(recs))
		for _, rec := range recs {
			if recordIsPerson(rec, has) {
				res.Records++
				continue
			}
			if n := stripMentions(&rec, has, named); n > 0 {
				res.Mentions += n
			}
			kept = append(kept, rec)
		}
		ix.sources[name] = kept
		ix.sourceCounts[name] = len(kept)
	}
	// The alias table would otherwise keep the one fact being erased: that
	// these identifiers were one person.
	gone := make(map[model.ID]bool, len(ids))
	for id := range ids {
		gone[model.ID(id)] = true
	}
	ix.identityResolver().Forget(gone)
	ix.rebuild()
	// rebuild resets the graph, the postings, and the reason text, but the
	// embedding vectors and the join ledger live outside all three and are
	// persisted by name. On an install built with --embed, a purged person's
	// address stayed in index.json as a vector key, and their join sat beside
	// it naming the alias, the canonical id, and the evidence. The command
	// promises no trace of them, so it has to mean the file too.
	for id := range ix.personVecs {
		if ids[strings.ToLower(string(id))] {
			delete(ix.personVecs, id)
		}
	}
	ix.joins = pruneJoins(ix.joins, ix)
	return res
}

// forgetIDs collects every identifier the person is known by, lowercased: the
// id, the email in both forms, each joined identity, and every alias groups
// holds under the canonical form of any of those. An alias the graph never
// merged in, such as one an alias file named, would otherwise outlive a purge
// in the alias table and keep the person's other address on disk.
func (ix *Index) forgetIDs(p *model.Person, groups map[model.ID][]model.ID) map[string]bool {
	ids := make(map[string]bool)
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" {
			ids[s] = true
		}
	}
	add(string(p.ID))
	add(p.Email)
	add(util.NormalizeEmail(p.Email))
	for _, id := range p.Identities {
		add(string(id))
	}
	r := ix.identityResolver()
	for _, id := range slices.Collect(maps.Keys(ids)) {
		c := r.Canonical(model.ID(id))
		add(string(c))
		for _, alias := range groups[c] {
			add(string(alias))
		}
	}
	return ids
}

// aliasGroups returns every alias the resolver holds, grouped under its
// canonical identifier.
func (ix *Index) aliasGroups() map[model.ID][]model.ID {
	groups := make(map[model.ID][]model.ID)
	for alias, c := range ix.identityResolver().Pairs() {
		groups[c] = append(groups[c], alias)
	}
	return groups
}

// recordIsPerson reports whether a stored record belongs to a person has
// claims, by its id, its email, or an alternate id.
func recordIsPerson(rec connector.Record, has func(string) bool) bool {
	if rec.Kind != connector.KindPerson {
		return false
	}
	if has(strings.ToLower(strings.TrimSpace(rec.PersonID))) || has(util.NormalizeEmail(rec.Email)) {
		return true
	}
	for _, alt := range rec.AltIDs {
		if has(strings.ToLower(strings.TrimSpace(alt))) || has(identityKey(alt)) {
			return true
		}
	}
	return false
}

// stripMentions removes references to a person has claims from a record that
// is not theirs, a manager given by a name named claims included, and reports how
// many were removed. A tie list it edits is copied first, so a caller's records
// are never changed underneath it.
func stripMentions(rec *connector.Record, has, named func(string) bool) int {
	removed := 0
	if len(rec.Members) > 0 {
		kept := make([]string, 0, len(rec.Members))
		for _, m := range rec.Members {
			// Membership references fold the same way buildChannel keys them, so
			// a member listed with a plus tag is still recognized as the person
			// being purged rather than surviving as a leftover mention.
			if has(normalizeRef(m)) {
				removed++
				continue
			}
			kept = append(kept, m)
		}
		rec.Members = kept
	}
	if rec.Manager != "" && (has(strings.ToLower(strings.TrimSpace(rec.Manager))) ||
		has(util.NormalizeEmail(rec.Manager)) || named(rec.Manager)) {
		rec.Manager = ""
		removed++
	}
	// A tie between two subjects remembers who the only person to cross between
	// them was, and that identifier is not a membership list anyone thought to
	// sweep. It survived a purge, was re-derived into the graph, and the risk
	// view went on naming the forgotten person as the sole witness. Clearing it
	// keeps the tie and its witness count, which are facts about the subjects,
	// and drops the name, which is a fact about a person who was erased.
	copied := false
	for i := range rec.Links {
		if rec.Links[i].Sole == "" || !has(normalizeRef(rec.Links[i].Sole)) {
			continue
		}
		if !copied {
			rec.Links = slices.Clone(rec.Links)
			copied = true
		}
		rec.Links[i].Sole = ""
		removed++
	}
	return removed
}
