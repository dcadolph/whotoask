package resolve

import (
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/whotoask/internal/index"
)

// Heading names how many people with an open account are on record for a
// subject. It is a count of people, never a judgment of any one of them.
type Heading string

// The headings a subject in an area can sit under.
const (
	// HeadingNone is a subject nobody with an open account is on record for.
	HeadingNone Heading = "none"
	// HeadingOne is a subject one person with an open account is on record for.
	HeadingOne Heading = "one"
	// HeadingTwo is a subject two people with open accounts are on record for.
	HeadingTwo Heading = "two"
	// HeadingMore is a subject three or more people with open accounts are on
	// record for.
	HeadingMore Heading = "more"
)

// headingOrder is the order headings are read in, fewest people first.
var headingOrder = map[Heading]int{HeadingNone: 0, HeadingOne: 1, HeadingTwo: 2, HeadingMore: 3}

// HeadingOf returns the heading a scored subject sits under.
func HeadingOf(t TopicRisk) Heading {
	switch t.Active {
	case 0:
		return HeadingNone
	case 1:
		return HeadingOne
	case 2:
		return HeadingTwo
	default:
		return HeadingMore
	}
}

// AreaPerson is one active person on record for a subject in an area.
type AreaPerson struct {
	// ID is the person's canonical identifier.
	ID string `json:"id"`
	// Name is the person's display name.
	Name string `json:"name"`
}

// AreaSubject is one subject in an area and who is on record for it.
type AreaSubject struct {
	// Subject is the subject's name as the index holds it.
	Subject string `json:"subject"`
	// Heading is how many active people are on record for it.
	Heading Heading `json:"heading"`
	// Active are the active people on record, alphabetical. It is empty under
	// HeadingMore, where the subject is counted and not broken down.
	Active []AreaPerson `json:"active,omitempty"`
	// Closed is how many people on record for it have a closed account.
	Closed int `json:"closed,omitempty"`
}

// AreaCounts is how many subjects in an area sit under each heading. The four
// add up to the number of subjects in the area.
type AreaCounts struct {
	// None counts subjects with nobody active on record.
	None int `json:"none"`
	// One counts subjects with one active person on record.
	One int `json:"one"`
	// Two counts subjects with two active people on record.
	Two int `json:"two"`
	// More counts subjects with three or more active people on record.
	More int `json:"more"`
}

// Area is the coverage of one area: every scored subject in it, under the
// heading for how many active people are on record for it.
type Area struct {
	// Names are the subjects and folders the area was asked for, as given.
	Names []string `json:"names"`
	// Unmatched are the names that matched no scored subject.
	Unmatched []string `json:"unmatched,omitempty"`
	// Counts are how many subjects sit under each heading.
	Counts AreaCounts `json:"counts"`
	// Subjects are the area's subjects, fewest active people first, then by
	// name.
	Subjects []AreaSubject `json:"subjects"`
}

// AreaKey returns the subject name an area name matches. A folder path names
// the subject of its last folder: every file under payments/ states payments,
// so that subject already carries the work beneath it, and the folders above
// it say where the code lives rather than what it is about.
func AreaKey(name string) string {
	name = strings.Trim(strings.TrimSpace(name), "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		return ""
	}
	return index.CanonicalTopic(name)
}

// Coverage gathers the scored subjects an area names and files each under its
// heading. A subject matches a name by its own name or by any name folded into
// it. Every subject is listed once however many names match it.
func Coverage(all []TopicRisk, names []string) Area {
	area := Area{Names: names, Subjects: []AreaSubject{}}
	seen := make(map[string]bool)
	for _, name := range names {
		key := AreaKey(name)
		matched := false
		for _, t := range all {
			if key == "" || (t.Topic != key && !slices.Contains(t.Includes, key)) {
				continue
			}
			matched = true
			if seen[t.Topic] {
				continue
			}
			seen[t.Topic] = true
			area.Subjects = append(area.Subjects, areaSubject(t))
		}
		if !matched {
			area.Unmatched = append(area.Unmatched, name)
		}
	}
	sort.Slice(area.Subjects, func(i, j int) bool {
		a, b := area.Subjects[i], area.Subjects[j]
		if headingOrder[a.Heading] != headingOrder[b.Heading] {
			return headingOrder[a.Heading] < headingOrder[b.Heading]
		}
		return a.Subject < b.Subject
	})
	for _, s := range area.Subjects {
		switch s.Heading {
		case HeadingNone:
			area.Counts.None++
		case HeadingOne:
			area.Counts.One++
		case HeadingTwo:
			area.Counts.Two++
		case HeadingMore:
			area.Counts.More++
		}
	}
	return area
}

// areaSubject files one scored subject under its heading with its active
// people by name.
func areaSubject(t TopicRisk) AreaSubject {
	s := AreaSubject{Subject: t.Topic, Heading: HeadingOf(t), Closed: t.Closed}
	if s.Heading == HeadingMore {
		return s
	}
	for _, e := range t.Cover {
		s.Active = append(s.Active, AreaPerson{ID: e.ID, Name: e.Name})
	}
	return s
}
