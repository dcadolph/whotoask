package confluence

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// ErrStatus indicates an unexpected HTTP status.
var ErrStatus = errors.New("confluence: unexpected status")

// ErrRateLimited indicates the API rate limit was exhausted.
var ErrRateLimited = fmt.Errorf("confluence: %w", httputil.ErrRateLimited)

// ErrTruncated indicates a read hit its page cap while more pages remained, so
// the returned set is partial. The partial pages are returned alongside it.
var ErrTruncated = errors.New("confluence: read truncated")

// UnknownSpaceError reports a read scoped to space keys that name no space the
// account can see. Asking the site for no space at all would read every space.
type UnknownSpaceError struct {
	// Keys are the keys that named no space.
	Keys []string
}

// Error names the keys and what to check.
func (e *UnknownSpaceError) Error() string {
	return fmt.Sprintf("this account can see no space with the key %s. Check the space keys you named",
		strings.Join(e.Keys, ", "))
}
