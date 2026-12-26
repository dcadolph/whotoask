package engine

import (
	"fmt"
	"strings"
)

// Refusal is a read that was not saved, because saving it would have cost the
// index something it holds. Its text is plain sentences an app shows after the
// source's name. The command line prints other words, which name the source and
// the flags that settle it.
type Refusal struct {
	// text is what an app shows.
	text string
	// detail is what the command line prints.
	detail string
	// err is the sentinel the refusal matches.
	err error
}

// Error returns the sentences an app shows.
func (r *Refusal) Error() string { return r.text }

// Unwrap returns the sentinel.
func (r *Refusal) Unwrap() error { return r.err }

// startOver ends what an app shows when a source came back smaller. It has no
// flag to offer, so it names the one way there is to take the smaller read.
const startOver = "If it really is this small now, use Clear Index and index it again."

// refuseShrunk is the refusal of a read of source that returned got records
// where the index holds before.
func refuseShrunk(source string, got, before int) *Refusal {
	if got == 0 {
		return &Refusal{
			text: "found nothing this time, so the index keeps what it had. " +
				"Check that the place it reads and your access to it are still there. " + startOver,
			detail: fmt.Sprintf(
				"%s: %s returned nothing where the index holds %d records, so the existing index "+
					"was left alone. Check the messages above: the usual cause is a token that expired "+
					"or lost a scope, or an empty file. Pass --allow-shrink if the source really is empty now",
				ErrNoRecords, source, before),
			err: ErrNoRecords,
		}
	}
	return &Refusal{
		text: fmt.Sprintf("found much less than before (%d records, down from %d), so the index keeps "+
			"what it had. Check that everything it reads and your access to it are still there. ", got, before) +
			startOver,
		detail: fmt.Sprintf(
			"%s: %s returned %d records where it last returned %d, so the existing index "+
				"was left alone. Check the messages above for a rate limit or a token that "+
				"lost a scope. Pass --allow-shrink if the source really did get smaller",
			ErrShrunkSource, source, got, before),
		err: ErrShrunkSource,
	}
}

// refuseUnread is the refusal of a full read of source that could not read
// names, which the index holds something from.
func refuseUnread(source string, names []string) *Refusal {
	const most = 3
	list := strings.Join(names[:min(len(names), most)], ", ")
	if len(names) > most {
		list += fmt.Sprintf(" and %d more", len(names)-most)
	}
	return &Refusal{
		text: fmt.Sprintf("couldn't read %s, which the index holds from before, so nothing was changed. "+
			"Try again later, or take it out of what is read.", list),
		detail: fmt.Sprintf("%s: %s could not read %s, which the index holds from before, so the existing "+
			"index was left alone. Try again later, leave it out, or pass --allow-shrink to go on without it",
			ErrShrunkSource, source, list),
		err: ErrShrunkSource,
	}
}
