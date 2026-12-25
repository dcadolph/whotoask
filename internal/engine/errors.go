package engine

import "errors"

// ErrBadArgs indicates a missing or invalid argument, such as an unknown mode
// or provider. The command line reports it as its own invalid-arguments error.
var ErrBadArgs = errors.New("invalid arguments")

// ErrUnknownSource indicates an unsupported --source value.
var ErrUnknownSource = errors.New("unknown source")

// ErrAuth indicates a source rejected the credentials or could not find what
// was named. It is distinct so the message can name the token to fix rather
// than surfacing a bare status code.
var ErrAuth = errors.New("source rejected the request")

// ErrShrunkSource indicates a source returned far less than it did last time,
// which is what a rate limit or a lost scope looks like from here.
var ErrShrunkSource = errors.New("source returned much less than before")

// ErrNoRecords indicates a run read nothing from any source. It stops a
// replacing index from writing an empty result over a good one, which is what
// an expired token would otherwise do silently.
var ErrNoRecords = errors.New("nothing was read from any source")

// ErrCleared indicates the index a run began from was gone when the run came to
// save, as when a person wiped it meanwhile. Nothing is saved, so a wipe stays
// a wipe.
var ErrCleared = errors.New("the index was cleared during this read, so nothing was saved")

// ErrBusy indicates a run that kept finding the source's records changed by
// another run before it could save its own.
var ErrBusy = errors.New("another run is reading the same source: try again once it ends")

// ErrSample indicates a write that would mix real sources into sample data.
var ErrSample = errors.New("the index holds sample data: wipe it before indexing your own sources")

// ErrRealIndex indicates a sample load that would replace an index of real data.
var ErrRealIndex = errors.New("the index holds your own data: wipe it before loading the sample company")

// ErrCanceled indicates a run the person stopped, which is not a failure.
var ErrCanceled = errors.New("canceled")

// ErrNothingRecorded indicates a refresh with no recorded index run to replay.
var ErrNothingRecorded = errors.New("nothing to refresh: index a source at least once first")

// ErrScopeOverlap indicates a full read that covers only part of what an
// earlier run read together. Replacing the earlier run's records would lose
// the rest, and keeping them would count the shared part twice.
var ErrScopeOverlap = errors.New("the run covers only part of an earlier run")

// ErrSelfTied indicates a hand pick of the user's own record when a source's
// sign-in already names someone in the index.
var ErrSelfTied = errors.New("a sign-in already says which record is yours")

// ErrSelfPicked indicates a second hand pick of the user's own record. Only a
// reset of the data directory takes the first one back.
var ErrSelfPicked = errors.New("your record was already picked: reset to pick again")

// ErrNoIdentity indicates no record in the index is tied to the user, so a call that answers
// only for the user's own record has no one to answer for.
var ErrNoIdentity = errors.New("no record is tied to you")

// ErrNamesPerson indicates a pin, saved ask, or page item that names a person.
var ErrNamesPerson = errors.New("pins, saved asks, and pages hold subjects and channels, never a person")

// ErrSavedLimit indicates a pin, ask, page, group, or page item past its limit.
var ErrSavedLimit = errors.New("full")

// ErrUnknownPage indicates a page id this data directory does not hold.
var ErrUnknownPage = errors.New("no page with that link on this Mac")

// ErrPageName indicates a page name that is blank, too long, or taken.
var ErrPageName = errors.New("a page needs its own name of 1 to 80 characters")

// ErrGroupName indicates a group name that is blank or too long.
var ErrGroupName = errors.New("a group needs a name of 1 to 40 characters")

// ErrAskText indicates a question that is blank or too long to keep.
var ErrAskText = errors.New("a saved ask needs a question of 1 to 300 characters")

// ErrCredFromEnv indicates a renewed credential that was not saved because the
// environment supplies it. A value set in the environment is never written back.
var ErrCredFromEnv = errors.New("the credential comes from the environment")
