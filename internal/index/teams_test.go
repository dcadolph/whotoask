package index

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestTeamsChannelDoesNotMergeWithSlack verifies a Teams channel and a Slack
// channel whose names slug the same stay two channels, and a Slack channel
// keeps its bare slug.
func TestTeamsChannelDoesNotMergeWithSlack(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{
		{Kind: connector.KindChannel, Source: "slack", Name: "eng-general", Text: "deploys"},
		{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "Eng / General",
			Link: "https://teams.microsoft.com/l/channel/x", Text: "deploys"},
	})
	got := slices.Sorted(func(yield func(string) bool) {
		for id := range ix.Graph.Channels {
			if !yield(string(id)) {
				return
			}
		}
	})
	if diff := cmp.Diff([]string{"eng-general", "teams:eng-general"}, got); diff != "" {
		t.Errorf("channel ids mismatch (-want +got):\n%s", diff)
	}
	if ch := ix.Graph.Channels["teams:eng-general"]; ch == nil || ch.Name != "Eng / General" {
		t.Errorf("Teams channel = %+v, want the name Eng / General", ch)
	}
	if ch := ix.Graph.Channels["eng-general"]; ch == nil || ch.URL != "" {
		t.Errorf("Slack channel = %+v, want no Teams link on it", ch)
	}
}

// TestTeamsChannelFoldsAcrossReads verifies two reads of one Teams channel
// fold into one channel, and the Slack channel of the same slug is not part of it.
func TestTeamsChannelFoldsAcrossReads(t *testing.T) {
	t.Parallel()
	slack := connector.Record{Kind: connector.KindChannel, Source: "slack", Name: "eng-general"}
	first := connector.Record{Kind: connector.KindChannel, Source: connector.SourceTeams,
		Name: "Eng / General"}
	if identityFoldKey(slack) == identityFoldKey(first) {
		t.Errorf("fold key %q is shared by a Slack and a Teams channel", identityFoldKey(slack))
	}
	second := first
	second.Text = "later"
	if identityFoldKey(first) != identityFoldKey(second) {
		t.Error("two reads of one Teams channel fold apart")
	}
}

// TestTeamsChannelVote verifies a vote, which carries a channel's name, lands
// on a Teams channel, and a vote on a Slack channel stays on the Slack one.
func TestTeamsChannelVote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantID  model.ID
		Records []connector.Record
		Channel string
	}{{ // Test 0: A Teams channel is found by its name.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "Eng / General"},
		},
		Channel: "Eng / General", WantID: "teams:eng-general",
	}, { // Test 1: A Slack channel of the same slug keeps the vote.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "eng-general"},
			{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "Eng / General"},
		},
		Channel: "eng-general", WantID: "eng-general",
	}, { // Test 2: A channel the index does not hold keeps its slug.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "ops"},
		},
		Channel: "Gone / Away", WantID: "gone-away",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(test.Records)
			ix.SetFeedback([]feedback.Entry{
				{Query: "deploys", Channel: test.Channel, Vote: feedback.Helpful},
			})
			rules := *ix.fbRules.Load()
			if len(rules) != 1 {
				t.Fatalf("rules = %d, want 1", len(rules))
			}
			if diff := cmp.Diff(test.WantID, rules[0].id); diff != "" {
				t.Errorf("voted id mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTeamsAuthorJoinsOrgChart verifies a Teams author and the org chart's
// record of the same person become one person: on the object id they share,
// and on the sign-in name alone.
func TestTeamsAuthorJoinsOrgChart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Records []connector.Record
	}{{ // Test 0: One object id, no shared email.
		Records: []connector.Record{
			{Kind: connector.KindPerson, Source: "graph", PersonID: "0a1b", Name: "Kim Doe",
				Email: "kim@corp.com", Title: "Engineer"},
			{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0a1b",
				Name: "Kim Doe", Text: "the ledger drifted again"},
		},
	}, { // Test 1: The sign-in name alone.
		Records: []connector.Record{
			{Kind: connector.KindPerson, Source: "graph", PersonID: "0a1b", Name: "Kim Doe",
				Email: "kim@corp.com", AltIDs: []string{"kdoe@corp.onmicrosoft.com"}},
			{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "ffff",
				Name: "Kim Doe", Email: "kdoe@corp.onmicrosoft.com", Text: "the ledger drifted"},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(test.Records)
			ix.AutoJoin()
			ix.Canonicalize()
			n := 0
			for _, p := range ix.Graph.People {
				if strings.EqualFold(p.Name, "Kim Doe") {
					n++
				}
			}
			if n != 1 {
				t.Errorf("people named Kim Doe = %d, want 1", n)
			}
			if got := ix.Search("ledger", 0); len(got) == 0 || got[0].Person.Name != "Kim Doe" {
				t.Error("the Teams text does not find the joined person")
			}
		})
	}
}

// TestForgetStripsTeamsMember verifies forgetting a person takes them out of a
// Teams channel's members and takes their chat link with them.
func TestForgetStripsTeamsMember(t *testing.T) {
	t.Parallel()
	const chat = "https://teams.microsoft.com/l/chat/0/0?users=kim%40corp.com"
	ix := New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0a1b",
			Name: "Kim Doe", Email: "kim@corp.com", Link: chat, Text: "ledger"},
		{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0c2d",
			Name: "Ada Lane", Email: "ada@corp.com", Text: "ledger"},
		{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "Pay / General",
			Members: []string{"0a1b", "0c2d"}},
	})
	var target *model.Person
	for _, p := range ix.Graph.People {
		if p.Name == "Kim Doe" {
			target = p
		}
	}
	if target == nil {
		t.Fatal("the fixture person is not in the graph")
	}
	ix.Forget(target)

	for _, recs := range ix.sources {
		for _, rec := range recs {
			if slices.Contains(rec.Members, "0a1b") {
				t.Errorf("channel %q still lists the forgotten person", rec.Name)
			}
			if rec.Link == chat {
				t.Error("a record still holds the forgotten person's chat link")
			}
		}
	}
	ch := ix.Graph.Channels["teams:pay-general"]
	if ch == nil {
		t.Fatal("the Teams channel is gone")
	}
	if slices.Contains(ch.Members, "0a1b") || len(ch.Members) != 1 {
		t.Errorf("channel members = %v, want only the other person", ch.Members)
	}
	for _, p := range ix.Graph.People {
		if slices.Contains(p.Links, chat) {
			t.Error("the graph still holds the forgotten person's chat link")
		}
	}
}

// TestSavedIndexHoldsNoTeamsText verifies the saved bytes of an index built
// from Teams records hold no run of the message text.
func TestSavedIndexHoldsNoTeamsText(t *testing.T) {
	t.Parallel()
	const phrase = "the overnight settlement batch skipped eleven merchants"
	ix := New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0a1b",
			Name: "Kim Doe", Text: phrase},
		{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "Pay / General",
			Members: []string{"0a1b"}, Text: "channel where " + phrase},
	})
	path := filepath.Join(t.TempDir(), "index.json")
	if err := ix.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	words := strings.Fields(phrase)
	for i := 0; i+1 < len(words); i++ {
		if run := words[i] + " " + words[i+1]; strings.Contains(string(raw), run) {
			t.Errorf("the saved index holds the word run %q", run)
		}
	}
	if !strings.Contains(string(raw), "teams:pay-general") {
		t.Error("the saved index does not hold the Teams channel, so the check proves nothing")
	}
}
