package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/slack"
)

// TestSlackFetch verifies the connector turns Slack data into person and
// channel records, joining message authors to channel membership by email.
func TestSlackFetch(t *testing.T) {
	t.Parallel()
	const (
		usersJSON = `{"ok":true,"members":[
			{"id":"U1","profile":{"real_name":"Jane Roe","email":"jane@x.com","title":"Staff Engineer"}},
			{"id":"U2","profile":{"real_name":"Bob Lee","email":"bob@x.com","title":"SRE"}},
			{"id":"U3","deleted":true,"profile":{"real_name":"Lena Gone","email":"lena@x.com"}}]}`
		channelsJSON = `{"ok":true,"channels":[
			{"id":"C1","name":"billing","topic":{"value":"retries and dunning"},
			 "purpose":{"value":"billing platform"}}]}`
		historyJSON = `{"ok":true,"has_more":false,"messages":[
			{"type":"message","user":"U1","text":"we fixed the retries bug","ts":"1.0"},
			{"type":"message","user":"U2","text":"kafka lag again","ts":"2.0"},
			{"type":"message","subtype":"channel_join","user":"U1","text":"joined","ts":"3.0"},
			{"type":"message","bot_id":"B1","text":"deploy done","ts":"4.0"}]}`
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, usersJSON)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, channelsJSON)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, historyJSON)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	recs, err := NewSlackWithClient(client, SlackOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	var channel *Record
	people := make(map[string]Record)
	janeTalksRetries := false
	var janeTextTime time.Time
	for i := range recs {
		r := recs[i]
		switch r.Kind {
		case KindChannel:
			channel = &recs[i]
		case KindPerson:
			if r.Name != "" {
				people[r.Email] = r
			}
			if r.PersonID == "jane@x.com" && strings.Contains(r.Text, "retries") {
				janeTalksRetries = true
				janeTextTime = r.Time
			}
		}
	}

	if channel == nil {
		t.Fatal("no channel record emitted")
		return
	}
	if channel.Name != "billing" || channel.Title != "retries and dunning" {
		t.Errorf("channel = %+v, want billing / retries and dunning", channel)
	}
	if !slices.Contains(channel.Members, "jane@x.com") || !slices.Contains(channel.Members, "bob@x.com") {
		t.Errorf("members = %v, want jane and bob", channel.Members)
	}
	if len(channel.Members) != 2 {
		t.Errorf("members = %v, want exactly 2 (bot and join skipped)", channel.Members)
	}
	if people["jane@x.com"].Email != "jane@x.com" || people["jane@x.com"].Title != "Staff Engineer" {
		t.Errorf("jane person record = %+v", people["jane@x.com"])
	}
	// The Slack user ID travels with the email so the indexer can join them,
	// which is what lets the bot tell who is asking.
	if got := people["jane@x.com"].PersonID; got != "slack:U1" {
		t.Errorf("jane person id = %q, want slack:U1", got)
	}
	// A deactivated member is still a person, marked so ranking can put them
	// below everyone who can still be reached.
	if got := people["lena@x.com"].Account; got != model.AccountDeactivated {
		t.Errorf("lena account = %v, want deactivated", got)
	}
	if got := people["jane@x.com"].Account; got != model.AccountActive {
		t.Errorf("jane account = %v, want active", got)
	}
	if !janeTalksRetries {
		t.Error("expected a person record giving Jane retries affinity from her messages")
	}
	if want := time.Unix(1, 0).UTC(); !janeTextTime.Equal(want) {
		t.Errorf("jane text record time = %v, want %v", janeTextTime, want)
	}
	if want := time.Unix(2, 0).UTC(); !channel.Time.Equal(want) {
		t.Errorf("channel time = %v, want the latest user message time %v", channel.Time, want)
	}
}

