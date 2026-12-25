package resolve

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// captureChatter records what would leave the machine and replies with a
// fixed ranking by candidate number.
type captureChatter struct {
	// system is the captured system prompt.
	system string
	// user is the captured user prompt.
	user string
	// reply is returned to the resolver.
	reply string
}

// Chat records the prompts and returns the canned reply.
func (c *captureChatter) Chat(_ context.Context, system, user string) (string, error) {
	c.system, c.user = system, user
	return c.reply, nil
}

// redactIndex builds two people whose order the model will flip. Both hold the
// topic, so neither is chatter the model path drops, and Alice, whose title
// names it too, retrieves first.
func redactIndex() *index.Index {
	ix := index.New()
	ix.Build([]connector.Record{{
		Kind: connector.KindPerson, Email: "alice@corp.com", Name: "Alice Smith",
		Title: "Billing Lead", Team: "Payments", Topics: []string{"billing"},
		Source: "org-csv",
	}, {
		Kind: connector.KindPerson, Email: "bob@corp.com", Name: "Bob Jones",
		Title: "Engineer", Team: "Payments", Topics: []string{"billing"},
		Source: "org-csv",
	}, {
		Kind: connector.KindChannel, Name: "pay-help", Title: "billing questions",
		Members: []string{"alice@corp.com"}, Source: "slack",
	}})
	return ix
}

func TestRedactedLLMSendsNoIdentifiers(t *testing.T) {
	t.Parallel()
	chat := &captureChatter{reply: `{"people":["2","1"],"channels":["1"]}`}
	res := NewRedactedLLM(redactIndex(), chat, nil)

	ans, err := res.Resolve(context.Background(), "billing", 5)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	sent := strings.ToLower(chat.system + "\n" + chat.user)
	for _, leak := range []string{"alice", "bob", "@corp.com", "smith", "jones", "pay-help", "questions"} {
		if strings.Contains(sent, leak) {
			t.Errorf("prompt leaked %q:\n%s", leak, chat.user)
		}
	}
	if !strings.Contains(chat.user, "Billing Lead") {
		t.Errorf("prompt missing role context:\n%s", chat.user)
	}

	if len(ans.People) != 2 || ans.People[0].Person.Email != "bob@corp.com" {
		t.Errorf("people order top = %v, want the model's number ranking applied", ans.People[0].Person.ID)
	}
	if len(ans.Channels) != 1 || ans.Channels[0].Channel.Name != "pay-help" {
		t.Errorf("channels = %+v", ans.Channels)
	}
	if !strings.Contains(ans.Summary, "Bob Jones") {
		t.Errorf("summary = %q, want a locally written name", ans.Summary)
	}
}

// TestRedactedLLMDecodesFlexibleRankings verifies the redacted re-ranking
// survives the shapes cloud models actually return: bare integer indices, a
// fenced code block, and prose preceding the JSON. Each must flip Alice and Bob
// the way the numbers 2 then 1 direct, not silently fall back to keyword order.
func TestRedactedLLMDecodesFlexibleRankings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name  string
		Reply string
	}{
		{Name: "bare integers", Reply: `{"people":[2,1],"channels":[1]}`},
		{Name: "string integers", Reply: `{"people":["2","1"],"channels":["1"]}`},
		{Name: "fenced json", Reply: "```json\n{\"people\":[2,1],\"channels\":[1]}\n```"},
		{Name: "prose preamble", Reply: `Sure, here you go: {"people":[2,1],"channels":[1]} hope that helps`},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			chat := &captureChatter{reply: test.Reply}
			ans, err := NewRedactedLLM(redactIndex(), chat, nil).Resolve(context.Background(), "billing", 5)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if len(ans.People) != 2 || ans.People[0].Person.Email != "bob@corp.com" {
				t.Fatalf("top person = %v, want bob@corp.com from the number ranking", ans.People)
			}
		})
	}
}

// TestBuildRedactedPromptOmitsChannelData verifies channel names and topics
// stay out of the redacted prompt even when they carry sensitive tokens.
func TestBuildRedactedPromptOmitsChannelData(t *testing.T) {
	t.Parallel()
	channels := []model.ChannelMatch{{
		Channel: &model.Channel{ID: "acme-deal", Name: "acme-deal", Topic: "jane's acquisition room"},
		Reasons: []string{"billing (topic)", `acquisition (topic, read for "aquisition")`},
		Asked:   []string{"billing (topic)"},
	}}

	got := buildRedactedPrompt("billing", nil, channels, nameMask{})
	for _, leak := range []string{"acme", "jane", "acquisition"} {
		if strings.Contains(strings.ToLower(got), leak) {
			t.Errorf("prompt leaked %q:\n%s", leak, got)
		}
	}
	if !strings.Contains(got, "1. matched billing (topic)") {
		t.Errorf("prompt missing numbered matched terms:\n%s", got)
	}
}

