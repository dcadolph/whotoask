package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/model"
)

// testTeamsNow is the clock every Teams read in these tests runs at.
var testTeamsNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Not modified.

// testAgo returns the time d before testTeamsNow.
func testAgo(d time.Duration) time.Time { return testTeamsNow.Add(-d) }

// newTestTeams serves fake and returns a connector reading it at testTeamsNow.
func newTestTeams(t *testing.T, fake *fakeapi.Graph, opts TeamsOptions, clientOpts ...graph.Option) *Teams {
	t.Helper()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	all := append([]graph.Option{graph.WithBaseURL(srv.URL), graph.WithHTTPClient(srv.Client()), graph.WithPace(0)},
		clientOpts...)
	c := NewTeams(graph.New(fake.IssueToken(graph.Scopes), all...), opts)
	c.now = func() time.Time { return testTeamsNow }
	return c
}

// testTeamsCompany is a tenant with one team, two people, and a thread.
func testTeamsCompany() *fakeapi.Graph {
	return &fakeapi.Graph{
		Tenant: "tenant-1",
		Users: []fakeapi.GraphUser{
			{ID: "u1", DisplayName: "Ada Lane", Mail: "ada@example.com", UserPrincipalName: "ada@example.com"},
			{ID: "u2", DisplayName: "Bo Reyes", Mail: "bo@example.com", UserPrincipalName: "breyes@corp.example.com"},
		},
		Teams: []fakeapi.GraphTeam{{ID: "team-pay", DisplayName: "Payments", Channels: []fakeapi.GraphChannel{{
			ID: "c-general", DisplayName: "General", Description: "Card settlement",
			Messages: []fakeapi.GraphMessage{{
				ID: "r1", Created: testAgo(48 * time.Hour), FromUserID: "u1", Subject: "Ledger cutover",
				HTML: "<p>The <b>ledger</b> cutover is Friday</p>",
				Replies: []fakeapi.GraphMessage{
					{ID: "x1", Created: testAgo(47 * time.Hour), FromUserID: "u2", HTML: "Reconciliation job is ready"},
				},
			}},
		}}}},
	}
}

