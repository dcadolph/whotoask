// Package graph reads an organization's people, reporting lines, and Microsoft
// Teams channels from Microsoft Graph, the live directory behind Entra ID. The
// org chart part is the source that stays current without re-exporting a CSV.
package graph

import (
	"errors"

	"github.com/dcadolph/whotoask/internal/httputil"
)

var (
	// ErrStatus marks a non-200 response from Graph.
	ErrStatus = errors.New("unexpected status")
	// ErrRateLimited marks a request throttled past the retry budget.
	ErrRateLimited = httputil.ErrRateLimited
	// ErrPagination marks a users listing whose cursor chain could not be
	// followed to its end: a nextLink that left the Graph host, where the
	// bearer token must not go, or more pages than any real directory
	// produces. The read fails outright rather than passing a partial
	// directory off as the organization.
	ErrPagination = errors.New("pagination broken")
	// ErrSignIn marks a refused sign-in, token exchange, or refresh.
	ErrSignIn = errors.New("sign-in refused")
	// ErrNotFound marks a user the directory does not list.
	ErrNotFound = errors.New("not found")
)
