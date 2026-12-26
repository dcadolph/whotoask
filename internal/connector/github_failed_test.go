package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/github"
	"github.com/dcadolph/whotoask/internal/httputil"
)

// failingRepos answers each repository's lookup with the status given for its
// name, or not at all for zero, and everything under a repository with no
// status as an empty one.
func failingRepos(t *testing.T, status map[string]int) *github.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/o/"), "/")[0]
		code, failing := status[name]
		switch {
		case failing && code == 0:
			panic(http.ErrAbortHandler)
		case code == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(code)
		case failing:
			w.WriteHeader(code)
		case strings.Contains(r.URL.Path, "/contents/"):
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/repos/o/"+name:
			fmt.Fprintf(w, `{"name":%q,"full_name":"o/%s"}`, name, name)
		default:
			io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(srv.Close)
	return github.New("t", github.WithBaseURL(srv.URL))
}

// TestGitHubNothingReadFails verifies a run that read no repository fails with
// the failure that says most about why, first read or refresh, and that one
// that read any of them does not.
func TestGitHubNothingReadFails(t *testing.T) {
	t.Parallel()
	statusIs := func(code int) func(error) bool {
		return func(err error) bool {
			var status *httputil.StatusError
			return errors.As(err, &status) && status.Code == code
		}
	}
	tests := []struct {
		Status      map[string]int
		Repos       []string
		Want        func(error) bool
		WantSkipped []string
	}{{ // Test 0: A rejected token.
		Repos: []string{"o/a", "o/b"}, Status: map[string]int{"a": 401, "b": 401},
		Want: statusIs(401), WantSkipped: []string{"o/a", "o/b"},
	}, { // Test 1: No access to the one repository.
		Repos: []string{"o/a"}, Status: map[string]int{"a": 403}, Want: statusIs(403), WantSkipped: []string{"o/a"},
	}, { // Test 2: No repository by that name.
		Repos: []string{"o/a"}, Status: map[string]int{"a": 404}, Want: statusIs(404), WantSkipped: []string{"o/a"},
	}, { // Test 3: An outage says more than one missing repository.
		Repos: []string{"o/a", "o/b"}, Status: map[string]int{"a": 404, "b": 502},
		Want: statusIs(502), WantSkipped: []string{"o/a", "o/b"},
	}, { // Test 4: Rate limiting.
		Repos: []string{"o/a"}, Status: map[string]int{"a": 429}, WantSkipped: []string{"o/a"},
		Want: func(err error) bool { return errors.Is(err, httputil.ErrRateLimited) },
	}, { // Test 5: No answer.
		Repos: []string{"o/a"}, Status: map[string]int{"a": 0}, WantSkipped: []string{"o/a"},
		Want: func(err error) bool {
			var conn *httputil.ConnError
			return errors.As(err, &conn)
		},
	}, { // Test 6: No value is owner/name.
		Repos: []string{"platform"}, WantSkipped: []string{"platform"},
		Want: func(err error) bool { return errors.Is(err, ErrRepoName) },
	}, { // Test 7: One of two was read.
		Repos: []string{"o/a", "o/b"}, Status: map[string]int{"a": 401},
		Want: func(err error) bool { return err == nil }, WantSkipped: []string{"o/a"},
	}, { // Test 8: Nothing new in the one repository.
		Repos: []string{"o/b"}, Want: func(err error) bool { return err == nil },
	}}
	for testNum, test := range tests {
		for _, resume := range []map[string]Position{nil, {
			"o/a": {Cursor: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)},
			"o/b": {Cursor: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)},
		}} {
			t.Run(fmt.Sprintf("test %d resumed %v", testNum, resume != nil), func(t *testing.T) {
				t.Parallel()
				g := NewGitHubWithClient(failingRepos(t, test.Status), GitHubOptions{Repos: test.Repos, Resume: resume})
				if _, err := g.Fetch(context.Background()); !test.Want(err) {
					t.Errorf("Fetch err = %v", err)
				}
				if diff := cmp.Diff(test.WantSkipped, g.Skipped(), cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("skipped (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// TestGitHubSlowRepoIsSkipped verifies a repository whose request timed out is
// skipped by name, since the run's own end is the only deadline that is quiet.
func TestGitHubSlowRepoIsSkipped(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	g := NewGitHubWithClient(github.New("t", github.WithBaseURL(srv.URL),
		github.WithHTTPClient(&http.Client{Timeout: 20 * time.Millisecond})), GitHubOptions{Repos: []string{"o/slow"}})
	_, err := g.Fetch(context.Background())
	var conn *httputil.ConnError
	if !errors.As(err, &conn) || !conn.Unreachable() {
		t.Errorf("Fetch err = %v, want a host that did not answer", err)
	}
	if diff := cmp.Diff([]string{"o/slow"}, g.Skipped()); diff != "" {
		t.Errorf("skipped (-want +got):\n%s", diff)
	}
}