// TestSlackFetchSkipsUnreadableChannels verifies one unreadable channel, such
// as a public channel the bot never joined, does not abort the run: the
// readable channel still indexes and the skip is logged.
func TestSlackFetchSkipsUnreadableChannels(t *testing.T) {
	t.Parallel()
	const (
		usersJSON = `{"ok":true,"members":[
			{"id":"U1","profile":{"real_name":"Jane Roe","email":"jane@x.com"}}]}`
		channelsJSON = `{"ok":true,"channels":[
			{"id":"C1","name":"locked-room"},
			{"id":"C2","name":"billing","topic":{"value":"retries"}}]}`
		historyJSON = `{"ok":true,"has_more":false,"messages":[
			{"type":"message","user":"U1","text":"retries fixed","ts":"1.0"}]}`
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, usersJSON)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, channelsJSON)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("channel") == "C1" {
			io.WriteString(w, `{"ok":false,"error":"not_in_channel"}`)
			return
		}
		io.WriteString(w, historyJSON)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	var log strings.Builder
	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	recs, err := NewSlackWithClient(client, SlackOptions{Log: &log}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	var names []string
	for _, r := range recs {
		if r.Kind == KindChannel {
			names = append(names, r.Name)
		}
	}
	if !slices.Contains(names, "billing") || slices.Contains(names, "locked-room") {
		t.Errorf("channels = %v, want billing indexed and locked-room skipped", names)
	}
	got := log.String()
	if !strings.Contains(got, "skipping #locked-room") || !strings.Contains(got, "not_in_channel") {
		t.Errorf("log missing skip line:\n%s", got)
	}
	// One channel read and one skipped is the invite case, not the missing
	// scope case, so the summary points at inviting the bot.
	if !strings.Contains(got, "skipped 1 channels the bot is not in") {
		t.Errorf("log missing skip summary:\n%s", got)
	}
}

// TestSlackAllUnreadableNamesTheScope verifies that when no channel can be read
// the summary points at the missing OAuth scope, not at inviting the bot to
// every channel. A token without channels:history fails all of them, and
// telling the user to send a hundred invites would be wrong advice. The run
// fails with Slack's own code, since it read none of what it was asked for.
func TestSlackAllUnreadableNamesTheScope(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/auth.test", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"user_id":"UBOT","url":"https://x.slack.com/","team":"X"}`)
	})
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"members":[{"id":"U1","profile":{"real_name":"Jane","email":"jane@x.com"}}]}`)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"channels":[{"id":"C1","name":"billing"},{"id":"C2","name":"platform"}]}`)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":false,"error":"missing_scope"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	var log strings.Builder
	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	src := NewSlackWithClient(client, SlackOptions{Log: &log})
	if _, err := src.Fetch(context.Background()); !errors.Is(err, slack.ErrAPI) ||
		!strings.Contains(err.Error(), "missing_scope") {
		t.Fatalf("Fetch = %v, want Slack's missing_scope error", err)
	}
	if src.InNoChannel() {
		t.Error("InNoChannel = true for a missing scope")
	}
	got := log.String()
	if !strings.Contains(got, "channels:history scope") {
		t.Errorf("log does not name the missing scope when every channel failed:\n%s", got)
	}
	if strings.Contains(got, "invite it to the ones") {
		t.Errorf("log wrongly told the user to invite the bot when the scope is missing:\n%s", got)
	}
}

// TestSlackNotInAnyChannelSaysInvite verifies that when the token works and
// lists channels but the bot is in none of them, the message tells the user to
// invite the bot rather than blaming a missing scope. This is the real
// first-run case, and an earlier message wrongly blamed the scope for it.
func TestSlackNotInAnyChannelSaysInvite(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/auth.test", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"user_id":"UBOT","url":"https://x.slack.com/","team":"X"}`)
	})
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"members":[{"id":"U1","profile":{"real_name":"Dad","email":"d@x.com"}}]}`)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"channels":[{"id":"C1","name":"food"},{"id":"C2","name":"chores"}]}`)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":false,"error":"not_in_channel"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	var log strings.Builder
	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	src := NewSlackWithClient(client, SlackOptions{Log: &log})
	if _, err := src.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !src.InNoChannel() {
		t.Error("InNoChannel = false, want true")
	}
	got := log.String()
	if !strings.Contains(got, "isn't in any channel yet") || !strings.Contains(got, "type /invite") ||
		!strings.Contains(got, "whotoask index --source slack") {
		t.Errorf("message does not tell the user to invite the bot:\n%s", got)
	}
	if strings.Contains(got, "missing the") && strings.Contains(got, "scope") {
		t.Errorf("message wrongly blamed a missing scope for a not-in-channel failure:\n%s", got)
	}
}

