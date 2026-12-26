package resolve

import (
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
)

// concentrationCut is the share of expertise the bus factor must cover: the
// fewest people who together hold this much of a topic.
const concentrationCut = 0.8

// RiskExpert is one person in a subject's record as the arithmetic reads it. It
// carries no share: how a record is split among people is worked out inside
// Risk and leaves it only as the subject's own numbers.
type RiskExpert struct {
	// ID is the person's canonical identifier.
	ID string `json:"id"`
	// Name is the person's display name.
	Name string `json:"name"`
	// Quiet marks an expert who has stopped working on the topic. A subject
	// resting on one person is a risk; a subject resting on one person who has
	// already moved on is a different and sharper one, and the two look
	// identical without this.
	Quiet bool `json:"quiet,omitempty"`
	// Deactivated marks a person whose account is deactivated. They are also
	// Quiet, but a closed account is a different fact from a pause in work and
	// is said as itself.
	Deactivated bool `json:"deactivated,omitempty"`
	// Declared marks an expert whose whole weight on the subject was assigned
	// by a source of record, such as a CODEOWNERS line or an org chart's topics
	// column, with no recorded work on the subject behind it. Their weight still
	// counts towards concentration, because the organization did name them, but
	// they are never the lead and ownership finds no work by them.
	Declared bool `json:"declared,omitempty"`
}

// RiskPerson is one person a subject's record names, as a view lists them. It
// holds who they are and two facts about the record, and no share, weight,
// count, or rank.
type RiskPerson struct {
	// ID is the person's canonical identifier.
	ID string `json:"id"`
	// Name is the person's display name.
	Name string `json:"name"`
	// Quiet marks a person whose work on the subject is on record and none of
	// it recent.
	Quiet bool `json:"quiet,omitempty"`
	// Deactivated marks a person whose account is closed.
	Deactivated bool `json:"deactivated,omitempty"`
}

// TopicRisk is the knowledge-concentration risk for one topic: how few people
// hold most of the expertise, so a single departure is visible before it hurts.
type TopicRisk struct {
	// Topic is the area of expertise.
	Topic string `json:"topic"`
	// Level is critical, elevated, or ok.
	Level string `json:"level"`
	// Concentration is the top expert's share of the topic, 0 to 1.
	Concentration float64 `json:"concentration"`
	// BusFactor is how few people together hold most of the topic.
	BusFactor int `json:"busFactor"`
	// Weight is how much work the topic rests on, which is what separates a
	// subject the organization depends on from one that came up twice. Every
	// subject held by a single person is equally concentrated, so without this
	// the report leads with whichever of them happens to sort first by name.
	Weight float64 `json:"weight"`
	// Lead is the person the subject rests on, and LeadID their identifier.
	// It is deliberately not Experts[0]: share measures concentration, and by
	// share the few people who touch a whole code base out-hold the owner of
	// nearly every subject at once. Measured on kubernetes, reading Experts[0]
	// as the owner named the same five people for half of all subjects; the
	// breadth-discounted lead cut that in half and doubled agreement with the
	// project's own OWNERS files. Empty when nobody has done work on the
	// subject beyond being assigned it.
	Lead string `json:"lead,omitempty"`
	// LeadID is the lead's canonical identifier.
	LeadID string `json:"leadId,omitempty"`
	// People are the people with work on record for the subject, in name
	// order. The list is whole or it is empty: when more than expertsShown
	// people are named for the subject in all, it is empty and Active and
	// Closed say how many, so no cut ever chooses who is shown.
	People []RiskPerson `json:"people"`
	// Declared are the people a source of record names for the subject with
	// no work on record behind the naming, in name order. They stand apart
	// from People with no word on the work, and follow the same
	// whole-or-empty rule.
	Declared []RiskPerson `json:"declared,omitempty"`
	// Experts are the people the arithmetic reads: at most expertsShown of
	// them, the largest holders first. SoleHolder, LeadQuiet, and the
	// departure view read it. Its order and its cut are by share, so it is
	// never serialized and no view prints it. People and Declared are what a
	// view shows.
	Experts []RiskExpert `json:"-"`
	// Includes are the other names this same body of knowledge goes by, folded
	// in so one subject is not reported as several risks.
	Includes []string `json:"includes,omitempty"`
	// Active is how many people on record for the subject still have an open
	// account, counted before Experts is cut short, so a subject with many
	// people on record is never mistaken for one with few.
	Active int `json:"active"`
	// Closed is how many people on record for the subject have a closed
	// account, counted before Experts is cut short.
	Closed int `json:"closed,omitempty"`
	// LeadOnRecord is the lead as the arithmetic reads them, kept before Experts
	// is cut. The lead is not always among the largest holders, and reading them
	// off the shortened list lost that they had stopped.
	LeadOnRecord RiskExpert `json:"-"`
	// Cover holds the active people on record, by name, when there are two or
	// fewer of them. It is kept whole before Experts is cut, because an active
	// person with a small share could otherwise fall off a list led by people
	// who have left. Coverage by area reads it and nothing else serializes it.
	Cover []RiskExpert `json:"-"`
}

