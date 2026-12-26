package connector

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dcadolph/whotoask/internal/github"
)

// githubAnswers serves the body given for each path. A repository that has no
// body of its own exists, a CODEOWNERS file is absent, and any other listing is
// empty.
func githubAnswers(t *testing.T, bodies map[string]string) *github.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		switch {
		case ok:
			io.WriteString(w, body)
		case strings.Contains(r.URL.Path, "/contents/"):
			w.WriteHeader(http.StatusNotFound)
		case strings.HasPrefix(r.URL.Path, "/repos/") && strings.Count(r.URL.Path, "/") == 3:
			io.WriteString(w, `{}`)
		default:
			io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(srv.Close)
	return github.New("t", github.WithBaseURL(srv.URL))
}

// TestGitHubLeavesOutAutomation verifies an account GitHub types as a bot is
// neither a person nor part of a merged change, whatever its login looks like
// and whichever role it held, while the people beside it are kept.
func TestGitHubLeavesOutAutomation(t *testing.T) {
	t.Parallel()
	const (
		agent = `{"login":"Copilot","type":"Bot"}`
		ada   = `{"login":"ada","type":"User"}`
	)
	g := NewGitHubWithClient(githubAnswers(t, map[string]string{
		"/repos/acme/api/pulls": `[{"number":1,"title":"Fix ledger rounding","user":` + agent + `,"assignees":[` +
			agent + `,` + ada + `],"requested_reviewers":[` + agent + `],"labels":[{"name":"ledger"}],` +
			`"updated_at":"2026-12-01T00:00:00Z","merged_at":"2026-12-01T00:00:00Z"},` +
			`{"number":2,"title":"Bump x","user":{"login":"dependabot[bot]","type":"Bot"},"labels":[{"name":"deps"}],` +
			`"updated_at":"2026-12-01T00:00:00Z","merged_at":"2026-12-01T00:00:00Z"}]`,
		"/repos/acme/api/pulls/1/reviews":   `[{"user":` + agent + `},{"user":{"login":"bea","type":"User"}}]`,
		"/repos/acme/api/issues/1/comments": `[{"user":` + agent + `}]`,
		"/repos/acme/api/issues": `[{"number":3,"title":"Ledger drift","user":` + agent + `,"labels":[{"name":"ledger"}],` +
			`"updated_at":"2026-12-01T00:00:00Z"}]`,
	}), GitHubOptions{Repos: []string{"acme/api"}, Episodes: true})
	recs, err := g.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var people []string
	for _, r := range recs {
		if r.Kind == KindPerson {
			people = append(people, r.PersonID)
		}
	}
	if got := strings.Join(people, " "); got != "github:ada github:bea" {
		t.Errorf("people = %s, want ada and bea alone", got)
	}
	eps := g.Episodes()
	if len(eps) != 1 {
		t.Fatalf("episodes = %+v, want the one change a person took part in", eps)
	}
	if len(eps[0].Participants) != 2 || eps[0].Participants[0] != "github:ada" ||
		eps[0].Participants[1] != "github:bea" || eps[0].Asked != "" {
		t.Errorf("participants = %v, asked = %q, want ada and bea, asked by nobody",
			eps[0].Participants, eps[0].Asked)
	}
}

// TestGitHubRepoNamedTwiceCountsOnce verifies a repository named on its own and
// found again through its organization is read once.
func TestGitHubRepoNamedTwiceCountsOnce(t *testing.T) {
	t.Parallel()
	client := githubAnswers(t, map[string]string{
		"/orgs/acme/repos": `[{"name":"api","full_name":"acme/api"}]`,
		"/repos/acme/api/issues": `[{"number":1,"title":"x","user":{"login":"ada"},"labels":[{"name":"ledger"}],` +
			`"updated_at":"2026-12-01T00:00:00Z"}]`,
		"/repos/Acme/API/issues": `[{"number":1,"title":"x","user":{"login":"ada"},"labels":[{"name":"ledger"}],` +
			`"updated_at":"2026-12-01T00:00:00Z"}]`,
	})
	g := NewGitHubWithClient(client, GitHubOptions{Org: "acme", Repos: []string{"Acme/API"}})
	recs, err := g.Fetch(context.Background())
	if err != nil || len(recs) == 0 {
		t.Fatalf("Fetch = %v, %v, want ada", recs, err)
	}
	if got := countTokens(recs[0], "ledger"); got != 1 {
		t.Errorf("ledger counted %d times, want 1 for the one issue", got)
	}
}

