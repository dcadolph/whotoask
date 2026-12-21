package index

import (
	"context"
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
		{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Eng", Name: "Eng / General",
			Link: "https://teams.microsoft.com/l/channel/x", Text: "deploys"},
	})
	got := slices.Sorted(func(yield func(string) bool) {
		for id := range ix.Graph.Channels {
			if !yield(string(id)) {
				return
			}
		}
	})
	if diff := cmp.Diff([]string{"eng-general", "teams:19:Eng"}, got); diff != "" {
		t.Errorf("channel ids mismatch (-want +got):\n%s", diff)
	}
	if ch := ix.Graph.Channels["teams:19:Eng"]; ch == nil || ch.Name != "Eng / General" {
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
		ChannelID: "19:Eng", Name: "Eng / General"}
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
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Eng", Name: "Eng / General"},
		},
		Channel: "Eng / General", WantID: "teams:19:Eng",
	}, { // Test 1: A Slack channel of the same slug keeps the vote.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "eng-general"},
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Eng", Name: "Eng / General"},
		},
		Channel: "eng-general", WantID: "eng-general",
	}, { // Test 2: A channel the index does not hold keeps its slug.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "ops"},
		},
		Channel: "Gone / Away", WantID: "gone-away",
	}, { // Test 3: The Teams channel keeps its vote beside a Slack channel of the same slug.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "eng-general"},
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Eng", Name: "Eng / General"},
		},
		Channel: "Eng / General", WantID: "teams:19:Eng",
	}, { // Test 4: A Teams name typed without its slash is found by its slug.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Eng", Name: "Eng / General"},
		},
		Channel: "eng general", WantID: "teams:19:Eng",
	}, { // Test 5: A Slack name takes a leading #.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: "slack", Name: "eng-general"},
		},
		Channel: "#eng-general", WantID: "eng-general",
	}, { // Test 6: A slug two Teams channels share picks neither.
		Records: []connector.Record{
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:A", Name: "Eng Ops / General"},
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:B", Name: "Eng-Ops / General"},
		},
		Channel: "eng ops general", WantID: "eng-ops-general",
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
		{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Pay", Name: "Pay / General",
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
	ch := ix.Graph.Channels["teams:19:Pay"]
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
		{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:Pay", Name: "Pay / General",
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
	if !strings.Contains(string(raw), "teams:19:Pay") {
		t.Error("the saved index does not hold the Teams channel, so the check proves nothing")
	}
}

// TestTeamsChannelIdentity verifies which channel records are one channel: the
// same Teams id under any name is, and two ids whose names slug the same are
// not, whether read at once or folded in by a later read.
func TestTeamsChannelIdentity(t *testing.T) {
	t.Parallel()
	teams := func(id, name string) connector.Record {
		return connector.Record{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: id, Name: name}
	}
	tests := []struct {
		WantNames map[model.ID]string
		First     []connector.Record
		Later     []connector.Record
	}{{ // Test 0: Two channels whose names slug the same, read at once.
		First: []connector.Record{teams("19:A", "Data Platform / General"), teams("19:B", "Data-Platform / General")},
		WantNames: map[model.ID]string{
			"teams:19:A": "Data Platform / General", "teams:19:B": "Data-Platform / General"},
	}, { // Test 1: The second of them arrives in a later read.
		First: []connector.Record{teams("19:A", "Data Platform / General")},
		Later: []connector.Record{teams("19:B", "Data-Platform / General")},
		WantNames: map[model.ID]string{
			"teams:19:A": "Data Platform / General", "teams:19:B": "Data-Platform / General"},
	}, { // Test 2: A renamed channel stays one channel under its new name, colon and all.
		First:     []connector.Record{teams("19:A", "Data / Alerts")},
		Later:     []connector.Record{teams("19:A", "Data / Alerts: night")},
		WantNames: map[model.ID]string{"teams:19:A": "Data / Alerts: night"},
	}, { // Test 3: An imported record that only carries the teams label keeps its slug.
		First: []connector.Record{
			{Kind: connector.KindChannel, Source: connector.SourceTeams, Name: "eng-general"}},
		WantNames: map[model.ID]string{"eng-general": "eng-general"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(test.First)
			if test.Later != nil {
				ix.MergeIncremental(test.Later)
			}
			got := make(map[model.ID]string)
			for id, ch := range ix.Graph.Channels {
				got[id] = ch.Name
			}
			if diff := cmp.Diff(test.WantNames, got); diff != "" {
				t.Errorf("channels mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestArchivedChannelIsNotOffered verifies an archived channel is not a place to
// ask, by words or by meaning, before or after a save, takes no slot from an open
// one, still says who knows its subject, and is offered again once restored.
func TestArchivedChannelIsNotOffered(t *testing.T) {
	t.Parallel()
	channel := func(id, name string, archived bool) connector.Record {
		return connector.Record{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: id, Name: name,
			Members: []string{"0a1b"}, Topics: []string{"kafka"}, Archived: archived}
	}
	build := func(archived bool) *Index {
		ix := New()
		ix.Build([]connector.Record{
			{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0a1b", Name: "Kim Doe",
				Email: "kim@corp.com", Text: "kafka"},
			channel("19:A", "Growth / kafka", archived),
			channel("19:B", "Payments / General", false),
			{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: "19:C", Name: "Legal / retries",
				Topics: []string{"retries"}},
		})
		return ix
	}
	names := func(matches []model.ChannelMatch) []string {
		var out []string
		for _, m := range matches {
			out = append(out, m.Channel.Name)
		}
		slices.Sort(out)
		return out
	}
	saved := func(ix *Index) *Index {
		path := filepath.Join(t.TempDir(), "index.json")
		if err := ix.Save(path); err != nil {
			t.Fatalf("Save: %v", err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return got
	}
	both := []string{"Growth / kafka", "Payments / General"}
	restored := build(true)
	restored.MergeIncremental([]connector.Record{channel("19:A", "Growth / kafka", false)})
	closed := build(false)
	closed.MergeIncremental([]connector.Record{channel("19:A", "Growth / kafka", true)})
	tests := []struct {
		Index     *Index
		WantNames []string
		Limit     int
	}{{ // Test 0: Both open, so the fixture ranks the first one at all.
		Index: build(false), WantNames: both,
	}, { // Test 1: One archived.
		Index: build(true), WantNames: both[1:],
	}, { // Test 2: The archived one takes no slot from the open one.
		Index: build(true), Limit: 1, WantNames: both[1:],
	}, { // Test 3: Archived since the last read.
		Index: closed, WantNames: both[1:],
	}, { // Test 4: Restored since the last read.
		Index: restored, WantNames: both,
	}, { // Test 5: The mark survives a save.
		Index: saved(build(true)), WantNames: both[1:],
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if err := test.Index.Embed(context.Background(), fakeEmbedder{}); err != nil {
				t.Fatalf("Embed: %v", err)
			}
			if diff := cmp.Diff(test.WantNames, names(test.Index.SearchChannels("kafka", test.Limit))); diff != "" {
				t.Errorf("by words mismatch (-want +got):\n%s", diff)
			}
			vec, _ := fakeEmbedder{}.Embed(context.Background(), "kafka")
			if diff := cmp.Diff(test.WantNames, names(test.Index.SemanticChannels(vec, test.Limit))); diff != "" {
				t.Errorf("by meaning mismatch (-want +got):\n%s", diff)
			}
			if got := test.Index.Search("kafka", 0); len(got) != 1 || got[0].Person.Name != "Kim Doe" {
				t.Errorf("people = %v, want Kim Doe", got)
			}
		})
	}
}

// TestTeamsRestoredAccount verifies a later read that lists an account again
// clears the deactivation Teams reported, while one Slack reports stands.
func TestTeamsRestoredAccount(t *testing.T) {
	t.Parallel()
	teams := func(status model.AccountStatus) connector.Record {
		return connector.Record{Kind: connector.KindPerson, Source: connector.SourceTeams, PersonID: "0a1b",
			Name: "Kim Doe", Email: "kim@corp.com", Account: status}
	}
	tests := []struct {
		First           []connector.Record
		Later           model.AccountStatus
		WantDeactivated bool
	}{{ // Test 0: The directory lists the account again.
		First: []connector.Record{teams(model.AccountDeactivated)}, Later: model.AccountListed,
	}, { // Test 1: A lookup that failed says nothing, so the deactivation stands.
		First: []connector.Record{teams(model.AccountDeactivated)}, Later: model.AccountUnknown,
		WantDeactivated: true,
	}, { // Test 2: Slack closed the account and the directory still lists it.
		First: []connector.Record{teams(model.AccountListed), {Kind: connector.KindPerson, Source: "slack",
			PersonID: "slack:U1", Name: "Kim Doe", Email: "kim@corp.com", Account: model.AccountDeactivated}},
		Later: model.AccountListed, WantDeactivated: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(test.First)
			ix.MergeIncremental([]connector.Record{teams(test.Later)})
			p := ix.Graph.People["kim@corp.com"]
			if p == nil {
				t.Fatal("the fixture person is not in the graph")
			}
			if got := p.Deactivated(); got != test.WantDeactivated {
				t.Errorf("deactivated = %v, want %v", got, test.WantDeactivated)
			}
		})
	}
}

// TestGroupLabel verifies a shared Slack channel is named with a leading # and
// a shared Teams channel is not.
func TestGroupLabel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: A Slack channel.
		In: "ch:payments", WantResult: "#payments",
	}, { // Test 1: A Teams channel.
		In: "ch:payments / general", WantResult: "payments / general",
	}, { // Test 2: A team.
		In: "tm:payments", WantResult: "team Payments",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, groupLabel(test.In)); diff != "" {
				t.Errorf("label mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
