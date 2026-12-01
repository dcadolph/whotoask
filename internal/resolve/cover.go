package resolve

import (
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// SubjectCover is one subject that rests mainly on one person, with everyone
// else the record also shows on it. It describes the subject, not the people:
// the others are listed by name, carry no score or order of preference, and
// none of them is designated to take anything over.
type SubjectCover struct {
	// Subject is the subject, under the name the risk findings use.
	Subject string `json:"subject"`
	// RestsOn is the display name of the person the subject rests mainly on.
	RestsOn string `json:"restsOn"`
	// RestsOnID is that person's canonical identifier.
	RestsOnID string `json:"restsOnId"`
	// AlsoOnRecord are the other people on record for the subject, sorted by
	// name. Empty when the record shows nobody else on it at all.
	AlsoOnRecord []CoverPerson `json:"alsoOnRecord"`
}

// CoverPerson is one person also on record for a subject.
type CoverPerson struct {
	// ID is the person's canonical identifier.
	ID string `json:"id"`
	// Name is the person's display name.
	Name string `json:"name"`
	// Deactivated marks a person whose every known account is deactivated.
	Deactivated bool `json:"deactivated,omitempty"`
}

// AlsoOnRecord lists, for each critical finding, the subject and the other
// people on record for it. A critical finding is a subject resting mainly on
// one person; the rest of its record is where a second person could already
// be, and the list says only who is there, never who should be. Findings come
// in the order given.
func AlsoOnRecord(ix *index.Index, findings []TopicRisk) []SubjectCover {
	holders := subjectHolders(ix, topicGroups(ix))
	out := make([]SubjectCover, 0, len(findings))
	for _, f := range findings {
		if f.Level != "critical" || len(f.Experts) == 0 {
			continue
		}
		restsOn, restsOnID := f.Lead, f.LeadID
		if restsOnID == "" {
			restsOn, restsOnID = f.Experts[0].Name, f.Experts[0].ID
		}
		out = append(out, coverOf(ix, holders[f.Topic], f.Topic, restsOn, restsOnID))
	}
	return out
}

// AlsoOnRecordFor is the person form of AlsoOnRecord. It lists, for each subject
// in the order given, everyone on record for it other than the person with id,
// sorted by name. The subjects are ones the person leads, so the person is who
// each rests on whatever its level, and nothing about the others picks who is
// listed: everyone else on record is.
func AlsoOnRecordFor(ix *index.Index, id string, subjects []string) []SubjectCover {
	holders := subjectHolders(ix, topicGroups(ix))
	name := personName(ix, model.ID(id))
	out := make([]SubjectCover, 0, len(subjects))
	for _, subject := range subjects {
		out = append(out, coverOf(ix, holders[subject], subject, name, id))
	}
	return out
}

// HeldSubject is one subject a person is on record for without leading it, with
// everyone else the record shows on it. Nothing in it rests on the person, so it
// names nobody the subject rests on.
type HeldSubject struct {
	// Subject is the subject, under the name the risk findings use.
	Subject string `json:"subject"`
	// AlsoOnRecord are the other people on record for the subject, sorted by
	// name. Empty when the record shows nobody else on it at all.
	AlsoOnRecord []CoverPerson `json:"alsoOnRecord"`
}

// HeldFor lists each subject the person with id is on record for and skip does
// not name, in name order, with everyone else on record for it sorted by name.
// skip holds the subjects already said elsewhere, such as the ones the person
// is alone on or leads, so no subject is said twice.
func HeldFor(ix *index.Index, id string, skip []string) []HeldSubject {
	canon := ix.CanonicalID(model.ID(id))
	name := personName(ix, canon)
	out := []HeldSubject{}
	for subject, onRecord := range subjectHolders(ix, topicGroups(ix)) {
		if !onRecord[canon] || slices.Contains(skip, subject) {
			continue
		}
		cover := coverOf(ix, onRecord, subject, name, string(canon))
		out = append(out, HeldSubject{Subject: subject, AlsoOnRecord: cover.AlsoOnRecord})
	}
	slices.SortFunc(out, func(a, b HeldSubject) int {
		return byLowerName(a.Subject, b.Subject)
	})
	return out
}

// OnRecordPeople returns everyone on record for at least one subject the
// organization has. A team of record is not a person and is never in it.
func OnRecordPeople(ix *index.Index) map[model.ID]bool {
	out := make(map[model.ID]bool)
	for _, onRecord := range subjectHolders(ix, topicGroups(ix)) {
		maps.Copy(out, onRecord)
	}
	return out
}

// ReportsOf lists everyone whose manager on record is the person with id, by
// name. A team of record reports to nobody and is left out, and so is the
// person themself.
func ReportsOf(ix *index.Index, id string) []CoverPerson {
	canon := ix.CanonicalID(model.ID(id))
	out := []CoverPerson{}
	if canon == "" {
		return out
	}
	for pid, p := range ix.Graph.People {
		if pid.IsTeam() || pid == canon || p.ManagerID != canon {
			continue
		}
		out = append(out, CoverPerson{ID: string(pid), Name: personName(ix, pid), Deactivated: p.Deactivated()})
	}
	slices.SortFunc(out, func(a, b CoverPerson) int {
		if c := byLowerName(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// byLowerName orders two names the way a list of names is shown: ignoring case,
// then exactly.
func byLowerName(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// coverOf builds the cover for subject from the people on record for it,
// leaving out the person it rests on and sorting the rest by name.
func coverOf(
	ix *index.Index, onRecord map[model.ID]bool, subject, restsOn, restsOnID string,
) SubjectCover {
	cover := SubjectCover{
		Subject: subject, RestsOn: restsOn, RestsOnID: restsOnID,
		AlsoOnRecord: []CoverPerson{},
	}
	for _, id := range slices.Sorted(maps.Keys(onRecord)) {
		if string(id) == restsOnID {
			continue
		}
		cover.AlsoOnRecord = append(cover.AlsoOnRecord, CoverPerson{
			ID: string(id), Name: personName(ix, id), Deactivated: isDeactivated(ix, id),
		})
	}
	sort.SliceStable(cover.AlsoOnRecord, func(i, j int) bool {
		return strings.ToLower(cover.AlsoOnRecord[i].Name) < strings.ToLower(cover.AlsoOnRecord[j].Name)
	})
	return cover
}
