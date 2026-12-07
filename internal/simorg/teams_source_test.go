package simorg

import (
	"context"
	"fmt"
	"html"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/resolve"
	"github.com/dcadolph/whotoask/internal/slack"
)

// teamsMentionEvery is how often a generated Teams message mentions a
// coworker, so the mention rule is exercised at the company's scale.
const teamsMentionEvery = 10

// teamsServerFor serves a generated workspace through the fake Microsoft
// Graph: one team per org chart team, and each Slack channel as a standard
// channel of the team of the person who opens its history, the channel's owner
// when it has one. Thread replies are withheld: Slack never counts a reply as
// anyone's words and Teams does, so serving them would compare two rules
// rather than one mapping. Bodies are HTML, every tenth message mentions a
// coworker by name, and a deactivated person is a removed directory user.
func teamsServerFor(
	people []person, channels []map[string]any, history map[string][]map[string]any,
) (*fakeapi.Graph, *httptest.Server) {
	fake := &fakeapi.Graph{Tenant: "tenant-generated"}
	teamOf := make(map[string]string, len(people))
	for _, p := range people {
		teamOf[p.id] = p.team
		fake.Users = append(fake.Users, fakeapi.GraphUser{
			ID: p.id, DisplayName: p.name, Mail: p.email, UserPrincipalName: p.email, JobTitle: p.title,
			Removed: p.deactivated,
		})
	}
	byTeam := make(map[string][]fakeapi.GraphChannel, len(teams))
	mention := 0
	for _, ch := range channels {
		id, _ := ch["id"].(string)
		name, _ := ch["name"].(string)
		topic, _ := ch["topic"].(map[string]any)
		description, _ := topic["value"].(string)
		var msgs []fakeapi.GraphMessage
		for i, m := range history[id] {
			mention++
			msgs = append(msgs, teamsMessageFor(m, fmt.Sprintf("%s-%d", id, i), people, mention))
		}
		team := teams[0]
		if len(msgs) > 0 {
			team = teamOf[msgs[0].FromUserID]
		}
		byTeam[team] = append(byTeam[team], fakeapi.GraphChannel{
			ID: id, DisplayName: name, Description: description, MembershipType: "standard", Messages: msgs,
		})
	}
	for _, team := range teams {
		fake.Teams = append(fake.Teams, fakeapi.GraphTeam{
			ID: "team-" + teamSlug(team), DisplayName: team, Channels: byTeam[team],
		})
	}
	return fake, fake.Server()
}

// teamsMessageFor turns one generated Slack history message into a Teams root
// with the given id.
func teamsMessageFor(m map[string]any, id string, people []person, n int) fakeapi.GraphMessage {
	sec, _ := strconv.ParseFloat(slackString(m, "ts"), 64)
	return fakeapi.GraphMessage{
		ID: id, Created: time.Unix(int64(sec), 0).UTC(), FromUserID: slackString(m, "user"),
		HTML: teamsHTML(slackString(m, "text"), people, n),
	}
}

// teamsHTML renders text as a Teams HTML body, mentioning a coworker when n is
// a multiple of teamsMentionEvery.
func teamsHTML(text string, people []person, n int) string {
	body := "<p>" + html.EscapeString(text)
	if n%teamsMentionEvery == 0 {
		p := people[(n/teamsMentionEvery)%len(people)]
		body += ` <at id="0">` + html.EscapeString(p.name) + `</at>`
	}
	return body + "</p>"
}

// slackString returns the string field key of a generated Slack message.
func slackString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// chatIndex builds the large demo company's index from its own records with
// the chat source's records in Slack's place, the way BuildBigIndex orders it,
// so two builds differ only in the chat source.
func chatIndex(t *testing.T, base *index.Index, chat []connector.Record) *index.Index {
	t.Helper()
	out := index.New()
	for _, name := range bigSourceOrder {
		if name == "slack" {
			out.Add(chat)
			continue
		}
		out.Add(base.SourceRecords(name))
	}
	out.AutoJoin()
	out.Canonicalize()
	return out
}

// topThree returns the ids of the first three people ix names for query,
// sorted.
func topThree(t *testing.T, ix *index.Index, query string) []string {
	t.Helper()
	ans, err := resolve.NewKeyword(ix).Resolve(context.Background(), query, 3)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", query, err)
	}
	ids := make([]string, 0, len(ans.People))
	for _, m := range ans.People {
		ids = append(ids, string(m.Person.ID))
	}
	slices.Sort(ids)
	return ids
}

