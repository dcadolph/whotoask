package index

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/feedback"
	"github.com/dcadolph/whotoask/internal/model"
)

// chatter is a person whose prose uses common words and names nothing by them.
func chatter() connector.Record {
	return connector.Record{Source: "t", Name: "Al Poe", Email: "al@x.com",
		Text: "the printer jammed again and it is still jammed"}
}

// TestQueryWords verifies which words of a question are searched: common words
// go, one the index holds as any kind of name stays, and a question of nothing
// else keeps them all.
func TestQueryWords(t *testing.T) {
	t.Parallel()
	owner := connector.Record{Source: "t", Name: "Bob Lee", Email: "bob@x.com", Topics: []string{"kafka"}}
	tests := []struct {
		Name    string
		Records []connector.Record
		Query   string
		Want    []string
	}{{
		Name: "dropped", Query: "kafka is falling behind again", Want: []string{"kafka", "falling", "behind"},
	}, {
		Name: "prose is not a name", Records: []connector.Record{chatter()}, Query: "kafka again", Want: []string{"kafka"},
	}, {
		Name: "nothing but common words", Query: "still, again", Want: []string{"still", "again"},
	}, {
		Name: "nothing at all", Query: "", Want: nil,
	}, {
		Name:    "a person's name",
		Records: []connector.Record{{Source: "t", Name: "Clyfford Still", Email: "c@x.com"}},
		Query:   "kafka still", Want: []string{"kafka", "still"},
	}, {
		Name:    "a project",
		Records: []connector.Record{{Source: "t", Name: "Cy Fox", Email: "c@x.com", Topics: []string{"keep-alive"}}},
		Query:   "keeps failing again", Want: []string{"keeps", "failing"},
	}, {
		Name:    "a team",
		Records: []connector.Record{{Source: "t", Name: "Cy Fox", Email: "c@x.com", Team: "Never Down"}},
		Query:   "never kafka", Want: []string{"never", "kafka"},
	}, {
		Name:    "a channel",
		Records: []connector.Record{{Kind: connector.KindChannel, Source: "t", Name: "help_now", Title: "ask again here"}},
		Query:   "kafka now again", Want: []string{"kafka", "now"},
	}}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(append([]connector.Record{owner}, test.Records...))
			if diff := cmp.Diff(test.Want, ix.queryWords(test.Query), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("queryWords(%q) mismatch (-want +got):\n%s", test.Query, diff)
			}
		})
	}
}

// TestSearchLeavesOutCommonWords verifies a person who only wrote "again" is not
// an answer to a question that ends in it, that no reason names it, and that a
// question of nothing else still finds them.
func TestSearchLeavesOutCommonWords(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{chatter(),
		{Source: "t", Name: "Bob Lee", Email: "bob@x.com", Topics: []string{"kafka"}, Text: "again and again"}})
	tests := []struct {
		Query string
		Want  map[model.ID][]string
	}{{
		Query: "kafka again", Want: map[model.ID][]string{"bob@x.com": {"kafka (topic)"}},
	}, {
		Query: "again", Want: map[model.ID][]string{"bob@x.com": {"again (mention)"}, "al@x.com": {"again (mention)"}},
	}}
	for _, test := range tests {
		got := make(map[model.ID][]string)
		for _, m := range ix.Search(test.Query, 0) {
			got[m.Person.ID] = m.Reasons
		}
		if diff := cmp.Diff(test.Want, got); diff != "" {
			t.Errorf("Search(%q) reasons mismatch (-want +got):\n%s", test.Query, diff)
		}
	}
}

// TestVoteOnCommonWords verifies a vote on a question with a common word in it
// still counts when the same question is asked again.
func TestVoteOnCommonWords(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{{Source: "t", Name: "Bob Lee", Email: "bob@x.com", Topics: []string{"kafka"}}})
	const query = "kafka again"
	before := ix.Search(query, 1)[0].Score
	ix.SetFeedback([]feedback.Entry{{Query: query, Person: "bob@x.com", Vote: 1}})
	if after := ix.Search(query, 1)[0].Score; after <= before {
		t.Errorf("score %v after a vote for the answer, want more than %v", after, before)
	}
}
