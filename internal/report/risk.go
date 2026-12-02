// Package report renders whotoask findings as a self-contained HTML document.
// The point of the format is that it travels: a manager can forward the file
// to somebody who has never installed whotoask, and it still explains itself.
package report

import (
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/resolve"
)

//go:embed risk.html
var files embed.FS

// Brief is a knowledge-risk report: the finding, plus everything a reader
// needs to judge it without whotoask in front of them.
type Brief struct {
	// Generated is when the report was written.
	Generated time.Time
	// People is how many people the index holds.
	People int
	// Scored is how many subjects were scored, which is not the same as how
	// many are listed: the table may show only the worst of them.
	Scored int
	// Sources names the connectors the index was built from, which is what
	// tells a reader how much of the company the finding actually saw.
	Sources []string
	// Risks are the subjects listed, most concentrated first.
	Risks []resolve.TopicRisk
	// Totals counts every scored subject, not only the listed ones, so the
	// headline figures do not shrink when the table is capped.
	Totals Counts
	// Spans are the connections between subjects that only one person has ever
	// made. Both subjects have their own experts; the link between them does
	// not, and counting experts per subject cannot see it.
	Spans []resolve.Span
	// Regions are the connected bodies of work that rest on one person:
	// subjects changed together where the same person leads every one. They are
	// the largest findings in the report, because whoever picks one up has to
	// learn the whole of it rather than a subject at a time.
	Regions []resolve.Region
	// Merged is how many records the identity rules folded into somebody
	// already in the index.
	Merged int
	// Split are the display names left on more than one record because nothing
	// but a shared name connected them. Each reads as cover the organization
	// does not have, so the brief puts them above the findings they weaken.
	Split []resolve.SplitName
	// Aliases are the joins the rules declined to make alone, written in the
	// format the --aliases flag reads, so the caveat arrives with its fix.
	Aliases []resolve.AliasSuggestion
	// Systems are the directories the work rests on, ordered by how few people
	// cover them rather than by size. Empty when no repository was read.
	Systems []resolve.Place
	// Checks are the paste-ready git commands that count the same history the
	// systems above were counted from, one per system.
	Checks []resolve.CheckCommand
	// Ramp is what moving into an unfamiliar area has cost in this history. It
	// renders only when Measured reports enough arrivals to say anything.
	Ramp resolve.Ramp
}

// ListedSystems cuts the places down to the n a brief lists and brings each
// one's check command with it. checks must be the commands built from places,
// one per place and in the same order, which is how PlaceChecks builds them.
//
// Fewest holders first rather than largest first, because ranking places by
// size sorts the least concentrated work to the top and buries every finding
// under it. The checks take the same cut and the same order: a brief listing
// fifteen systems and forty commands, ordered differently, asks the reader to
// match them up and invites the conclusion that the two disagree.
func ListedSystems(
	places []resolve.Place, checks []resolve.CheckCommand, n int,
) ([]resolve.Place, []resolve.CheckCommand) {
	// Directories are the place tally's keys, so each appears once and its
	// index is the check that was built for it. Pairing on the index rather
	// than on the directory text is what keeps a multi-repository read right,
	// where the check names the directory inside the clone and the place names
	// it with the repository prefix.
	at := make(map[string]int, len(places))
	for i, pl := range places {
		at[pl.Dir] = i
	}
	listed := resolve.MostFragile(places, n)
	paired := make([]resolve.CheckCommand, 0, len(listed))
	for _, pl := range listed {
		if i, ok := at[pl.Dir]; ok && i < len(checks) {
			paired = append(paired, checks[i])
		}
	}
	return listed, paired
}

// CheckNotes is the distinct reading instructions across the checks, in the
// order they first appear.
//
// Every check against one clone carries the same sentence, and repeating it
// under each of forty commands buries it. It cannot be dropped: raw git output
// lists one person's several addresses as separate lines, and a reader who does
// not know that reads the counts as contradicting the finding.
func CheckNotes(checks []resolve.CheckCommand) []string {
	seen := make(map[string]bool, len(checks))
	var out []string
	for _, c := range checks {
		if c.Reads == "" || seen[c.Reads] {
			continue
		}
		seen[c.Reads] = true
		out = append(out, c.Reads)
	}
	return out
}

// HoldersByName returns the people a system's work rests on in name order, then id order, so a
// view that lists them shows no ranking.
func HoldersByName(holders []resolve.PlaceHolder) []resolve.PlaceHolder {
	out := slices.Clone(holders)
	slices.SortStableFunc(out, func(a, b resolve.PlaceHolder) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.ID, b.ID))
	})
	return out
}

// Counts summarizes a brief for its headline figures.
type Counts struct {
	// Critical is how many topics scored critical.
	Critical int
	// Elevated is how many topics scored elevated.
	Elevated int
	// SinglePoint is how many topics have one active person on record and
	// nobody else.
	SinglePoint int
	// MovedOn is how many subjects rest on somebody who has stopped working on
	// them. It is the sharpest count in the report: the expert it would send
	// you to has already gone.
	MovedOn int
}

// Count tallies the headline figures over every scored subject. It is taken
// before any cap on the table, so capping what is listed never quietly shrinks
// the numbers the report leads with.
func Count(risks []resolve.TopicRisk) Counts {
	var c Counts
	for _, r := range risks {
		switch r.Level {
		case "critical":
			c.Critical++
		case "elevated":
			c.Elevated++
		}
		if _, ok := r.SoleHolder(); ok {
			c.SinglePoint++
		}
		if r.LeadQuiet() {
			c.MovedOn++
		}
	}
	return c
}

// funcs are the small formatting helpers the template needs. Everything else
// is done in Go, so the template stays a document rather than a program.
var funcs = template.FuncMap{
	"pct": func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
	"join": func(parts []string) string {
		out := ""
		for i, p := range parts {
			if i > 0 {
				out += ", "
			}
			out += p
		}
		return out
	},
	"date": func(t time.Time) string { return t.Format("2 January 2006, 15:04 MST") },
	"plural": func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	},
	"sub":     func(a, b int) int { return a - b },
	"add":     func(a, b int) int { return a + b },
	"notes":   CheckNotes,
	"holders": HoldersByName,
}

// WriteRisk renders the brief as one self-contained HTML file. Nothing is
// fetched at open time, so the report reads the same offline, from an email
// attachment, or years later.
func WriteRisk(w io.Writer, b Brief) error {
	tmpl, err := template.New("risk.html").Funcs(funcs).ParseFS(files, "risk.html")
	if err != nil {
		return fmt.Errorf("report: parse template: %w", err)
	}
	if err := tmpl.Execute(w, b); err != nil {
		return fmt.Errorf("report: render: %w", err)
	}
	return nil
}