// TestSlackJoinPublicChannels verifies the bot self-joins public channels it is
// not in when asked, but never a private channel (Slack forbids it) nor one it
// already belongs to (which would post a needless join notice).
func TestSlackJoinPublicChannels(t *testing.T) {
	t.Parallel()
	var joined []string
	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"members":[{"id":"U1","profile":{"real_name":"Dad","email":"d@x.com"}}]}`)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"channels":[
			{"id":"C1","name":"open-unjoined","is_private":false,"is_member":false},
			{"id":"C2","name":"open-joined","is_private":false,"is_member":true},
			{"id":"C3","name":"secret","is_private":true,"is_member":false}]}`)
	})
	mux.HandleFunc("/conversations.join", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		joined = append(joined, r.PostFormValue("channel"))
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"has_more":false,"messages":[
			{"type":"message","user":"U1","text":"hello there","ts":"1.0"}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	if _, err := NewSlackWithClient(client,
		SlackOptions{JoinPublic: true, IncludePrivate: true}).Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	// Only the public, not-yet-joined channel is joined.
	if len(joined) != 1 || joined[0] != "C1" {
		t.Errorf("joined = %v, want only C1 (the public unjoined channel)", joined)
	}
}

// TestSlackNoJoinWhenDisabled verifies the bot never joins when the option is
// off, so the default behavior is unchanged.
func TestSlackNoJoinWhenDisabled(t *testing.T) {
	t.Parallel()
	joinCalled := false
	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"members":[]}`)
	})
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":true,"channels":[{"id":"C1","name":"open","is_private":false,"is_member":false}]}`)
	})
	mux.HandleFunc("/conversations.join", func(w http.ResponseWriter, _ *http.Request) {
		joinCalled = true
		io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"ok":false,"error":"not_in_channel"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	if _, err := NewSlackWithClient(client, SlackOptions{}).Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if joinCalled {
		t.Error("the bot joined a channel with the join option off")
	}
}

// TestChannelRecordLink verifies a channel record carries a web URL built from
// the workspace URL and channel id, so an answer can open it in Slack.
func TestChannelRecordLink(t *testing.T) {
	t.Parallel()
	rec, _, _ := channelRecord(slack.Channel{ID: "C123", Name: "billing"}, nil, nil, nil, "https://acme.slack.com/")
	if want := "https://acme.slack.com/archives/C123"; rec.Link != want {
		t.Errorf("channel Link = %q, want %q", rec.Link, want)
	}
}

// TestSlackFetchDMLinks verifies person records carry the direct message link
// when auth.test names the workspace, and that an auth.test failure costs the
// links but not the read.
func TestSlackFetchDMLinks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		AuthBody  string
		WantLinks map[string]string
		WantLog   string
	}{{ // Test 0: Workspace known, a listed user and an unlisted author both link.
		AuthBody: `{"ok":true,"user_id":"UBOT","url":"https://acme.slack.com/","team_id":"T0"}`,
		WantLinks: map[string]string{
			"slack:U1":   "slack://user?team=T0&id=U1",
			"slack:U9":   "slack://user?team=T0&id=U9",
			"jane@x.com": "",
		},
	}, { // Test 1: auth.test fails, every link is empty and the read goes on.
		AuthBody:  `{"ok":false,"error":"ratelimited"}`,
		WantLinks: map[string]string{"slack:U1": "", "slack:U9": "", "jane@x.com": ""},
		WantLog:   "person, channel, and episode links unavailable",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.HandleFunc("/auth.test", func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, test.AuthBody)
			})
			mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, `{"ok":true,"members":[`+
					`{"id":"U1","profile":{"real_name":"Jane Roe","email":"jane@x.com"}}]}`)
			})
			mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, `{"ok":true,"channels":[{"id":"C1","name":"billing","is_member":true}]}`)
			})
			mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, `{"ok":true,"has_more":false,"messages":[`+
					`{"type":"message","user":"U1","text":"retries","ts":"1.0"},`+
					`{"type":"message","user":"U9","text":"ledger","ts":"2.0"}]}`)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			var log strings.Builder
			client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
			recs, err := NewSlackWithClient(client, SlackOptions{Log: &log}).Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			got := make(map[string]string)
			for _, r := range recs {
				if r.Kind == KindPerson {
					got[r.PersonID] = r.Link
				}
			}
			if diff := cmp.Diff(test.WantLinks, got); diff != "" {
				t.Errorf("person links mismatch (-want +got):\n%s", diff)
			}
			if !strings.Contains(log.String(), test.WantLog) {
				t.Errorf("log %q lacks %q", log.String(), test.WantLog)
			}
		})
	}
}

