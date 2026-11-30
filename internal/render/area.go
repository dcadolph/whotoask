package render

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/dcadolph/whotoask/internal/resolve"
)

// coverageLabels are the section titles for each heading, fewest people first.
var coverageLabels = map[resolve.Heading]string{
	resolve.HeadingNone: "Nobody active on record",
	resolve.HeadingOne:  "One active person on record",
	resolve.HeadingTwo:  "Two active people on record",
	resolve.HeadingMore: "Three or more active on record",
}

// noFolderRecord is the line an area prints over an index built before the
// index recorded which folders state each subject.
const noFolderRecord = "Subfolders are not in this index yet. " +
	"A refresh of the git source takes them in."

// RenderCoverage writes an area's subjects under the heading for how many
// active people are on record for each. It names people alphabetically and
// gives no shares, weights, or per-person counts, because the question it
// answers is about the area, not about anyone in it.
func RenderCoverage(w io.Writer, a resolve.Area, s Style) {
	names := strings.Join(EscapeControlsList(a.Names), ", ")
	for _, u := range a.Unmatched {
		line := fmt.Sprintf("No scored subject named %q.", EscapeControls(u))
		if key := resolve.AreaKey(u); key != "" && key != u {
			line = fmt.Sprintf("No scored subject named %q, read from %q.", EscapeControls(key), EscapeControls(u))
		}
		fmt.Fprintln(w, s.Dim(line))
	}
	if a.NoFolderRecord {
		fmt.Fprintln(w, s.Dim(noFolderRecord))
	}
	if len(a.Subjects) == 0 {
		fmt.Fprintln(w, s.Bold("Coverage  "+names+": no scored subject in this area."))
		return
	}
	c := a.Counts
	fmt.Fprintln(w, s.Bold(fmt.Sprintf(
		"Coverage  %s: %d subject%s. %d with nobody active on record, %d with one, %d with two, "+
			"%d with three or more.",
		names, len(a.Subjects), Plural(len(a.Subjects)), c.None, c.One, c.Two, c.More)))
	width := 0
	for _, sub := range a.Subjects {
		if sub.Heading != resolve.HeadingMore {
			width = max(width, utf8.RuneCountInString(EscapeControls(sub.Subject)))
		}
	}
	var more []string
	last := resolve.Heading("")
	for _, sub := range a.Subjects {
		subject := EscapeControls(sub.Subject)
		folder := EscapeControls(sub.Folder)
		if sub.Heading == resolve.HeadingMore {
			if folder != "" {
				subject += s.Dim(" (in " + folder + ")")
			}
			more = append(more, subject)
			continue
		}
		if sub.Heading != last {
			fmt.Fprintf(w, "\n%s\n", s.Bold(coverageLabels[sub.Heading]))
			last = sub.Heading
		}
		people := make([]string, 0, len(sub.Active))
		for _, p := range sub.Active {
			people = append(people, EscapeControls(p.Name))
		}
		line := strings.Join(people, ", ")
		if sub.Closed > 0 {
			closed := fmt.Sprintf("%d on record with a closed account", sub.Closed)
			if line == "" {
				line = s.Dim(closed)
			} else {
				line += s.Dim("  also " + closed)
			}
		}
		switch {
		case folder == "":
		case line == "":
			line = s.Dim("in " + folder)
		default:
			line += s.Dim("  in " + folder)
		}
		fmt.Fprintf(w, "  %s  %s\n", pad(subject, subject, width), line)
	}
	if len(more) > 0 {
		fmt.Fprintf(w, "\n%s\n  %s\n", s.Bold(coverageLabels[resolve.HeadingMore]), strings.Join(more, ", "))
	}
}
