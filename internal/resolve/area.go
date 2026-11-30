package resolve

import (
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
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
	// Folder is the folder at or under an area name that the subject was
	// taken in through, empty when it matched an area name by its own name.
	Folder string `json:"folder,omitempty"`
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
	// NoFolderRecord is set when the index was built before it recorded which
	// folders state each subject, so folders match by their last name only
	// and the subjects of the folders beneath them are not taken in.
	NoFolderRecord bool `json:"noFolderRecord,omitempty"`
}

// AreaKey returns the subject name an area name matches by name. A folder path
// names the subject of its last folder: every file under payments/ states
// payments, and the folders above it say where the code lives rather than what
// it is about. The subjects the folders beneath it state come in through the
// folder record instead, in Coverage.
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

// areaPath returns an area name as a repository-relative folder path, lower
// case so a folder is matched however its name was typed.
func areaPath(name string) string {
	name = strings.TrimPrefix(strings.TrimSpace(name), "./")
	return strings.ToLower(strings.Trim(name, "/"))
}

// folderUnder returns the shallowest of folders that is path or sits beneath
// it, empty when none does or path is empty.
func folderUnder(folders []string, path string) string {
	if path == "" {
		return ""
	}
	best := ""
	for _, f := range folders {
		low := strings.ToLower(f)
		if low != path && !strings.HasPrefix(low, path+"/") {
			continue
		}
		if best == "" || model.FolderBefore(f, best) {
			best = f
		}
	}
	return best
}

// SubjectFolders returns the folders recorded for each scored subject, keyed
// by subject, taking in the folders of every name folded into it. It returns
// nil when the index holds a source that reads folders and none of them was
// recorded, which is an index built before folders were, so Coverage can say
// a refresh takes in subfolders.
func SubjectFolders(ix *index.Index, all []TopicRisk) map[string][]string {
	recorded := false
	for _, t := range ix.Graph.Topics {
		if len(t.Folders) > 0 {
			recorded = true
			break
		}
	}
	if !recorded {
		names := ix.SourceNames()
		if slices.Contains(names, "git") || slices.Contains(names, "codeowners") {
			return nil
		}
	}
	out := make(map[string][]string, len(all))
	for _, t := range all {
		var folders []string
		for _, name := range append([]string{t.Topic}, t.Includes...) {
			if topic := ix.Graph.Topics[model.ID(name)]; topic != nil {
				folders = model.MergeFolders(folders, topic.Folders...)
			}
		}
		if len(folders) > 0 {
			out[t.Topic] = folders
		}
	}
	return out
}

// Coverage gathers the scored subjects an area names and files each under its
// heading. A subject matches a name three ways: by its own name or any name
// folded into it, by the last folder of a folder path, and by any folder
// recorded for it that is the named folder or sits beneath it. The last way
// carries the folder it came in through, the shallowest when several match.
// folders holds each subject's recorded folders, as SubjectFolders returns
// them, and nil means the index has no folder record. Every subject is listed
// once however many names match it.
func Coverage(all []TopicRisk, folders map[string][]string, names []string) Area {
	area := Area{Names: names, Subjects: []AreaSubject{}, NoFolderRecord: folders == nil}
	at := make(map[string]int)
	for _, name := range names {
		key, path := AreaKey(name), areaPath(name)
		matched := false
		for _, t := range all {
			folder, ok := areaMatch(t, key, path, folders[t.Topic])
			if !ok {
				continue
			}
			matched = true
			i, seen := at[t.Topic]
			if !seen {
				at[t.Topic] = len(area.Subjects)
				s := areaSubject(t)
				s.Folder = folder
				area.Subjects = append(area.Subjects, s)
				continue
			}
			// A match by name outranks one through a folder, and a shallower
			// folder outranks a deeper one.
			prev := area.Subjects[i].Folder
			if prev != "" && (folder == "" || model.FolderBefore(folder, prev)) {
				area.Subjects[i].Folder = folder
			}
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

// areaMatch reports whether a scored subject is in the area one name names,
// and the folder it came in through when it matched by folder rather than by
// name.
func areaMatch(t TopicRisk, key, path string, folders []string) (string, bool) {
	if key != "" && (t.Topic == key || slices.Contains(t.Includes, key)) {
		return "", true
	}
	if f := folderUnder(folders, path); f != "" {
		return f, true
	}
	return "", false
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
