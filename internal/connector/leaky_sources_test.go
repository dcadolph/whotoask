package connector_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/confluence"
	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/github"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/invindex"
	"github.com/dcadolph/whotoask/internal/jira"
	"github.com/dcadolph/whotoask/internal/pagerduty"
	"github.com/dcadolph/whotoask/internal/slack"
)

// leakyText is a sentence somebody pasted credentials into. The word ledger
// has to survive it.
const leakyText = `ledger creds AKIAIOSFODNN7EXAMPLE DB_PASSWORD=correcthorsebattery {"api_key": "zebracrossing77"} ` +
	"and ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 for the ledger"

// leakyWords are the pieces of leakyText's credentials as they look once text
// is split into lowercase, stemmed words, cut short of any ending.
var leakyWords = []string{"akiaiosfodnn7", "correcthorsebatter", "zebracrossing77", "abcdefghijklmnopqrstuvwxyz0123"}

// TestSourcesStoreNoSecrets reads every source over text with credentials
// pasted into every field that is prose and checks nothing stored holds one,
// while the words around them are still found.
func TestSourcesStoreNoSecrets(t *testing.T) {
	t.Parallel()
	recent := time.Now().Add(-48 * time.Hour).UTC()
	stamp := recent.Format(time.RFC3339)
	serve := func(srv *httptest.Server) string {
		t.Cleanup(srv.Close)
		return srv.URL
	}
	file := func(name, content string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		return path
	}
	table := func(rows ...[]string) string {
		var b strings.Builder
		w := csv.NewWriter(&b)
		if err := w.WriteAll(rows); err != nil {
			t.Fatalf("csv: %v", err)
		}
		return b.String()
	}

	sources := map[string]func() connector.Source{
		"jira": func() connector.Source {
			site := &fakeapi.Jira{Issues: []fakeapi.JiraIssue{{
				Key: "OPS-1", Summary: leakyText, Description: leakyText, AssigneeEmail: "ann@corp.com",
				ReporterEmail: "ben@corp.com", Labels: []string{"AKIAIOSFODNN7EXAMPLE"},
				ProjectKey: "OPS", ProjectName: "Ops", Updated: recent.Format("2006-01-02T15:04:05.000-0700"),
				ResolutionDate: recent.Format("2006-01-02T15:04:05.000-0700"),
				StatusName:     "Done", StatusCategory: "done",
			}}}
			return connector.NewJiraWithClient(jira.New(serve(site.Server()), "a@corp.com", "t"),
				connector.JiraOptions{Projects: []string{"OPS"}, Episodes: true})
		},
		"github": func() connector.Source {
			api := &fakeapi.GitHub{Repos: []fakeapi.GitHubRepo{{
				Owner: "acme", Name: "pay", Contributors: map[string]int{"ann": 3},
				Pulls: []fakeapi.GitHubPull{{
					Number: 1, Title: leakyText, Body: leakyText, AuthorLogin: "ann",
					ReviewedBy: []string{"ben"}, UpdatedAt: stamp, MergedAt: stamp,
				}},
			}}}
			return connector.NewGitHubWithClient(github.New("t", github.WithBaseURL(serve(api.Server()))),
				connector.GitHubOptions{Repos: []string{"acme/pay"}, Episodes: true})
		},
		"confluence": func() connector.Source {
			site := &fakeapi.Confluence{Pages: []fakeapi.ConfluencePage{{
				Title: leakyText, SpaceKey: "OPS", SpaceName: "Ops", CreatedByEmail: "ann@corp.com",
				CreatedAt: stamp, EditedByEmail: "ann@corp.com", EditedAt: stamp,
				Body: "<p>" + leakyText + "</p>",
			}}}
			return connector.NewConfluenceWithClient(
				confluence.New(serve(site.Server()), "a@corp.com", "t"), connector.ConfluenceOptions{})
		},
		"slack": func() connector.Source {
			site := &fakeapi.Slack{
				URL: "https://acme.slack.com/", Team: "acme",
				Users: []fakeapi.SlackUser{
					{ID: "U1", Name: "ann", RealName: "Ann", Email: "ann@corp.com"},
					{ID: "U2", Name: "ben", RealName: "Ben", Email: "ben@corp.com", Title: leakyText},
				},
				Channels: []fakeapi.SlackChannel{{
					ID: "C1", Name: "ops", Topic: leakyText, Purpose: leakyText, IsMember: true,
					Messages: []fakeapi.SlackMessage{{
						User: "U1", Text: leakyText, TS: slackStamp(recent),
						Replies: []fakeapi.SlackMessage{{User: "U2", Text: leakyText, TS: slackStamp(recent.Add(time.Minute))}},
					}},
				}},
			}
			return connector.NewSlackWithClient(slack.New("xoxb", slack.WithBaseURL(serve(site.Server()))),
				connector.SlackOptions{Episodes: true, Archive: true})
		},
		"teams": func() connector.Source {
			site := &fakeapi.Graph{
				Users: []fakeapi.GraphUser{
					{ID: "u1", DisplayName: "Ann", Mail: "ann@corp.com", UserPrincipalName: "ann@corp.com"},
					{ID: "u2", DisplayName: "Ben", Mail: "ben@corp.com", UserPrincipalName: "ben@corp.com"},
				},
				Teams: []fakeapi.GraphTeam{{ID: "t1", DisplayName: "Ops", Channels: []fakeapi.GraphChannel{{
					ID: "c1", DisplayName: "ops", Description: leakyText,
					Messages: []fakeapi.GraphMessage{{
						ID: "1", Created: recent, FromUserID: "u1", Subject: leakyText, HTML: "<p>" + leakyText + "</p>",
						Replies: []fakeapi.GraphMessage{{
							ID: "2", Created: recent.Add(time.Minute), FromUserID: "u2", HTML: leakyText,
						}},
					}},
				}}}},
			}
			url := serve(site.Server())
			token := graph.TokenSourceFunc(func(context.Context) (string, error) {
				return site.IssueToken(graph.Scopes), nil
			})
			return connector.NewTeams(graph.NewWithTokens(token, graph.WithBaseURL(url)),
				connector.TeamsOptions{Episodes: true, Archive: true})
		},
		"pagerduty": func() connector.Source {
			return connector.NewPagerDutyWithClient(
				pagerduty.New("t", pagerduty.WithBaseURL(serve(leakyPagerDuty(stamp)))),
				connector.PagerDutyOptions{Episodes: true})
		},
		"git": func() connector.Source {
			return connector.NewGitHistory(connector.GitOptions{Paths: []string{leakyRepo(t)}})
		},
		"matters": func() connector.Source {
			return connector.NewMatters(file("matters.csv", table(
				[]string{"Timekeeper", "Email", "Matter", "Practice Area", "Narrative"},
				[]string{"Ann Lee", "ann@corp.com", leakyText, leakyText, leakyText})))
		},
		"org-csv": func() connector.Source {
			return connector.NewOrgCSV(file("people.csv", table(
				[]string{"Name", "Email", "Title", "Topics"},
				[]string{"Ann Lee", "ann@corp.com", leakyText, "ledger;" + leakyText})))
		},
		"json": func() connector.Source {
			raw, err := json.Marshal([]map[string]any{{
				"name": "Ann Lee", "email": "ann@corp.com", "title": leakyText, "text": leakyText,
				"topics": []string{leakyText, "ledger"},
			}})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			return connector.NewJSON(strings.NewReader(string(raw)), "json")
		},
	}
	for name, open := range sources {
		t.Run(name, func(t *testing.T) {
			src := open()
			recs, err := src.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			ix := index.New()
			ix.Build(recs)
			store := episode.New()
			if es, ok := src.(connector.EpisodeSource); ok {
				for _, ep := range es.Episodes() {
					store.Add(ep)
				}
			}
			dir := t.TempDir()
			if err := ix.Save(filepath.Join(dir, "index.json")); err != nil {
				t.Fatalf("Save: %v", err)
			}
			if err := store.Save(filepath.Join(dir, "episodes.json")); err != nil {
				t.Fatalf("Save episodes: %v", err)
			}
			stored := everythingStored(t, dir)
			for _, word := range leakyWords {
				if at := strings.Index(stored, word); at >= 0 {
					t.Errorf("stored %q: ...%s...", word, stored[max(0, at-60):min(len(stored), at+60)])
				}
			}
			if strings.Contains(stored, "redacted-") || strings.Contains(stored, "-redacted") {
				t.Error("the mark left in place of a credential became part of a topic")
			}
			if len(ix.Search("ledger", 5)) == 0 {
				t.Error("nobody is found for the ledger, so the words went with the credentials")
			}
		})
	}
}