// TestSlackSkipsNonPeople verifies Slackbot and a bot account become neither
// person records nor channel members, even when they posted, while a deactivated
// account stays a person.
func TestSlackSkipsNonPeople(t *testing.T) {
	t.Parallel()
	const (
		usersJSON = `{"ok":true,"members":[
			{"id":"U1","profile":{"real_name":"Jane Roe","email":"jane@x.com"}},
			{"id":"USLACKBOT","profile":{"real_name":"Slackbot"}},
			{"id":"U2","is_bot":true,"profile":{"real_name":"Deploy Bot"}},
			{"id":"U3","deleted":true,"profile":{"real_name":"Dee Gone","email":"dee@x.com"}}]}`
		channelsJSON = `{"ok":true,"channels":[{"id":"C1","name":"billing"}]}`
		historyJSON  = `{"ok":true,"has_more":false,"messages":[
			{"type":"message","user":"U1","text":"we fixed the retries bug","ts":"1.0"},
			{"type":"message","user":"USLACKBOT","text":"reminder: retries","ts":"2.0"},
			{"type":"message","user":"U2","bot_id":"B2","text":"retries deploy done","ts":"3.0"},
			{"type":"message","user":"U3","text":"retries were mine","ts":"4.0"}]}`
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, usersJSON) })
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, channelsJSON)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, historyJSON)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
	recs, err := NewSlackWithClient(client, SlackOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var people []string
	var members []string
	for _, r := range recs {
		switch r.Kind {
		case KindPerson:
			people = append(people, r.PersonID)
		case KindChannel:
			members = append(members, r.Members...)
		}
	}
	slices.Sort(people)
	people = slices.Compact(people)
	if diff := cmp.Diff([]string{"dee@x.com", "jane@x.com", "slack:U1", "slack:U3"}, people); diff != "" {
		t.Errorf("person ids mismatch (-want +got):\n%s", diff)
	}
	slices.Sort(members)
	if diff := cmp.Diff([]string{"dee@x.com", "jane@x.com"}, members); diff != "" {
		t.Errorf("channel members mismatch (-want +got):\n%s", diff)
	}
}