// TestGitHubLargeOrgIsRead verifies an organization with more repositories than
// one listing walks is read as far as it was listed, with a line saying so, and
// that a cap on repositories stops the listing instead of walking all of it.
func TestGitHubLargeOrgIsRead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantLog   string
		Max       int
		WantPages int32
		WantRepos int
	}{{ // Test 0: No cap reads what the listing gave.
		WantPages: 2, WantRepos: 200, WantLog: "acme repository list truncated, indexing 200",
	}, { // Test 1: A cap inside the first page asks for one page.
		Max: 5, WantPages: 1, WantRepos: 5, WantLog: "stopping at 5 org repos (cap)",
	}, { // Test 2: A cap of one whole page still says more were left.
		Max: 100, WantPages: 2, WantRepos: 100, WantLog: "stopping at 100 org repos (cap)",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var pages atomic.Int32
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/orgs/acme/repos":
					page := int(pages.Add(1)) - 1
					repos := make([]string, 100)
					for i := range repos {
						repos[i] = fmt.Sprintf(`{"full_name":"acme/r%d"}`, page*100+i)
					}
					w.Header().Set("Link", `<`+srv.URL+`/orgs/acme/repos?page=next>; rel="next"`)
					io.WriteString(w, "["+strings.Join(repos, ",")+"]")
				case strings.Count(r.URL.Path, "/") == 3:
					io.WriteString(w, `{}`)
				case strings.Contains(r.URL.Path, "/contents/"):
					w.WriteHeader(http.StatusNotFound)
				default:
					io.WriteString(w, `[]`)
				}
			}))
			t.Cleanup(srv.Close)
			var log bytes.Buffer
			g := NewGitHubWithClient(github.New("t", github.WithBaseURL(srv.URL), github.WithMaxPages(2)),
				GitHubOptions{Org: "acme", MaxRepos: test.Max, Log: &log})
			if _, err := g.Fetch(context.Background()); err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if got := len(g.Positions()); got != test.WantRepos {
				t.Errorf("read %d repositories, want %d", got, test.WantRepos)
			}
			if got := pages.Load(); got != test.WantPages {
				t.Errorf("asked for %d pages, want %d", got, test.WantPages)
			}
			if !strings.Contains(log.String(), test.WantLog) {
				t.Errorf("log does not hold %q:\n%s", test.WantLog, log.String())
			}
		})
	}
}

// TestGitHubUnlistedContributorsKeepTheRest verifies a repository whose
// contributors GitHub does not list, because it has no commits or too many
// people, still gives its issues. A spent quota still skips it.
func TestGitHubUnlistedContributorsKeepTheRest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Remaining string
		Status    int
		WantRead  bool
	}{{ // Test 0: No commits.
		Status: http.StatusNoContent, Remaining: "4999", WantRead: true,
	}, { // Test 1: Too many contributors.
		Status: http.StatusForbidden, Remaining: "4999", WantRead: true,
	}, { // Test 2: A spent quota.
		Status: http.StatusForbidden, Remaining: "0",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/contributors"):
					w.Header().Set("X-RateLimit-Remaining", test.Remaining)
					w.WriteHeader(test.Status)
				case strings.HasSuffix(r.URL.Path, "/issues"):
					io.WriteString(w, `[{"number":1,"title":"Ledger drift","user":{"login":"ada"},`+
						`"labels":[{"name":"ledger"}],"updated_at":"2026-12-01T00:00:00Z"}]`)
				case strings.Contains(r.URL.Path, "/contents/"):
					w.WriteHeader(http.StatusNotFound)
				case strings.HasSuffix(r.URL.Path, "/planning"):
					io.WriteString(w, `{}`)
				default:
					io.WriteString(w, `[]`)
				}
			}))
			t.Cleanup(srv.Close)
			g := NewGitHubWithClient(github.New("t", github.WithBaseURL(srv.URL)),
				GitHubOptions{Repos: []string{"acme/planning"}})
			recs, err := g.Fetch(context.Background())
			if read := err == nil && len(recs) > 0; read != test.WantRead {
				t.Errorf("Fetch = %v, %v, skipped %v, want read %v", recs, err, g.Skipped(), test.WantRead)
			}
		})
	}
}
