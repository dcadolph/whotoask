package pagerduty

import (
	"errors"
	"fmt"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// ErrStatus indicates an unexpected HTTP status.
var ErrStatus = errors.New("pagerduty: unexpected status")

// ErrRateLimited indicates the API rate limit was exhausted.
var ErrRateLimited = fmt.Errorf("pagerduty: %w", httputil.ErrRateLimited)
