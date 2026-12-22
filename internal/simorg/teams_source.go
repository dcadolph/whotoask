package simorg

import (
	"fmt"
	"html"
	"net/http/httptest"
	"strconv"
	"time"

	"github.com/dcadolph/whotoask/internal/fakeapi"
)

// teamsMentionEvery is how often a generated Teams message mentions a
// coworker, so the mention rule is exercised at the company's scale.
const teamsMentionEvery = 10

// teamsServerFor serves a generated workspace through the fake Microsoft
// Graph, as teamsModelFor maps it.
func teamsServerFor(
	people []person, channels []map[string]any, history map[string][]map[string]any,
) (*fakeapi.Graph, *httptest.Server) {
	fake := teamsModelFor(people, channels, history)
	return fake, fake.Server()
}

// teamsModelFor maps a generated workspace onto the fake Microsoft Graph: one
// team per org chart team, and each Slack channel as a standard channel of the
// team of the person who opens its history, the channel's owner when it has
// one. Thread replies are withheld: Slack counts a reply as its author's words
// only when it keeps episodes and Teams always does, so serving them would
// compare two rules rather than one mapping. Bodies are HTML, every tenth message mentions a coworker by
// name, and a deactivated person is a removed directory user.
func teamsModelFor(
	people []person, channels []map[string]any, history map[string][]map[string]any,
) *fakeapi.Graph {
	fake := &fakeapi.Graph{Tenant: "tenant-generated"}
	teamOf := make(map[string]string, len(people))
	idOf := make(map[string]string, len(people))
	for _, p := range people {
		idOf[p.email] = p.id
	}
	for _, p := range people {
		teamOf[p.id] = p.team
		fake.Users = append(fake.Users, fakeapi.GraphUser{
			ID: p.id, DisplayName: p.name, Mail: p.email, UserPrincipalName: p.email, JobTitle: p.title,
			ManagerID: idOf[p.manager], Removed: p.deactivated,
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
	return fake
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

// teamsTrialSpec is the company written into a Microsoft 365 trial tenant:
// small enough that its people and the admin fit the trial's 25 seats, with
// one channel per subject for the first thirteen subjects. The seed is fixed
// so the written company and the fake's are the same company.
func teamsTrialSpec() Spec {
	return Spec{
		People:            20,
		Channels:          13,
		Topics:            13,
		ThreadsPerChannel: 4,
		ChatterPerChannel: 16,
		Seed:              11,
	}
}

// teamsTrialModel builds the trial company with everyone present, since the
// first trial leaves departures out, and maps it onto the fake Graph.
func teamsTrialModel() (*company, *fakeapi.Graph) {
	c := buildCompany(teamsTrialSpec())
	for i := range c.people {
		c.people[i].deactivated = false
	}
	return c, teamsModelFor(c.people, c.channels, c.history)
}