// slackStamp returns at as Slack writes a time.
func slackStamp(at time.Time) string { return strconv.FormatInt(at.Unix(), 10) + ".000100" }

// leakyPagerDuty serves one service with somebody on call for it and one
// resolved incident, credentials in every description.
func leakyPagerDuty(stamp string) *httptest.Server {
	user := map[string]any{"id": "P1", "name": "Ann Lee", "summary": "Ann Lee", "email": "ann@corp.com"}
	policy := map[string]any{"id": "E1"}
	mux := http.NewServeMux()
	answer := func(path string, v map[string]any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	answer("/users", map[string]any{"users": []any{user}})
	answer("/services", map[string]any{"services": []any{map[string]any{
		"id": "S1", "name": leakyText, "description": leakyText, "escalation_policy": policy,
	}}})
	answer("/oncalls", map[string]any{"oncalls": []any{map[string]any{"user": user, "escalation_policy": policy}}})
	answer("/incidents/I1/notes", map[string]any{"notes": []any{map[string]any{"content": leakyText}}})
	answer("/incidents", map[string]any{"incidents": []any{map[string]any{
		"id": "I1", "incident_number": 1, "title": leakyText, "description": leakyText, "status": "resolved",
		"created_at": stamp, "resolved_at": stamp, "service": map[string]any{"id": "S1", "summary": leakyText},
		"assignments": []any{map[string]any{"assignee": user}}, "last_status_change_by": user,
	}}})
	return httptest.NewServer(mux)
}

// leakyRepo returns a repository with one commit whose subject holds
// credentials.
func leakyRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "-b", "main"}, {"add", "."}, {"commit", "--quiet", "-m", leakyText},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=ann@corp.com",
			"GIT_COMMITTER_NAME=Ann", "GIT_COMMITTER_EMAIL=ann@corp.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// everythingStored returns what the files in dir hold, in lowercase: their
// JSON as written, and the search terms, which are packed inside it.
func everythingStored(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		out = append(out, string(raw))
		var packed struct {
			// Postings and ChannelPostings are the packed search terms.
			Postings        []byte `json:"postings"`
			ChannelPostings []byte `json:"channel_postings"`
		}
		if err := json.Unmarshal(raw, &packed); err != nil {
			t.Fatalf("decode %s: %v", e.Name(), err)
		}
		for _, blob := range [][]byte{packed.Postings, packed.ChannelPostings} {
			terms, err := invindex.DecodePostings[string](blob)
			if err != nil {
				t.Fatalf("postings of %s: %v", e.Name(), err)
			}
			for term := range terms {
				out = append(out, term)
			}
		}
	}
	slices.Sort(out)
	return strings.ToLower(strings.Join(out, "\n"))
}