// TestChannelRecordMining verifies whose words a channel read credits: every
// message a person wrote, file shares and broadcasts included, never channel
// bookkeeping or a bot, and each thread reply once for its own author, inside
// the same per-author budget, without touching the channel's own sample.
func TestChannelRecordMining(t *testing.T) {
	t.Parallel()
	byID := map[string]slack.User{
		"U1": {ID: "U1", Profile: slack.Profile{RealName: "Jane Roe", Email: "jane@x.com"}},
		"U2": {ID: "U2", Profile: slack.Profile{RealName: "Bob Lee", Email: "bob@x.com"}},
	}
	parent := slack.Message{User: "U1", Text: "why do retries double", TS: "1.0", ThreadTS: "1.0", ReplyCount: 1}
	reply := slack.Message{User: "U2", Text: "use the event id", TS: "2.0", ThreadTS: "1.0"}
	broadcast := slack.Message{
		Subtype: "thread_broadcast", User: "U2", Text: "shipped the event id fix", TS: "3.0", ThreadTS: "1.0",
	}
	long := strings.Repeat("x", maxAuthorText)
	tests := []struct {
		WantText    map[string]string
		WantMembers []string
		Msgs        []slack.Message
		Replies     []slack.Message
		// WantSample is a word the channel sample must hold, and NotSample one
		// it must not.
		WantSample string
		NotSample  string
	}{{ // Test 0: A file share is a person talking and counts.
		Msgs:     []slack.Message{{Subtype: "file_share", User: "U1", Text: "postmortem draft", TS: "1.0"}},
		WantText: map[string]string{"jane@x.com": " postmortem draft"}, WantMembers: []string{"jane@x.com"},
		WantSample: "postmortem",
	}, { // Test 1: A channel join and a bot post count for nobody.
		Msgs: []slack.Message{
			{Subtype: "channel_join", User: "U1", Text: "has joined", TS: "1.0"},
			{BotID: "B1", Text: "deploy done", TS: "2.0"},
			{Subtype: "bot_message", User: "U2", Text: "reminder", TS: "3.0"},
		},
		WantText: map[string]string{}, WantMembers: nil, NotSample: "deploy",
	}, { // Test 2: A reply counts once for the replier, not in the channel sample.
		Msgs: []slack.Message{parent}, Replies: []slack.Message{reply, reply},
		WantText: map[string]string{
			"jane@x.com": " why do retries double", "bob@x.com": " use the event id",
		},
		WantMembers: []string{"jane@x.com", "bob@x.com"},
		WantSample:  "retries", NotSample: "event",
	}, { // Test 3: The parent handed back with the live replies is not counted twice.
		Msgs: []slack.Message{parent}, Replies: []slack.Message{parent, reply},
		WantText: map[string]string{
			"jane@x.com": " why do retries double", "bob@x.com": " use the event id",
		},
		WantMembers: []string{"jane@x.com", "bob@x.com"},
	}, { // Test 4: A broadcast read in the history and again as a reply counts once.
		Msgs: []slack.Message{parent, broadcast}, Replies: []slack.Message{reply, broadcast},
		WantText: map[string]string{
			"jane@x.com": " why do retries double",
			"bob@x.com":  " shipped the event id fix use the event id",
		},
		WantMembers: []string{"jane@x.com", "bob@x.com"},
	}, { // Test 5: A reply past the author's budget adds nothing more.
		Msgs:     []slack.Message{{User: "U1", Text: long, TS: "1.0", ThreadTS: "1.0", ReplyCount: 1}},
		Replies:  []slack.Message{{User: "U1", Text: "late words", TS: "2.0", ThreadTS: "1.0"}},
		WantText: map[string]string{"jane@x.com": " " + long}, WantMembers: []string{"jane@x.com"},
	}, { // Test 6: A replier who never posted at the top level still joins the channel.
		Replies:     []slack.Message{reply},
		WantText:    map[string]string{"bob@x.com": " use the event id"},
		WantMembers: []string{"bob@x.com"}, NotSample: "event",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			rec, text, _ := channelRecord(slack.Channel{ID: "C1", Name: "billing"}, test.Msgs, test.Replies, byID, "")
			if diff := cmp.Diff(test.WantText, text); diff != "" {
				t.Errorf("author text mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantMembers, rec.Members); diff != "" {
				t.Errorf("members mismatch (-want +got):\n%s", diff)
			}
			if test.WantSample != "" && !strings.Contains(rec.Text, test.WantSample) {
				t.Errorf("channel sample %q lacks %q", rec.Text, test.WantSample)
			}
			if test.NotSample != "" && strings.Contains(rec.Text, test.NotSample) {
				t.Errorf("channel sample %q holds %q", rec.Text, test.NotSample)
			}
		})
	}
}

// TestOrderReplies verifies replies come out by thread time, then message
// time, whatever order they were read in.
func TestOrderReplies(t *testing.T) {
	t.Parallel()
	in := []slack.Message{
		{TS: "9.0", ThreadTS: "5.0"}, {TS: "3.0", ThreadTS: "1.0"}, {TS: "6.0", ThreadTS: "5.0"},
		{TS: "2.0", ThreadTS: "1.0"},
	}
	var got []string
	for _, m := range orderReplies(in) {
		got = append(got, m.ThreadTS+"/"+m.TS)
	}
	if diff := cmp.Diff([]string{"1.0/2.0", "1.0/3.0", "5.0/6.0", "5.0/9.0"}, got); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}
	if in[0].TS != "9.0" {
		t.Error("orderReplies reordered its input")
	}
}

