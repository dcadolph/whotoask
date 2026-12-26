package connector_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/slack"
)

// channelScores lists the channels ix ranks for payroll, with their scores.
func channelScores(ix *index.Index) string {
	var out []string
	for _, h := range ix.SearchChannels("payroll", 5) {
		out = append(out, fmt.Sprintf("%s %.3f", h.Channel.Name, h.Score))
	}
	return strings.Join(out, ", ")
}

// checkQuietRefreshes reads a source once, then again a week's worth of times
// from where each read stopped, and fails if the channel ranking moved. fetch
// reads the source from the given positions, nil for the first read.
func checkQuietRefreshes(
	t *testing.T, fetch func(map[string]connector.Position) ([]connector.Record, map[string]connector.Position),
) {
	t.Helper()
	recs, pos := fetch(nil)
	ix := index.New()
	ix.Build(recs)
	before := channelScores(ix)
	if strings.Count(before, ",") != 1 {
		t.Fatalf("first read ranks %q, want both channels", before)
	}
	for range 28 {
		recs, pos = fetch(pos)
		ix.MergeIncremental(recs)
	}
	if after := channelScores(ix); after != before {
		t.Errorf("after 28 refreshes with nothing posted: %s, want %s", after, before)
	}
}

// TestSlackQuietRefreshChangesNothing verifies refreshing a workspace where
// nothing was posted leaves every channel where it was, a silent one whose
// purpose matches the question included.
func TestSlackQuietRefreshChangesNothing(t *testing.T) {
	t.Parallel()
	posted := time.Now().Add(-10 * time.Hour).Unix()
	mux := http.NewServeMux()
	mux.HandleFunc("/auth.test", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"url":"https://acme.slack.com/","team_id":"T1"}`)
	})
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"members":[{"id":"U1","profile":{"real_name":"Ada","email":"ada@x.com"}}]}`)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"channels":[{"id":"C1","name":"announcements","purpose":{"value":"payroll news"}},`+
			`{"id":"C2","name":"helpdesk","purpose":{"value":"help"}}]}`)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseFloat(r.FormValue("oldest"), 64)
		if r.FormValue("channel") == "C1" || since >= float64(posted) {
			io.WriteString(w, `{"ok":true,"messages":[]}`)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"messages":[{"type":"message","user":"U1",`+
			`"text":"payroll export fails, payroll fix is here","ts":"%d.000000"}]}`, posted)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	checkQuietRefreshes(t, func(from map[string]connector.Position) ([]connector.Record, map[string]connector.Position) {
		s := connector.NewSlackWithClient(slack.New("t", slack.WithBaseURL(srv.URL)), connector.SlackOptions{Resume: from})
		recs, err := s.Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		return recs, s.Positions()
	})
}

// TestTeamsQuietRefreshChangesNothing is the same for Microsoft Teams, whose
// channels carry a description.
func TestTeamsQuietRefreshChangesNothing(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Graph{
		Tenant: "tenant-1",
		Users:  []fakeapi.GraphUser{{ID: "u1", DisplayName: "Ada", Mail: "ada@x.com", UserPrincipalName: "ada@x.com"}},
		Teams: []fakeapi.GraphTeam{{ID: "t1", DisplayName: "Ops", Channels: []fakeapi.GraphChannel{
			{ID: "c1", DisplayName: "Announcements", Description: "payroll news"},
			{ID: "c2", DisplayName: "Helpdesk", Description: "help", Messages: []fakeapi.GraphMessage{{
				ID: "m1", Created: time.Now().Add(-10 * time.Hour), FromUserID: "u1",
				HTML: "payroll export fails, payroll fix is here",
			}}},
		}}},
	}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	client := graph.New(fake.IssueToken(graph.Scopes), graph.WithBaseURL(srv.URL), graph.WithPace(0))
	checkQuietRefreshes(t, func(from map[string]connector.Position) ([]connector.Record, map[string]connector.Position) {
		c := connector.NewTeams(client, connector.TeamsOptions{Resume: from})
		recs, err := c.Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		return recs, c.Positions()
	})
}