// TestRedactedPromptSendsOnlyTypedWords checks a word the index supplied never
// reaches the model: what a mistyped word was read as, whether a channel's name
// or a colleague's message held it, the synonym that found somebody, and a
// subject that only travels with the one asked about.
func TestRedactedPromptSendsOnlyTypedWords(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Email: "bob@corp.com", Name: "Bob Jones", Title: "Engineer", Team: "Payments",
			Topics: []string{"vacation", "billing retries"}, Text: "margaret kowalczyk is leaving friday", Source: "slack"},
		{Email: "eve@corp.com", Name: "Eve Stone", Title: "Analyst", Topics: []string{"kafka lag"}, Source: "org-csv"},
		{Kind: connector.KindChannel, Name: "project-nightingale-acquisition", Title: "legal room",
			Members: []string{"bob@corp.com"}, Source: "slack"},
		{Kind: connector.KindTopic, Name: "billing retries", Source: "git",
			Links: []connector.TopicLink{{To: "kafka lag", Weight: 0.9, Witnesses: 3}}},
	})
	tests := []struct {
		Query string
		Want  string
		Leaks []string
	}{{ // Test 0: A mistyped channel word.
		Query: "nightingle", Want: "matched nightingle (name)", Leaks: []string{"nightingale"},
	}, { // Test 1: A mistyped word beside a known one.
		Query: "who knows about the aquisition", Want: "matched aquisition (name)", Leaks: []string{"acquisition"},
	}, { // Test 2: Mistyped words of a name somebody wrote in a message.
		Query: "margret kowalczik", Want: "matched kowalczik (mention), margret (mention)",
		Leaks: []string{"margaret", "kowalczyk"},
	}, { // Test 3: A subject found by its synonym.
		Query: "time off", Want: "matched time off (topic)", Leaks: []string{"vacation"},
	}, { // Test 4: A subject that travels with the one asked about.
		Query: "billing retries", Want: "Analyst; team ; matched (no detail)", Leaks: []string{"kafka", "lag"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			chat := &captureChatter{reply: `{}`}
			people, _ := ix.SearchSplit(test.Query, 0)
			chat.user = buildRedactedPrompt(test.Query, people, ix.RankChannels(test.Query, 0), newNameMask(ix))
			if !strings.Contains(chat.user, test.Want) {
				t.Errorf("prompt lacks %q:\n%s", test.Want, chat.user)
			}
			for _, leak := range test.Leaks {
				if strings.Contains(chat.user, leak) {
					t.Errorf("prompt holds %q, which nobody typed:\n%s", leak, chat.user)
				}
			}
		})
	}
}

// TestNameMask checks titles and team names lose the people they name and keep
// everything that says what the job is.
func TestNameMask(t *testing.T) {
	t.Parallel()
	ix := index.New()
	ix.Build([]connector.Record{
		{Email: "dana.cho@corp.com", Name: "Dana Cho", PersonID: "github:dcho99", Topics: []string{"billing"}, Source: "org-csv"},
		{Email: "jose@corp.com", Name: "José García", Source: "org-csv"},
		{Email: "will@corp.com", Name: "Will Fox", Source: "org-csv"},
		{Email: "support@corp.com", Name: "Support", Source: "org-csv"},
		{Email: "bot@corp.com", Name: "Billing Bot", Source: "org-csv"},
		{Email: "ww@corp.com", Name: "王伟", Source: "org-csv"},
		{PersonID: "codeowners:corp/platform-squad", Name: "@corp/platform-squad", Topics: []string{"infra"}, Source: "codeowners"},
	})
	ix.Canonicalize()
	mask := newNameMask(ix)
	tests := []struct {
		In   string
		Want string
	}{ // Test 0: A full name, however it is written.
		{In: "Executive Assistant to Dana Cho", Want: "Executive Assistant to [name]"},
		{In: "Dana Cho's office", Want: "[name]'s office"},
		{In: "chief of staff, DANA CHO", Want: "chief of staff, [name]"},
		{In: "Cho, Dana (direct reports)", Want: "[name], [name] (direct reports)"},
		// Test 4: One part of a name, and a name with its accents left off.
		{In: "Dana's Team", Want: "[name]'s Team"},
		{In: "Assistant to Jose Garcia", Want: "Assistant to [name]"},
		// Test 6: Emails and handles.
		{In: "Reports to dana.cho@corp.com", Want: "Reports to [name]"},
		{In: "Pair of dcho99", Want: "Pair of [name]"},
		{In: "Team DanaCho", Want: "Team [name]"},
		// Test 9: A name that is an everyday word is hidden where it is written as one.
		{In: "Assistant to Will", Want: "Assistant to [name]"},
		{In: "Lead who will retire", Want: "Lead who will retire"},
		// Test 11: A name inside text with no spaces.
		{In: "王伟助理", Want: "[name]助理"},
		// Test 12: Roles, subjects, and teams of record stay readable.
		{In: "Senior Support Engineer", Want: "Senior Support Engineer"},
		{In: "Billing Lead", Want: "Billing Lead"},
		{In: "Platform Squad", Want: "Platform Squad"},
		{In: "", Want: ""},
	}
	for testNum, test := range tests {
		if got := mask.hide(test.In); got != test.Want {
			t.Errorf("test %d: hide(%q) = %q, want %q", testNum, test.In, got, test.Want)
		}
	}
}