// threadServer is a fake Slack workspace with one thread: Jane asks, Bob
// answers in the thread, Dee, who has left, answers too and broadcasts it to
// the channel. It counts conversations.replies calls.
func threadServer(t *testing.T, repliesCalls *atomic.Int32) *slack.Client {
	t.Helper()
	const (
		usersJSON = `{"ok":true,"members":[
			{"id":"U1","profile":{"real_name":"Jane Roe","email":"jane@x.com"}},
			{"id":"U2","profile":{"real_name":"Bob Lee","email":"bob@x.com"}},
			{"id":"U3","deleted":true,"profile":{"real_name":"Dee Parted","email":"dee@x.com"}}]}`
		channelsJSON = `{"ok":true,"channels":[{"id":"C1","name":"payments","topic":{"value":"payments"}}]}`
		parentJSON   = `{"type":"message","user":"U1","text":"why do webhook retries double charge","ts":"100.0",
			"thread_ts":"100.0","reply_count":2,"reply_users":["U2","U3"],"latest_reply":"102.0"}`
		broadcastJSON = `{"type":"message","subtype":"thread_broadcast","user":"U3",
			"text":"wrote the original handler, idempotency key fixes it","ts":"102.0","thread_ts":"100.0"}`
		historyJSON = `{"ok":true,"has_more":false,"messages":[` + parentJSON + `,` + broadcastJSON + `]}`
		repliesJSON = `{"ok":true,"has_more":false,"messages":[` + parentJSON + `,
			{"type":"message","user":"U2","text":"use the stripe event id","ts":"101.0","thread_ts":"100.0"},
			` + broadcastJSON + `]}`
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/users.list", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, usersJSON) })
	mux.HandleFunc("/conversations.list", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, channelsJSON)
	})
	mux.HandleFunc("/conversations.history", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, historyJSON)
	})
	mux.HandleFunc("/conversations.replies", func(w http.ResponseWriter, _ *http.Request) {
		repliesCalls.Add(1)
		io.WriteString(w, repliesJSON)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return slack.New("xoxb-test", slack.WithBaseURL(srv.URL))
}

// personTexts maps each person text record's id to its text.
func personTexts(recs []Record) map[string]string {
	out := make(map[string]string)
	for _, r := range recs {
		if r.Kind == KindPerson && r.Text != "" {
			out[r.PersonID] = r.Text
		}
	}
	return out
}

// TestSlackFetchThreadReplies verifies the live read credits a replier with the
// words they wrote in a thread when episodes have already read the replies, a
// broadcast once, and the asker once, and that with episodes off no reply is
// read at all.
func TestSlackFetchThreadReplies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantText  map[string]string
		WantCalls int32
		Episodes  bool
	}{{ // Test 0: Episodes on credits each reply's own author, once.
		Episodes: true, WantCalls: 1,
		WantText: map[string]string{
			"jane@x.com": " why do webhook retries double charge",
			"bob@x.com":  " use the stripe event id",
			"dee@x.com":  " wrote the original handler, idempotency key fixes it",
		},
	}, { // Test 1: Episodes off makes no replies call and credits only the history.
		Episodes: false, WantCalls: 0,
		WantText: map[string]string{
			"jane@x.com": " why do webhook retries double charge",
			"dee@x.com":  " wrote the original handler, idempotency key fixes it",
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			recs, err := NewSlackWithClient(threadServer(t, &calls), SlackOptions{Episodes: test.Episodes}).
				Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if diff := cmp.Diff(test.WantText, personTexts(recs)); diff != "" {
				t.Errorf("person text mismatch (-want +got):\n%s", diff)
			}
			if got := calls.Load(); got != test.WantCalls {
				t.Errorf("conversations.replies calls = %d, want %d", got, test.WantCalls)
			}
			for _, r := range recs {
				if r.Kind == KindChannel && strings.Contains(r.Text, "stripe") {
					t.Errorf("channel sample holds a reply: %q", r.Text)
				}
			}
		})
	}
}

// TestSlackFetchDeterminism is the live twin of TestSlackExportDeterminism: two
// reads of one workspace with episodes on produce identical records.
func TestSlackFetchDeterminism(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	client := threadServer(t, &calls)
	opts := SlackOptions{Episodes: true, Archive: true}
	recs1, err := NewSlackWithClient(client, opts).Fetch(context.Background())
	if err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	recs2, err := NewSlackWithClient(client, opts).Fetch(context.Background())
	if err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if diff := cmp.Diff(recs1, recs2); diff != "" {
		t.Errorf("records differ between two reads:\n%s", diff)
	}
}
