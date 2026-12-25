package connector

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
