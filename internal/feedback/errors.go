package feedback

import "errors"

// ErrBadEntry reports a vote missing its query, target, or a known vote value.
var ErrBadEntry = errors.New("feedback: entry needs a query, one target, and a helpful or not-helpful vote")

// ErrPersonComment reports a note on a vote that names a person. A note beside a
// name is a note on that person, so only a channel vote takes one.
var ErrPersonComment = errors.New("feedback: a vote on a person takes no comment")