// LeadQuiet reports whether the person the subject rests on has stopped working
// on it.
//
// It reads the lead rather than the widest-ranging expert. A share ranks who has
// touched a subject, and counting a passer-by's silence as the subject's
// silence reports a different finding from the one the table beside it shows.
func (t TopicRisk) LeadQuiet() bool {
	e, ok := t.leadEntry()
	return ok && e.Quiet
}

// LeadDeactivated reports whether the person the subject rests on has a
// closed account.
func (t TopicRisk) LeadDeactivated() bool {
	e, ok := t.leadEntry()
	return ok && e.Deactivated
}

// leadEntry returns what the record says of the lead, and false when the
// subject has no lead or nothing about them was kept.
func (t TopicRisk) leadEntry() (RiskExpert, bool) {
	if t.LeadID == "" {
		return RiskExpert{}, false
	}
	if t.LeadOnRecord.ID == t.LeadID {
		return t.LeadOnRecord, true
	}
	for _, e := range t.Experts {
		if e.ID == t.LeadID {
			return e, true
		}
	}
	return RiskExpert{}, false
}

// expertsShown is how many experts a finding keeps, largest share first.
const expertsShown = 5

// SoleHolder returns the one person still active on record for the subject,
// and false when more than one is or the shortened list cannot tell.
//
// It reads who is on record, not who leads. A subject named only by a source
// of record has no lead, and a subject whose lead is gone may have one person
// left, and in both the person on record is the one the subject rests on.
// Someone whose account is closed takes nothing with them when the remaining
// person leaves, so they are not counted as cover. When everyone on record is
// deactivated, a lone person still holds the subject alone.
func (t TopicRisk) SoleHolder() (RiskExpert, bool) {
	if len(t.Experts) == 1 {
		return t.Experts[0], true
	}
	// The active people are counted and kept before the list is cut short.
	if t.Active == 1 && len(t.Cover) == 1 {
		return t.Cover[0], true
	}
	// A full list may have been cut short, and the people cut could be active.
	if len(t.Experts) >= expertsShown {
		return RiskExpert{}, false
	}
	var holder RiskExpert
	active := 0
	for _, e := range t.Experts {
		if !e.Deactivated {
			holder = e
			active++
		}
	}
	return holder, active == 1
}