// teamsRead serves people through the fake Graph and reads them with the
// Teams connector.
func teamsRead(t *testing.T, c *company, people []person) (*fakeapi.Graph, []connector.Record) {
	t.Helper()
	fake, srv := teamsServerFor(people, c.channels, c.history)
	t.Cleanup(srv.Close)
	client := graph.New(fake.IssueToken(graph.Scopes), graph.WithBaseURL(srv.URL),
		graph.WithHTTPClient(srv.Client()), graph.WithPace(0))
	recs, err := connector.NewTeams(client, connector.TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("teams: %v", err)
	}
	if n := fake.Calls("/forbidden"); n != 0 {
		t.Errorf("chat or export calls = %d, want 0", n)
	}
	return fake, recs
}

// reread saves ix and loads it back, as the next run does, then folds in a
// full Teams read and joins again.
func reread(t *testing.T, ix *index.Index, recs []connector.Record) *index.Index {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.json")
	if err := ix.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	next, err := index.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := next.LoadSources(path); err != nil {
		t.Fatalf("load sources: %v", err)
	}
	next.Add(recs)
	next.AutoJoin()
	next.Canonicalize()
	return next
}

// TestTeamsMatchesSlack indexes the demo company with Slack as its chat source
// and with Microsoft Teams serving the same conversations, every other source
// the same, and checks each subject's top three people are the same set. Teams
// is read the way a company lives through it: first with everyone present, then
// again in full after the departed people's accounts were removed. A person
// removed before Teams was ever read stays one closed node, merged with nobody,
// since Teams alone never learns who they were.
func TestTeamsMatchesSlack(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds three indexes of the large company")
	}
	base := bigIndex(t)
	c := buildCompany(BigSpec())

	slackSrv := c.slackServer()
	defer slackSrv.Close()
	slackRecs, err := connector.NewSlackWithClient(
		slack.New("xoxb-demo", slack.WithBaseURL(slackSrv.URL)), connector.SlackOptions{}).
		Fetch(context.Background())
	if err != nil {
		t.Fatalf("slack: %v", err)
	}
	present := slices.Clone(c.people)
	var departed []person
	for i, p := range present {
		if p.deactivated {
			departed = append(departed, p)
			present[i].deactivated = false
		}
	}
	if len(departed) == 0 {
		t.Fatal("the company has nobody departed")
	}
	_, firstRecs := teamsRead(t, c, present)
	fake, laterRecs := teamsRead(t, c, c.people)

	slackIx := chatIndex(t, base, slackRecs)
	teamsIx := reread(t, chatIndex(t, base, firstRecs), laterRecs)
	for s := range c.owners {
		topic := subjects[s].Topic
		t.Run(topic, func(t *testing.T) {
			t.Parallel()
			want := topThree(t, slackIx, topic)
			if len(want) == 0 {
				t.Fatalf("Slack names nobody for %q", topic)
			}
			if diff := cmp.Diff(want, topThree(t, teamsIx, topic)); diff != "" {
				t.Errorf("top three for %q differ (-slack +teams):\n%s", topic, diff)
			}
		})
	}

	for _, p := range departed {
		person := teamsIx.Graph.People[model.ID(p.email)]
		if person == nil || person.Account != model.AccountDeactivated {
			t.Errorf("%s, removed after the first read, is not their org chart entry marked closed", p.email)
		}
	}
	unseen := chatIndex(t, base, laterRecs)
	for _, p := range departed {
		id := model.ID(strings.ToLower(p.id))
		node := unseen.Graph.People[id]
		switch {
		case node == nil || node.Account != model.AccountDeactivated:
			t.Errorf("%s, removed before the first read, has no closed node of its own", p.id)
		case unseen.CanonicalID(id) != id || slices.ContainsFunc(node.Identities, func(o model.ID) bool {
			return o != id
		}):
			t.Errorf("%s, removed before the first read, was merged with %v", p.id, node.Identities)
		}
	}

	for _, name := range teamsMentioned(fake) {
		for _, r := range laterRecs {
			if strings.Contains(r.Text, name) {
				t.Errorf("mentioned name %q reached the text of %s", name, r.PersonID)
				break
			}
		}
	}
}

// teamsMentioned returns the names the fake's messages mention.
func teamsMentioned(fake *fakeapi.Graph) []string {
	var names []string
	for _, tm := range fake.Teams {
		for _, ch := range tm.Channels {
			for _, m := range ch.Messages {
				_, rest, ok := strings.Cut(m.HTML, `<at id="0">`)
				if !ok {
					continue
				}
				name, _, _ := strings.Cut(rest, "</at>")
				names = append(names, html.UnescapeString(name))
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