// TestTeamsFetch verifies the happy path: identity, channel, and text records
// in a fixed order, the same on a second run.
func TestTeamsFetch(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	got, err := newTestTeams(t, fake, TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := []Record{
		{Kind: KindPerson, Source: "teams", Weight: 1, PersonID: "u1", Name: "Ada Lane", Email: "ada@example.com",
			Account: model.AccountListed,
			Link:    "https://teams.microsoft.com/l/chat/0/0?tenantId=tenant-1&users=ada%40example.com"},
		{Kind: KindPerson, Source: "teams", Weight: 1, PersonID: "u2", Name: "Bo Reyes", Email: "bo@example.com",
			AltIDs: []string{"breyes@corp.example.com"}, Account: model.AccountListed,
			Link: "https://teams.microsoft.com/l/chat/0/0?tenantId=tenant-1&users=breyes%40corp.example.com"},
		{Kind: KindChannel, Source: "teams", Weight: 1, ChannelID: "c-general", Name: "Payments / General",
			Link:    "https://teams.example/l/channel/c-general",
			Text:    "Card settlement  Ledger cutover The ledger cutover is Friday Reconciliation job is ready",
			Members: []string{"u1", "u2"}, Time: testAgo(47 * time.Hour)},
		{Kind: KindPerson, Source: "teams", Weight: 1, PersonID: "u1",
			Text: " Ledger cutover The ledger cutover is Friday", Time: testAgo(48 * time.Hour)},
		{Kind: KindPerson, Source: "teams", Weight: 1, PersonID: "u2",
			Text: " Reconciliation job is ready", Time: testAgo(47 * time.Hour)},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("records mismatch (-want +got):\n%s", diff)
	}
	again, err := newTestTeams(t, testTeamsCompany(), TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", again) {
		t.Error("two reads of the same tenant differ")
	}
	if n := fake.Calls("/forbidden"); n != 0 {
		t.Errorf("chat or export calls = %d, want 0", n)
	}
	if pos := newTestTeams(t, testTeamsCompany(), TeamsOptions{}); pos.Positions() == nil {
		t.Error("Positions returned nil")
	}
}

// TestTeamsPrivateChannels verifies private and shared channels are read only
// when asked for, and a channel Graph could not name is never read.
func TestTeamsPrivateChannels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Private   bool
		WantNames []string
	}{{ // Test 0: Standard channels only by default.
		WantNames: []string{"Payments / General"},
	}, { // Test 1: Private and shared channels when asked for.
		Private: true, WantNames: []string{"Payments / General", "Payments / Partners", "Payments / Risk"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			fake.Teams[0].Channels = append(fake.Teams[0].Channels,
				fakeapi.GraphChannel{ID: "c-risk", DisplayName: "Risk", MembershipType: "private"},
				fakeapi.GraphChannel{ID: "c-partners", DisplayName: "Partners", MembershipType: "shared"})
			recs, err := newTestTeams(t, fake, TeamsOptions{IncludePrivate: test.Private}).Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if diff := cmp.Diff(test.WantNames, testChannelNames(recs)); diff != "" {
				t.Errorf("channels mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTeamsUnnamedChannelNotRead verifies a channel whose kind came back as
// unknownFutureValue, as a shared channel does without the Prefer header, is
// not read even when private channels are asked for.
func TestTeamsUnnamedChannelNotRead(t *testing.T) {
	t.Parallel()
	c := &Teams{opts: TeamsOptions{IncludePrivate: true}.withDefaults()}
	tests := []struct {
		Channel graph.Channel
		Want    bool
	}{{ // Test 0: A standard channel.
		Channel: graph.Channel{MembershipType: "standard"}, Want: true,
	}, { // Test 1: A shared channel named as one.
		Channel: graph.Channel{MembershipType: "shared"}, Want: true,
	}, { // Test 2: A channel Graph could not name.
		Channel: graph.Channel{MembershipType: "unknownFutureValue"},
	}, { // Test 3: A channel hosted in another tenant.
		Channel: graph.Channel{MembershipType: "standard", TenantID: "tenant-2"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := c.wanted(test.Channel, "tenant-1"); got != test.Want {
				t.Errorf("wanted = %t, want %t", got, test.Want)
			}
		})
	}
}

// TestTeamsSkipsBotsGuestsDeleted verifies only live messages from directory
// users of the home tenant are counted.
func TestTeamsSkipsBotsGuestsDeleted(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	msgs := &fake.Teams[0].Channels[0].Messages
	*msgs = append(*msgs,
		fakeapi.GraphMessage{ID: "bot", Created: testAgo(time.Hour), HTML: "deploy finished"},
		fakeapi.GraphMessage{ID: "guest", Created: testAgo(time.Hour), FromUserID: "g1", FromIdentity: "anonymousGuest",
			HTML: "guest words"},
		fakeapi.GraphMessage{ID: "other", Created: testAgo(time.Hour), FromUserID: "o1", FromTenant: "tenant-2",
			HTML: "outsider words"},
		fakeapi.GraphMessage{ID: "gone", Created: testAgo(time.Hour), FromUserID: "u1", Deleted: true,
			HTML: "deleted words"},
		fakeapi.GraphMessage{ID: "sys", Created: testAgo(time.Hour), FromUserID: "u1", Type: "systemEventMessage",
			HTML: "system words"},
	)
	recs, err := newTestTeams(t, fake, TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	for _, r := range recs {
		for _, word := range []string{"deploy", "guest", "outsider", "deleted", "system"} {
			if strings.Contains(r.Text, word) {
				t.Errorf("record %q holds %q", r.Name+r.PersonID, word)
			}
		}
		if r.PersonID == "g1" || r.PersonID == "o1" {
			t.Errorf("an outsider %s has a record", r.PersonID)
		}
	}
}

// TestTeamsClosedAccount verifies an author the directory no longer lists is a
// closed account with no chat link, keeping the name the message gave.
func TestTeamsClosedAccount(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	fake.Users = append(fake.Users, fakeapi.GraphUser{ID: "u3", DisplayName: "Cy Moss", Removed: true})
	msgs := &fake.Teams[0].Channels[0].Messages
	*msgs = append(*msgs, fakeapi.GraphMessage{ID: "r2", Created: testAgo(time.Hour), FromUserID: "u3", HTML: "bye"})
	recs, err := newTestTeams(t, fake, TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	for _, r := range recs {
		if r.PersonID != "u3" || r.Text != "" {
			continue
		}
		want := Record{Kind: KindPerson, Source: "teams", Weight: 1, PersonID: "u3", Name: "Cy Moss",
			Account: model.AccountDeactivated}
		if diff := cmp.Diff(want, r, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("closed account mismatch (-want +got):\n%s", diff)
		}
		return
	}
	t.Error("no identity record for the closed account")
}

// TestTeamsChatLink verifies the chat link is built from the sign-in name,
// escaped, and absent without one.
func TestTeamsChatLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Tenant   string
		UPN      string
		WantLink string
	}{{ // Test 0: A plain sign-in name.
		Tenant: "t1", UPN: "ada@example.com",
		WantLink: "https://teams.microsoft.com/l/chat/0/0?tenantId=t1&users=ada%40example.com",
	}, { // Test 1: A sign-in name that needs escaping.
		Tenant: "t1", UPN: "o'neil+ops@example.com",
		WantLink: "https://teams.microsoft.com/l/chat/0/0?tenantId=t1&users=o%27neil%2Bops%40example.com",
	}, { // Test 2: No sign-in name.
		Tenant: "t1",
	}, { // Test 3: No tenant.
		UPN: "ada@example.com",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := teamsChatLink(test.Tenant, test.UPN); got != test.WantLink {
				t.Errorf("link = %q, want %q", got, test.WantLink)
			}
		})
	}
}

// TestTeamsSameNamedTeams verifies two teams with one name are told apart by
// the start of each team's id, and a team from another tenant is skipped.
func TestTeamsSameNamedTeams(t *testing.T) {
	t.Parallel()
	msg := []fakeapi.GraphMessage{{ID: "m", Created: testAgo(time.Hour), FromUserID: "u1", HTML: "hi"}}
	fake := testTeamsCompany()
	fake.Teams = []fakeapi.GraphTeam{
		{ID: "3f2a-1", DisplayName: "Payments", Channels: []fakeapi.GraphChannel{{ID: "a", DisplayName: "General",
			Messages: msg}}},
		{ID: "9c1b-2", DisplayName: "payments", Channels: []fakeapi.GraphChannel{{ID: "b", DisplayName: "General",
			Messages: msg}}},
		{ID: "ext", DisplayName: "Vendor", TenantID: "tenant-2", Channels: []fakeapi.GraphChannel{{ID: "c",
			DisplayName: "General", Messages: msg}}},
	}
	recs, err := newTestTeams(t, fake, TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := []string{"Payments (3f2a) / General", "payments (9c1b) / General"}
	if diff := cmp.Diff(want, testChannelNames(recs)); diff != "" {
		t.Errorf("channels mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsIncremental verifies a read resumed from the last one counts only
// what is new: an edit and a reaction on an old message add nothing, and a new
// reply on an old thread counts once.
func TestTeamsIncremental(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	first := newTestTeams(t, fake, TeamsOptions{})
	if _, err := first.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	positions := first.Positions()
	if _, ok := positions["c-general"]; !ok {
		t.Fatalf("no position for the channel: %v", positions)
	}

	later := testTeamsNow.Add(24 * time.Hour)
	root := &fake.Teams[0].Channels[0].Messages[0]
	root.Modified = later.Add(-2 * time.Hour)
	root.Replies = append(root.Replies, fakeapi.GraphMessage{
		ID: "x2", Created: later.Add(-time.Hour), FromUserID: "u1", HTML: "Cutover moved to Monday",
	})
	second := newTestTeams(t, fake, TeamsOptions{Resume: positions})
	second.now = func() time.Time { return later }
	recs, err := second.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var texts []string
	for _, r := range recs {
		if r.Kind == KindPerson && r.Text != "" {
			texts = append(texts, r.PersonID+":"+strings.TrimSpace(r.Text))
		}
	}
	if diff := cmp.Diff([]string{"u1:Cutover moved to Monday"}, texts); diff != "" {
		t.Errorf("second read texts mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsReplyOnOldThread verifies a resumed read finds a new reply on an old
// root the listing left at the bottom, and falls back to the listing when the
// change feed is refused or the cursor is older than the feed keeps.
func TestTeamsReplyOnOldThread(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantTexts []string
		Cursor    time.Time
		SinceDays int
		RootOrder bool
		NoFeed    bool
		WantFeed  bool
	}{{ // Test 0: The feed finds the reply wherever the listing puts its root.
		Cursor: testAgo(2 * time.Hour), RootOrder: true, WantFeed: true,
		WantTexts: []string{"u1:new root", "u2:late answer"},
	}, { // Test 1: A refused feed falls back to the listing, sorted as documented.
		Cursor: testAgo(2 * time.Hour), NoFeed: true, WantFeed: true,
		WantTexts: []string{"u1:new root", "u2:late answer"},
	}, { // Test 2: A cursor older than the feed keeps pages the listing.
		Cursor: testAgo(300 * 24 * time.Hour), SinceDays: 365,
		WantTexts: []string{"u1:new root old m00 old m02 old m01", "u2:late answer"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			fake.RootOrder, fake.NoFeed = test.RootOrder, test.NoFeed
			var roots []fakeapi.GraphMessage
			for i := range 3 {
				roots = append(roots, fakeapi.GraphMessage{ID: fmt.Sprintf("m%02d", i), FromUserID: "u1",
					Created: testAgo(time.Duration(200-i) * time.Hour), HTML: fmt.Sprintf("old m%02d", i)})
			}
			roots[0].Replies = []fakeapi.GraphMessage{{ID: "late", FromUserID: "u2",
				Created: testAgo(time.Hour), HTML: "late answer"}}
			roots = append(roots, fakeapi.GraphMessage{ID: "new", FromUserID: "u1",
				Created: testAgo(30 * time.Minute), HTML: "new root"})
			fake.Teams[0].Channels[0].Messages = roots
			c := newTestTeams(t, fake, TeamsOptions{SinceDays: test.SinceDays, Episodes: true,
				Resume: map[string]Position{"c-general": {Cursor: test.Cursor}}})
			recs, err := c.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			var texts []string
			for _, r := range recs {
				if r.Kind == KindPerson && r.Text != "" {
					texts = append(texts, r.PersonID+":"+strings.TrimSpace(r.Text))
				}
			}
			if diff := cmp.Diff(test.WantTexts, texts); diff != "" {
				t.Errorf("texts mismatch (-want +got):\n%s", diff)
			}
			if got := fake.Calls("/delta") > 0; got != test.WantFeed {
				t.Errorf("change feed asked = %v, want %v", got, test.WantFeed)
			}
			if eps := c.Episodes(); len(eps) != 1 || eps[0].Messages != 2 {
				t.Errorf("episodes = %+v, want the old thread with both messages", eps)
			}
		})
	}
}

// TestTeamsFirstReadFindsRevivedThreads verifies a first read counts a new reply
// on a thread older than its window, which the listing leaves below the point
// where the read stops, and asks the change feed only when it stopped there.
func TestTeamsFirstReadFindsRevivedThreads(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	tests := []struct {
		WantTexts []string
		RootAge   time.Duration
		SinceDays int
		NoFeed    bool
		WantFeed  bool
	}{{ // Test 0: The old thread's new reply counts, its old root does not, and nothing counts twice.
		RootAge: 200 * day, WantFeed: true,
		WantTexts: []string{"u1:new root", "u2:in the window late answer"},
	}, { // Test 1: With no change feed the listing is all there is.
		RootAge: 200 * day, NoFeed: true, WantFeed: true,
		WantTexts: []string{"u1:new root", "u2:in the window"},
	}, { // Test 2: A window longer than the feed keeps asks for what the feed has.
		RootAge: 400 * day, SinceDays: 365, WantFeed: true,
		WantTexts: []string{"u1:new root", "u2:in the window late answer"},
	}, { // Test 3: A channel younger than the window is listed whole, with no second read.
		RootAge:   100 * day,
		WantTexts: []string{"u1:new root old root", "u2:in the window late answer"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			fake.RootOrder, fake.NoFeed = true, test.NoFeed
			old := fakeapi.GraphMessage{ID: "old", FromUserID: "u1", Created: testAgo(test.RootAge), HTML: "old root",
				Replies: []fakeapi.GraphMessage{{ID: "late", FromUserID: "u2",
					Created: testAgo(2 * time.Hour), HTML: "late answer"}}}
			quiet := fakeapi.GraphMessage{ID: "quiet", FromUserID: "u1",
				Created: testAgo(test.RootAge - time.Hour), HTML: "quiet"}
			roots := []fakeapi.GraphMessage{old, {ID: "new", FromUserID: "u1", Created: testAgo(3 * day), HTML: "new root",
				Replies: []fakeapi.GraphMessage{{ID: "in", FromUserID: "u2",
					Created: testAgo(2 * day), HTML: "in the window"}}}}
			if test.RootAge > 180*day {
				// A quiet root above the old one is where the listing read stops.
				roots = append(roots, quiet)
			}
			fake.Teams[0].Channels[0].Messages = roots
			c := newTestTeams(t, fake, TeamsOptions{SinceDays: test.SinceDays, Episodes: true})
			recs, err := c.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			var texts []string
			for _, r := range recs {
				if r.Kind == KindPerson && r.Text != "" {
					texts = append(texts, r.PersonID+":"+strings.TrimSpace(r.Text))
				}
			}
			if diff := cmp.Diff(test.WantTexts, texts); diff != "" {
				t.Errorf("texts mismatch (-want +got):\n%s", diff)
			}
			if got := fake.Calls("/delta") > 0; got != test.WantFeed {
				t.Errorf("change feed asked = %v, want %v", got, test.WantFeed)
			}
			wantThreads := 2
			if test.NoFeed {
				wantThreads = 1
			}
			if eps := c.Episodes(); len(eps) != wantThreads {
				t.Errorf("episodes = %d, want %d", len(eps), wantThreads)
			}
		})
	}
}

// TestTeamsArchivedChannel verifies a channel archived on its own or with its
// team is still read, and its record says it takes no new posts.
func TestTeamsArchivedChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Team         bool
		Channel      bool
		WantArchived bool
	}{{  // Test 0: An open channel.
	}, { // Test 1: The team is archived.
		Team: true, WantArchived: true,
	}, { // Test 2: The channel alone is archived.
		Channel: true, WantArchived: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			fake.Teams[0].Archived, fake.Teams[0].Channels[0].Archived = test.Team, test.Channel
			recs, err := newTestTeams(t, fake, TeamsOptions{}).Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			i := slices.IndexFunc(recs, func(r Record) bool { return r.Kind == KindChannel })
			if i < 0 {
				t.Fatal("no channel record")
			}
			if recs[i].Archived != test.WantArchived {
				t.Errorf("archived = %v, want %v", recs[i].Archived, test.WantArchived)
			}
			if len(recs[i].Members) != 2 {
				t.Errorf("members = %v, want both authors", recs[i].Members)
			}
		})
	}
}

// TestTeamsStopsAtBound verifies a channel with nothing new since its cursor
// costs only the change feed's two requests.
func TestTeamsStopsAtBound(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	var roots []fakeapi.GraphMessage
	for i := range 120 {
		roots = append(roots, fakeapi.GraphMessage{ID: fmt.Sprintf("m%03d", i),
			Created: testAgo(time.Duration(200-i) * time.Hour), FromUserID: "u1", HTML: "old"})
	}
	fake.Teams[0].Channels[0].Messages = roots
	resume := map[string]Position{"c-general": {Cursor: testAgo(time.Hour)}}
	c := newTestTeams(t, fake, TeamsOptions{Resume: resume})
	if _, err := c.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if n, feed := fake.Calls("/messages"), fake.Calls("/delta"); n != 0 || feed != 2 {
		t.Errorf("messages calls = %d and feed calls = %d, want 0 and 2", n, feed)
	}
	if got := c.Positions()["c-general"].Cursor; !got.Equal(testAgo(time.Hour)) {
		t.Errorf("cursor = %v, want it kept at %v", got, testAgo(time.Hour))
	}
}

// TestTeamsUncountedMessagesMoveCursor verifies a channel holding only app
// alerts and system messages is read whole once, and is not paged again after.
func TestTeamsUncountedMessagesMoveCursor(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	var roots []fakeapi.GraphMessage
	for i := range 40 {
		m := fakeapi.GraphMessage{ID: fmt.Sprintf("m%03d", i), Created: testAgo(time.Duration(200-i) * time.Hour)}
		if i%2 == 0 {
			m.Type, m.FromUserID = "systemEventMessage", "u1"
		}
		roots = append(roots, m)
	}
	fake.Teams[0].Channels[0].Messages = roots
	first := newTestTeams(t, fake, TeamsOptions{})
	if _, err := first.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	positions := first.Positions()
	if got, want := positions["c-general"].Cursor, testAgo(teamsQuiet); !got.Equal(want) {
		t.Errorf("cursor = %v, want a quiet channel's %v", got, want)
	}
	if _, err := newTestTeams(t, fake, TeamsOptions{Resume: positions}).Fetch(context.Background()); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if n, feed := fake.Calls("/messages"), fake.Calls("/delta"); n != 0 || feed != 2 {
		t.Errorf("second read made %d messages calls and %d feed calls, want 0 and 2", n, feed)
	}
}

// TestTeamsQuietThreadStaysUnread verifies a long thread that gained nothing is
// not paged again on the next read, and still counts a reply that comes later.
func TestTeamsQuietThreadStaysUnread(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	fake.InlineReplies = 1
	root := &fake.Teams[0].Channels[0].Messages[0]
	root.Replies = append(root.Replies, fakeapi.GraphMessage{ID: "x2", Created: testAgo(46 * time.Hour),
		FromUserID: "u1", HTML: "second"})
	first := newTestTeams(t, fake, TeamsOptions{})
	if _, err := first.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	second := newTestTeams(t, fake, TeamsOptions{Resume: first.Positions()})
	if _, err := second.Fetch(context.Background()); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if n := fake.Calls("/replies"); n != 0 {
		t.Errorf("replies calls on a quiet read = %d, want 0", n)
	}
	later := testTeamsNow.Add(24 * time.Hour)
	root.Replies = append(root.Replies, fakeapi.GraphMessage{ID: "x3", Created: testAgo(-time.Minute),
		FromUserID: "u2", HTML: "third"})
	third := newTestTeams(t, fake, TeamsOptions{Resume: second.Positions()})
	third.now = func() time.Time { return later }
	recs, err := third.Fetch(context.Background())
	if err != nil {
		t.Fatalf("third Fetch: %v", err)
	}
	var texts []string
	for _, r := range recs {
		if r.Kind == KindPerson && r.Text != "" {
			texts = append(texts, strings.TrimSpace(r.Text))
		}
	}
	if diff := cmp.Diff([]string{"third"}, texts); diff != "" {
		t.Errorf("third read texts mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsOldestFirstReadsWhole verifies a channel listing oldest first is
// read whole, so a new message behind an old root is not missed.
func TestTeamsOldestFirstReadsWhole(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	fake.OldestFirst = true
	fake.Teams[0].Channels[0].Messages = []fakeapi.GraphMessage{
		{ID: "old1", Created: testAgo(100 * time.Hour), FromUserID: "u1", HTML: "old one"},
		{ID: "old2", Created: testAgo(90 * time.Hour), FromUserID: "u1", HTML: "old two"},
		{ID: "new", Created: testAgo(time.Hour), FromUserID: "u2", HTML: "fresh words"},
	}
	recs, err := newTestTeams(t, fake, TeamsOptions{SinceDays: 3}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	found := false
	for _, r := range recs {
		found = found || strings.Contains(r.Text, "fresh words")
	}
	if !found {
		t.Error("the new message behind older roots was missed")
	}
}

// TestTeamsThrottledChannelKeepsPosition verifies a channel still throttled
// after its retries is skipped with no position, while the next one is read.
func TestTeamsThrottledChannelKeepsPosition(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	fake.ThrottleFirst = 1
	fake.Teams[0].Channels = append(fake.Teams[0].Channels, fakeapi.GraphChannel{ID: "c-ops", DisplayName: "Ops",
		Messages: []fakeapi.GraphMessage{{ID: "o", Created: testAgo(time.Hour), FromUserID: "u1", HTML: "ops"}}})
	c := newTestTeams(t, fake, TeamsOptions{}, graph.WithMessageRetries(0))
	if _, err := c.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	// Channels are read at once, so either of the two can meet the one 429.
	throttled, other := "c-general", "c-ops"
	if slices.Equal(c.Skipped(), []string{"Payments / Ops"}) {
		throttled, other = other, throttled
	} else if diff := cmp.Diff([]string{"Payments / General"}, c.Skipped()); diff != "" {
		t.Errorf("skipped mismatch (-want +got):\n%s", diff)
	}
	if _, ok := c.Positions()[throttled]; ok {
		t.Error("the throttled channel got a position")
	}
	if _, ok := c.Positions()[other]; !ok {
		t.Error("the other channel was not read")
	}
}

// TestTeamsFiveFailuresStop verifies five channels in a row that cannot be
// read stop the run, with only the reads already under way beyond them, and a
// run that read nothing fails.
func TestTeamsFiveFailuresStop(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	fake.ThrottleFirst = 1000
	for i := range 29 {
		fake.Teams[0].Channels = append(fake.Teams[0].Channels, fakeapi.GraphChannel{
			ID: fmt.Sprintf("c%d", i), DisplayName: fmt.Sprintf("Z%02d", i)})
	}
	c := newTestTeams(t, fake, TeamsOptions{}, graph.WithMessageRetries(0))
	_, err := c.Fetch(context.Background())
	if !errors.Is(err, graph.ErrRateLimited) {
		t.Errorf("err = %v, want ErrRateLimited", err)
	}
	if n := fake.Calls("/messages"); n < teamsMaxConsecFailed || n >= teamsMaxConsecFailed+teamsWorkers {
		t.Errorf("messages calls = %d, want %d and at most %d more", n, teamsMaxConsecFailed, teamsWorkers-1)
	}
	skipped := c.Skipped()
	if len(skipped) != 30 || !slices.IsSorted(skipped) {
		t.Errorf("skipped = %d in order %v, want all 30 in channel order", len(skipped), skipped)
	}
}

// testGate is a transport that holds each message request until as many as there
// are workers wait at once, or gives up and marks the read as one at a time.
type testGate struct {
	// next performs the request once it is let through.
	next http.RoundTripper
	// arrived counts the requests that reached the gate.
	arrived *atomic.Int32
	// open is closed when enough requests are waiting.
	open chan struct{}
	// late records a request that waited in vain.
	late *atomic.Bool
}

// RoundTrip waits at the gate, then performs the request.
func (g testGate) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/messages") {
		if g.arrived.Add(1) == teamsWorkers {
			close(g.open)
		}
		select {
		case <-g.open:
		case <-time.After(5 * time.Second):
			g.late.Store(true)
		}
	}
	return g.next.RoundTrip(r)
}

// TestTeamsReadsChannelsAtOnce verifies several channels are read at the same
// time, and the records come out in channel order all the same.
func TestTeamsReadsChannelsAtOnce(t *testing.T) {
	t.Parallel()
	fake := testTeamsCompany()
	want := []string{"Payments / General"}
	for i := range 9 {
		fake.Teams[0].Channels = append(fake.Teams[0].Channels, fakeapi.GraphChannel{
			ID: fmt.Sprintf("c%d", i), DisplayName: fmt.Sprintf("Z%d", i),
			Messages: []fakeapi.GraphMessage{{ID: "m", Created: testAgo(time.Hour), FromUserID: "u1", HTML: "ops"}}})
		want = append(want, fmt.Sprintf("Payments / Z%d", i))
	}
	gate := testGate{next: http.DefaultTransport, arrived: new(atomic.Int32),
		open: make(chan struct{}), late: new(atomic.Bool)}
	c := newTestTeams(t, fake, TeamsOptions{}, graph.WithHTTPClient(&http.Client{Transport: gate}))
	recs, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gate.late.Load() {
		t.Errorf("never saw %d channels read at once", teamsWorkers)
	}
	if diff := cmp.Diff(want, testChannelNames(recs)); diff != "" {
		t.Errorf("channel order mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsCanceledRead verifies a canceled read fails and is not taken for a
// partial one.
func TestTeamsCanceledRead(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	fake := testTeamsCompany()
	c := newTestTeams(t, fake, TeamsOptions{}, graph.WithHTTPClient(&http.Client{
		Transport: testCancelOnMessages{next: http.DefaultTransport, cancel: cancel}}))
	if _, err := c.Fetch(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

// testCancelOnMessages is a transport that cancels the read at its first
// message request.
type testCancelOnMessages struct {
	// next performs the request.
	next http.RoundTripper
	// cancel ends the read's context.
	cancel context.CancelFunc
}

// RoundTrip cancels on a message request, then performs the request.
func (c testCancelOnMessages) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/messages") {
		c.cancel()
	}
	return c.next.RoundTrip(r)
}

// TestTeamsUnreadableChannelSkipped verifies a channel answering 403 is skipped
// without failing the run or being kept for a retry.
func TestTeamsUnreadableChannelSkipped(t *testing.T) {
	t.Parallel()
	if !teamsUnreadable(fmt.Errorf("x: %w", &httputil.StatusError{Code: 403})) {
		t.Error("a 403 was not treated as unreadable")
	}
	if teamsUnreadable(graph.ErrRateLimited) {
		t.Error("throttling was treated as unreadable")
	}
}

// TestTeamsText verifies the body to text step.
func TestTeamsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Subject  string
		Type     string
		Body     string
		WantText string
	}{{ // Test 0: A mention is dropped, names and all.
		Type: "html", Body: `<p><at id="0">Riley Park</at> can you check the ledger</p>`,
		WantText: "can you check the ledger",
	}, { // Test 1: Entities are unescaped and nested tags flattened.
		Type: "html", Body: "<div><b>R&amp;D</b> <i>budget&nbsp;sync</i></div>", WantText: "R&D budget sync",
	}, { // Test 2: A break and block edges separate words.
		Type: "html", Body: "first<br>second<p>third</p>fourth", WantText: "first second third fourth",
	}, { // Test 3: Attachment, script, and style contents are dropped.
		Type: "html", Body: `<attachment id="a">card json</attachment><script>x()</script><style>p{}</style>kept`,
		WantText: "kept",
	}, { // Test 4: A text body is used as is.
		Type: "text", Body: "plain <b>words</b>", WantText: "plain <b>words</b>",
	}, { // Test 5: The subject leads.
		Subject: "Cutover", Type: "html", Body: "<p>Friday</p>", WantText: "Cutover Friday",
	}, { // Test 6: Microsoft stores a code block in its own tag, which separates words.
		Type: "html", Body: "run this<codeblock><code>make test</code></codeblock>then push",
		WantText: "run this make test then push",
	}, { // Test 7: Empty.
		Type: "html",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			m := graph.Message{Subject: test.Subject, Body: graph.Body{ContentType: test.Type, Content: test.Body}}
			if got := teamsText(m); got != test.WantText {
				t.Errorf("text = %q, want %q", got, test.WantText)
			}
		})
	}
}

// testChannelNames returns the names of the channel records.
func testChannelNames(recs []Record) []string {
	var out []string
	for _, r := range recs {
		if r.Kind == KindChannel {
			out = append(out, r.Name)
		}
	}
	return out
}

// testListingStatus answers the channel listing of the Payments team with
// status and sends every other request on.
type testListingStatus struct {
	// next sends the other requests.
	next http.RoundTripper
	// status is the code the listing answers with.
	status int
}

// RoundTrip answers one request.
func (r testListingStatus) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, "/teams/team-pay/channels") {
		return r.next.RoundTrip(req)
	}
	return &http.Response{StatusCode: r.status, Header: http.Header{}, Request: req,
		Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

// TestTeamsUnlistedTeamIsSkipped verifies a team whose channels could not be
// listed counts as skipped, so the read is not taken for a complete one, and a
// read that got nothing for that reason fails.
func TestTeamsUnlistedTeamIsSkipped(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want        error
		WantNames   []string
		WantSkipped []string
		Status      int
		OnlyTeam    bool
	}{{ // Test 0: One team of two fails, and the other is still read.
		Status: http.StatusInternalServerError, WantNames: []string{"Ops / General"},
		WantSkipped: []string{"Payments"},
	}, { // Test 1: The only team fails, so the read fails.
		Status: http.StatusInternalServerError, OnlyTeam: true, Want: graph.ErrStatus,
		WantSkipped: []string{"Payments"},
	}, { // Test 2: A team the person has no access to is not kept for a retry.
		Status: http.StatusForbidden, WantNames: []string{"Ops / General"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			if !test.OnlyTeam {
				fake.Teams = append(fake.Teams, fakeapi.GraphTeam{ID: "team-ops", DisplayName: "Ops",
					Channels: []fakeapi.GraphChannel{{ID: "c-ops", DisplayName: "General"}}})
			}
			c := newTestTeams(t, fake, TeamsOptions{}, graph.WithHTTPClient(&http.Client{
				Transport: testListingStatus{next: http.DefaultTransport, status: test.Status}}))
			recs, err := c.Fetch(context.Background())
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantNames, testChannelNames(recs), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("channels mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSkipped, c.Skipped(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("skipped mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