// Risk scores knowledge concentration for every topic across the graph: it is
// deterministic arithmetic over per-person topic affinity, no model required.
// Results are risk-first; limit caps them, and a limit of zero or less returns
// all of them. The list is empty, never nil, when nothing is scored.
func Risk(ix *index.Index, limit int) []TopicRisk {
	// Fragments of one compound subject are folded together first, so a body of
	// knowledge is weighed once rather than once per name it goes by.
	groups := topicGroups(ix)
	byTopic := make(map[string]map[model.ID]float64)
	aliases := make(map[string]map[string]bool)
	worked := make(map[string]map[model.ID]bool)
	// People and their subjects are walked in sorted order, and the shares are
	// summed in sorted order below, because float addition is not associative
	// and Go randomizes map iteration per process. Accumulated as the map
	// happened to yield them, two runs over one unchanged repository produced
	// findings.json files differing in the last bit of about a thousand values.
	// Nothing visible moved, but a share feeds a sort comparison, so a tie
	// could break differently between runs, and an assessment a client cannot
	// reproduce byte for byte is not the thing this product claims to be.
	for _, id := range slices.Sorted(maps.Keys(ix.Graph.People)) {
		// Knowledge sits in heads. A team of record holds a subject on paper,
		// and counting it as an expert would split a share that belongs to
		// the people in it.
		if id.IsTeam() {
			continue
		}
		p := ix.Graph.People[id]
		for _, tid := range slices.Sorted(maps.Keys(p.Topics)) {
			w := p.Topics[tid]
			if w <= 0 {
				continue
			}
			// Knowledge risk is only meaningful for a subject the organization
			// actually has. A word mined once out of a title is not one, and
			// reporting it as critical would bury the topics that matter.
			if !ix.Graph.Topics[tid].Salient() {
				continue
			}
			key := groups[string(tid)]
			if key == "" {
				key = string(tid)
			}
			m := byTopic[key]
			if m == nil {
				m = make(map[model.ID]float64)
				byTopic[key] = m
				aliases[key] = make(map[string]bool)
			}
			m[id] += w
			// Work is weight a source of record did not assign, the same rule
			// leads and ownership read, so a share resting on a CODEOWNERS
			// line alone is said to be declared rather than shown as work.
			if w-p.Stated[tid] > 0 {
				if worked[key] == nil {
					worked[key] = make(map[model.ID]bool)
				}
				worked[key][id] = true
			}
			if string(tid) != key {
				aliases[key][string(tid)] = true
			}
		}
	}
	lead := leads(ix)
	out := []TopicRisk{}
	for topic, people := range byTopic {
		// Every name the subject goes by, so work under any of them counts.
		names := []model.ID{model.ID(topic)}
		for alias := range aliases[topic] {
			names = append(names, model.ID(alias))
		}
		var total float64
		ranked := make([]weighed, 0, len(people))
		for _, id := range slices.Sorted(maps.Keys(people)) {
			w := people[id]
			total += w
			ranked = append(ranked, weighed{
				RiskExpert: RiskExpert{
					ID: string(id), Name: personName(ix, id),
					Quiet:       hasMovedOn(ix, id, names...),
					Deactivated: isDeactivated(ix, id),
					Declared:    !worked[topic][id],
				},
				share: w,
			})
		}
		if total <= 0 {
			continue
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].share != ranked[j].share {
				return ranked[i].share > ranked[j].share
			}
			return ranked[i].Name < ranked[j].Name
		})
		var cum float64
		bus := 0
		for i := range ranked {
			// mapsum: ranked and total belong to this topic's iteration alone.
			ranked[i].share /= total
			if cum < concentrationCut {
				cum += ranked[i].share
				bus++
			}
		}
		level := "ok"
		switch {
		case len(ranked) == 1 || bus <= 1:
			level = "critical"
		case bus == 2:
			level = "elevated"
		}
		concentrated := level
		experts := make([]RiskExpert, len(ranked))
		for i, r := range ranked {
			experts[i] = r.RiskExpert
		}
		active, cover := activeOnRecord(experts)
		listedPeople, declared := listed(experts)
		leadName, leadID := "", ""
		var leading RiskExpert
		if who := lead[model.ID(topic)]; who != "" {
			leadName, leadID = personName(ix, who), string(who)
			if i := slices.IndexFunc(experts, func(e RiskExpert) bool { return e.ID == leadID }); i >= 0 {
				leading = experts[i]
			}
		}
		if len(experts) > expertsShown {
			experts = experts[:expertsShown]
		}
		includes := slices.Sorted(maps.Keys(aliases[topic]))
		out = append(out, TopicRisk{
			Topic: topic, Level: concentrated, Concentration: ranked[0].share, BusFactor: bus,
			Weight: total, Experts: experts, Includes: includes,
			Lead: leadName, LeadID: leadID, People: listedPeople, Declared: declared,
			Active: active, Closed: len(people) - active, Cover: cover, LeadOnRecord: leading,
		})
	}
	demoteSlightSubjects(out)
	sort.Slice(out, func(i, j int) bool {
		if li, lj := levelRank(out[i].Level), levelRank(out[j].Level); li != lj {
			return li < lj
		}
		// Among equally concentrated subjects, the one resting on the most work
		// is the one worth reading first: a single person holding years of a
		// subject is a different finding from a single person holding a file
		// they touched once.
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		if out[i].Concentration != out[j].Concentration {
			return out[i].Concentration > out[j].Concentration
		}
		return out[i].Topic < out[j].Topic
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// weighed is one person's weight in a subject while it is scored. The share
// never leaves Risk.
type weighed struct {
	RiskExpert
	// share is the person's weight, then their fraction of the subject's total.
	share float64
}

// listed splits everyone named for a subject into the people with work on
// record and the people only a source of record names, each in name order. It
// returns two empty lists when more than expertsShown people are named,
// because a shortened list would have to choose who to show.
func listed(named []RiskExpert) (people, declared []RiskPerson) {
	people = []RiskPerson{}
	if len(named) > expertsShown {
		return people, nil
	}
	for _, e := range named {
		if e.Declared {
			declared = append(declared, RiskPerson{ID: e.ID, Name: e.Name, Deactivated: e.Deactivated})
			continue
		}
		people = append(people, RiskPerson{ID: e.ID, Name: e.Name, Quiet: e.Quiet, Deactivated: e.Deactivated})
	}
	byName := func(a, b RiskPerson) int {
		if c := byLowerName(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	}
	slices.SortFunc(people, byName)
	slices.SortFunc(declared, byName)
	return people, declared
}

// coverMax is the most active people on record a subject can have and still
// keep them in TopicRisk.Cover. Coverage by area names people under the
// headings nobody, one, and two, and only counts the subjects above that.
const coverMax = 2

// activeOnRecord counts the people on record whose account is open, and
// returns them by name when there are coverMax or fewer.
func activeOnRecord(experts []RiskExpert) (int, []RiskExpert) {
	var cover []RiskExpert
	active := 0
	for _, e := range experts {
		if e.Deactivated {
			continue
		}
		active++
		if active <= coverMax {
			cover = append(cover, e)
		}
	}
	if active > coverMax {
		return active, nil
	}
	sort.Slice(cover, func(i, j int) bool {
		if cover[i].Name != cover[j].Name {
			return cover[i].Name < cover[j].Name
		}
		return cover[i].ID < cover[j].ID
	})
	return active, cover
}

// DepartureImpact is what the record shows resting on one person: the topics
// where they are the only active person on record, and the topics they lead
// where somebody active remains.
type DepartureImpact struct {
	// Person is the canonical id the query resolved to, empty when unmatched
	// or when the query could mean more than one person.
	Person string `json:"person"`
	// Name is the person's display name.
	Name string `json:"name"`
	// Candidates are everyone an ambiguous query matched, by id order. Picking
	// one of them silently reports what leaves with somebody the asker may not
	// have meant, so the query is refused and the choice handed back.
	Candidates []RiskExpert `json:"candidates,omitempty"`
	// Sole are topics nobody else still active is on record for. See
	// TopicRisk.SoleHolder.
	Sole []string `json:"sole"`
	// Top are topics the person is the lead on record for, where somebody
	// else active is also on record.
	Top []string `json:"top"`
	// Regions are the joined bodies of work they lead: subjects changed
	// together where they lead every one. Losing one of these is not the same
	// as losing the subjects in it separately, because whoever takes it on has
	// to learn the whole of it.
	Regions []Region `json:"regions,omitempty"`
}

// demoteSlightSubjects downgrades a concentrated subject that rests on less
// work than the median subject the organization has. Concentration alone makes
// every one-file corner of a code base as critical as its core: measured on
// prometheus, all thirty-four critical findings together carried one percent
// of the work, and the report led with the sole author of a CSS accordion
// while promql and tsdb, healthy at a bus factor above twenty, sat below them.
//
// A finding is not deleted by this, only levelled honestly: the subject keeps
// its weight, its bus factor, and its place in the list. What changes is the
// word an acquirer reads first.
func demoteSlightSubjects(risks []TopicRisk) {
	if len(risks) < minRisksToDemote {
		return
	}
	weights := make([]float64, len(risks))
	for i, r := range risks {
		weights[i] = r.Weight
	}
	sort.Float64s(weights)
	floor := weights[len(weights)/2]
	for i := range risks {
		if risks[i].Weight >= floor {
			continue
		}
		switch risks[i].Level {
		case "critical":
			risks[i].Level = "elevated"
		case "elevated":
			risks[i].Level = "ok"
		}
	}
}

// minRisksToDemote is the fewest subjects a median is worth computing over. A
// handful of subjects has no meaningful middle, and a young organization whose
// every subject rests on one person deserves to hear that plainly.
const minRisksToDemote = 12

// Departure reports what leaves with the person matching query: the offboarding
// view of Risk. It resolves the query by canonical id, email, or full name,
// then by a name or id substring, and refuses a query that matches more than
// one person by listing them as Candidates.
func Departure(ix *index.Index, query string) DepartureImpact {
	return DepartureFrom(ix, Risk(ix, 0), Regions(ix, 0), query)
}

// DepartureFrom is Departure over findings and regions already computed. Both
// are walks of the whole graph, so a caller asking for many people at once,
// such as an assessment, scores them once and cuts every person's view from
// the same two rather than rebuilding them per person.
func DepartureFrom(
	ix *index.Index, findings []TopicRisk, regions []Region, query string,
) DepartureImpact {
	matches := findPeople(ix, query)
	if len(matches) > 1 {
		imp := DepartureImpact{}
		for _, id := range matches {
			imp.Candidates = append(imp.Candidates, RiskExpert{ID: string(id), Name: personName(ix, id)})
		}
		return imp
	}
	if len(matches) == 0 {
		return DepartureImpact{Sole: []string{}, Top: []string{}}
	}
	pid := matches[0]
	imp := DepartureImpact{Person: string(pid)}
	if p := ix.Graph.People[pid]; p != nil {
		imp.Name = p.Name
	}
	// Who leads a subject is not who has the most raw weight in it: the people
	// who touch everything out-weigh every owner at once, and reading departure
	// off that showed a maintainer losing one subject where they really lead
	// nine. See leads.
	//
	// Heaviest first, because prose only has room for the first few and every
	// surface that prints this truncates. Ordered by name instead, a maintainer
	// who solely holds fifty subjects was introduced as the sole holder of
	// at-daily, at-hourly, at-midnight and at-monthly, four scheduling words out
	// of an example directory, while the systems the company runs on sat in the
	// "and 47 more".
	//
	// Being the only active person on record is read off who is on record, not
	// off the lead: a subject only a source of record names has no lead, and
	// keying this on the lead told the only person on record for it that they
	// held nothing.
	var sole, top []TopicRisk
	for _, tr := range findings {
		if h, ok := tr.SoleHolder(); ok && model.ID(h.ID) == pid {
			sole = append(sole, tr)
			continue
		}
		if model.ID(tr.LeadID) == pid {
			top = append(top, tr)
		}
	}
	imp.Sole = topicsByWeight(sole)
	imp.Top = topicsByWeight(top)
	for _, region := range regions {
		if model.ID(region.LeadID) == pid {
			imp.Regions = append(imp.Regions, region)
		}
	}
	return imp
}

// topicsByWeight names the subjects heaviest first, ties broken alphabetically
// so a rebuild produces the same list.
func topicsByWeight(risks []TopicRisk) []string {
	sort.SliceStable(risks, func(i, j int) bool {
		if risks[i].Weight != risks[j].Weight {
			return risks[i].Weight > risks[j].Weight
		}
		return risks[i].Topic < risks[j].Topic
	})
	out := make([]string, 0, len(risks))
	for _, r := range risks {
		out = append(out, r.Topic)
	}
	return out
}

// hasMovedOn reports whether somebody holds a subject under any of its names
// but has stopped working on it under all of them, by the rule Person.QuietOn
// gives every view. A deactivated person has moved on from everything they hold.
func hasMovedOn(ix *index.Index, id model.ID, names ...model.ID) bool {
	p := ix.Graph.People[ix.CanonicalID(id)]
	if p == nil {
		return false
	}
	if p.Deactivated() {
		return slices.ContainsFunc(names, func(name model.ID) bool { return p.Topics[name] > 0 })
	}
	return p.QuietOn(names...)
}

// isDeactivated reports whether a person's account is deactivated.
func isDeactivated(ix *index.Index, id model.ID) bool {
	p := ix.Graph.People[ix.CanonicalID(id)]
	return p != nil && p.Deactivated()
}

// levelRank orders the risk levels for sorting, most severe first.
func levelRank(level string) int {
	switch level {
	case "critical":
		return 0
	case "elevated":
		return 1
	default:
		return 2
	}
}

// personName returns a person's display name, or their id when unnamed.
func personName(ix *index.Index, id model.ID) string {
	if p := ix.Graph.People[id]; p != nil && p.Name != "" {
		return p.Name
	}
	return string(id)
}

// findPeople resolves a query to every canonical person id it could mean, in
// id order: an exact id, email, or full name first, and only when none of
// those matches, everyone whose id, email, or name contains it, accents in the
// name ignored. More than one
// result means the query is ambiguous, which the caller must say rather than
// settle by picking.
func findPeople(ix *index.Index, query string) []model.ID {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	if _, ok := ix.Graph.People[model.ID(q)]; ok {
		return []model.ID{model.ID(q)}
	}
	var out []model.ID
	for _, p := range ix.FindPeople(q) {
		out = append(out, p.ID)
	}
	if len(out) > 0 {
		return out
	}
	folded := text.FoldName(q)
	for id, p := range ix.Graph.People {
		if strings.Contains(strings.ToLower(string(id)), q) ||
			strings.Contains(strings.ToLower(p.Email), q) ||
			strings.Contains(text.FoldName(p.Name), folded) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
