package connector

import (
	"errors"
	"net/http"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// ErrNoRepoPaths indicates no repository paths were given to the git connector.
var ErrNoRepoPaths = errors.New("git: no repository paths")

// ErrNoReadableRepo indicates every repository path given to the git connector was skipped.
var ErrNoReadableRepo = errors.New("git: none of the repository paths could be read")

// ErrNoHeader indicates the CSV had no header row.
var ErrNoHeader = errors.New("org csv: missing header row")

// ErrNoColumns indicates required columns were absent from the header.
var ErrNoColumns = errors.New("org csv: required columns missing")

// ErrNoRows indicates a table held rows and none of them named a person.
var ErrNoRows = errors.New("no row names a person")

// ErrNoCodeOwners indicates no CODEOWNERS file was found.
var ErrNoCodeOwners = errors.New("codeowners: no CODEOWNERS file found")

// ErrTopicTimes indicates stored subject dates could not be decoded.
var ErrTopicTimes = errors.New("topic times: decode")

// ErrNoRepos indicates no repositories were given to the GitHub connector.
var ErrNoRepos = errors.New("github: no repositories (use repos or an org)")

// ErrRepoName indicates a repository was not named as owner/name.
var ErrRepoName = errors.New("github: a repository is named as owner/name")

// tellingFailure returns the failure that says most about why a source read
// nothing: the first that is not about one unit alone, such as a rejected token
// or a host out of reach, else the first. Units that did not fail hold nil.
func tellingFailure(failures []error) error {
	var first error
	for _, err := range failures {
		if err == nil {
			continue
		}
		if !oneUnit(err) {
			return err
		}
		if first == nil {
			first = err
		}
	}
	return first
}

// oneUnit reports a failure about one repository, channel, or team and not about
// the whole source: a name it does not know, or one the credential cannot read.
func oneUnit(err error) bool {
	return errors.Is(err, ErrRepoName) || noAccess(err)
}

// noAccess reports a repository, channel, or team the credential cannot read, as
// opposed to a rejected credential or a passing failure.
func noAccess(err error) bool {
	var status *httputil.StatusError
	return errors.As(err, &status) &&
		(status.Code == http.StatusForbidden || status.Code == http.StatusNotFound)
}
