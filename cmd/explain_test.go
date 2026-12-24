package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// TestExplainSourceError verifies an auth or not-found status becomes a message
// that names the source and the fix, and no environment variable, while other
// errors pass through untouched. A bare status code next to an internal API path tells a
// paying customer nothing about what to do.
func TestExplainSourceError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       error
		WantAuth bool
		WantHas  []string
	}{{ // Test 0: 401 names the source and the fix.
		In:       fmt.Errorf("jira /rest/api/3/search: %w", &httputil.StatusError{Code: http.StatusUnauthorized}),
		WantAuth: true, WantHas: []string{"Jira rejected the token", "401", "connect Jira again"},
	}, { // Test 1: 403 is also an auth fix.
		In:       fmt.Errorf("wrap: %w", &httputil.StatusError{Code: http.StatusForbidden}),
		WantAuth: true, WantHas: []string{"Jira"},
	}, { // Test 2: 404 points at the URL and scope.
		In:       fmt.Errorf("wrap: %w", &httputil.StatusError{Code: http.StatusNotFound}),
		WantAuth: true, WantHas: []string{"404", "not found"},
	}, { // Test 3: A 500 is the source's own trouble, not the token's.
		In:       fmt.Errorf("wrap: %w", &httputil.StatusError{Code: http.StatusInternalServerError}),
		WantAuth: false, WantHas: []string{"Jira had a problem on its end (HTTP 500). Try again later."},
	}, { // Test 4: A 404 names the address that was asked.
		In:       fmt.Errorf("wrap: %w", &httputil.StatusError{Code: http.StatusNotFound, URL: "https://x.test/a"}),
		WantAuth: true, WantHas: []string{"404", "https://x.test/a"},
	}, { // Test 5: A web page names the address that was asked.
		In:       fmt.Errorf("wrap: %w", &httputil.WebPageError{URL: "https://x.test/browse/A-1"}),
		WantAuth: true, WantHas: []string{"Jira", "web page", "https://x.test/browse/A-1"},
	}, { // Test 6: A non-status error passes through unchanged.
		In: errors.New("dial tcp: connection refused"), WantAuth: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := explainSourceError("Jira", test.In)
			if errors.Is(got, ErrAuth) != test.WantAuth {
				t.Errorf("ErrAuth = %v, want %v (got %v)", errors.Is(got, ErrAuth), test.WantAuth, got)
			}
			for _, want := range test.WantHas {
				if !strings.Contains(got.Error(), want) {
					t.Errorf("message %q missing %q", got, want)
				}
			}
			if strings.Contains(got.Error(), "WHOTOASK_") {
				t.Errorf("message %q names an environment variable", got)
			}
			if !test.WantAuth && !errors.Is(got, test.In) {
				t.Errorf("non-auth error was rewritten: %v", got)
			}
		})
	}
}
