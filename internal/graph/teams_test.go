package graph

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/fakeapi"
)

// testT0 is the time the sample messages count from.
var testT0 = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Not modified, simplifies testing.

// newTestTeamsClient serves fake and returns a client signed in with every scope.
func newTestTeamsClient(t *testing.T, fake *fakeapi.Graph, opts ...Option) *Client {
	t.Helper()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	token := fake.IssueToken(Scopes)
	all := append([]Option{WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithPace(0)}, opts...)
	return New(token, all...)
}

// testRoots returns n roots by u1, one minute apart, oldest first.
func testRoots(n int) []fakeapi.GraphMessage {
	out := make([]fakeapi.GraphMessage, n)
	for i := range out {
		out[i] = fakeapi.GraphMessage{
			ID: fmt.Sprintf("m%03d", i), Created: testT0.Add(time.Duration(i) * time.Minute),
			HTML: fmt.Sprintf("<p>message %d</p>", i), FromUserID: "u1",
		}
	}
	return out
}

// testTeamsFake returns a fake holding one team with the given roots in General.
func testTeamsFake(roots []fakeapi.GraphMessage) *fakeapi.Graph {
	return &fakeapi.Graph{
		Users: []fakeapi.GraphUser{{ID: "u1", DisplayName: "Ada", Mail: "ada@example.com"}},
		Teams: []fakeapi.GraphTeam{{ID: "t1", DisplayName: "Payments", Channels: []fakeapi.GraphChannel{
			{ID: "c1", DisplayName: "General", Messages: roots},
		}}},
	}
}

// testVisitAll reads every root of t1/c1.
func testVisitAll(t *testing.T, c *Client) []Message {
	t.Helper()
	var got []Message
	err := c.Messages(context.Background(), "t1", "c1", func(m Message) bool {
		got = append(got, m)
		return true
	})
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	return got
}

// TestTeamsAndChannels verifies the tenant, the teams, and the channels read
// back, with a shared channel named as shared and a hidden one left out.
func TestTeamsAndChannels(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Graph{Tenant: "tenant-9", Teams: []fakeapi.GraphTeam{{
		ID: "t1", DisplayName: "Payments", Archived: true, Channels: []fakeapi.GraphChannel{
			{ID: "c1", DisplayName: "General"},
			{ID: "c2", DisplayName: "Partners", MembershipType: "shared"},
			{ID: "c3", DisplayName: "Secret", MembershipType: "private", Hidden: true},
		},
	}}}
	c := newTestTeamsClient(t, fake)
	ctx := context.Background()
	tenant, err := c.TenantID(ctx)
	if err != nil || tenant != "tenant-9" {
		t.Errorf("TenantID = %q, %v, want tenant-9", tenant, err)
	}
	teams, err := c.JoinedTeams(ctx)
	if err != nil {
		t.Fatalf("JoinedTeams: %v", err)
	}
	if diff := cmp.Diff([]Team{{ID: "t1", DisplayName: "Payments", IsArchived: true, TenantID: "tenant-9"}},
		teams); diff != "" {
		t.Errorf("teams mismatch (-want +got):\n%s", diff)
	}
	channels, err := c.Channels(ctx, "t1")
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	got := map[string]string{}
	for _, ch := range channels {
		got[ch.DisplayName] = ch.MembershipType
	}
	if diff := cmp.Diff(map[string]string{"General": "standard", "Partners": "shared"}, got); diff != "" {
		t.Errorf("channels mismatch (-want +got):\n%s", diff)
	}
}

// TestMessagesFollowsReplyLink verifies a root whose replies did not all come
// inline reaches the caller with every reply and no link left, read in the
// largest pages allowed.
func TestMessagesFollowsReplyLink(t *testing.T) {
	t.Parallel()
	root := fakeapi.GraphMessage{ID: "r", Created: testT0, FromUserID: "u1", HTML: "root"}
	for i := range 107 {
		root.Replies = append(root.Replies, fakeapi.GraphMessage{
			ID: fmt.Sprintf("x%d", i), Created: testT0.Add(time.Duration(i+1) * time.Minute), FromUserID: "u1",
		})
	}
	fake := testTeamsFake([]fakeapi.GraphMessage{root})
	fake.InlineReplies = 2
	c := newTestTeamsClient(t, fake)
	got := testVisitAll(t, c)
	if len(got) != 1 {
		t.Fatalf("roots = %d, want 1", len(got))
	}
	if n := len(got[0].Replies); n != 107 {
		t.Errorf("replies = %d, want 107", n)
	}
	if got[0].RepliesNext != "" {
		t.Error("the replies link reached the caller")
	}
	if n := fake.Calls("/replies"); n != 3 {
		t.Errorf("replies calls = %d, want 3 pages of up to 50", n)
	}
	if want := testT0.Add(107 * time.Minute); !got[0].ChainTime().Equal(want) {
		t.Errorf("chain time = %v, want the newest reply %v", got[0].ChainTime(), want)
	}
}

// TestMessagesSendsPrefer verifies the client asks for newer enum values by
// name, so a system message is named as one and not as unknownFutureValue.
func TestMessagesSendsPrefer(t *testing.T) {
	t.Parallel()
	roots := []fakeapi.GraphMessage{
		{ID: "a", Created: testT0, Type: "systemEventMessage"},
		{ID: "b", Created: testT0.Add(time.Minute), FromUserID: "u1", HTML: "hi"},
	}
	c := newTestTeamsClient(t, testTeamsFake(roots))
	got := map[string]string{}
	for _, m := range testVisitAll(t, c) {
		got[m.ID] = m.MessageType
	}
	if diff := cmp.Diff(map[string]string{"a": "systemEventMessage", "b": "message"}, got); diff != "" {
		t.Errorf("types mismatch (-want +got):\n%s", diff)
	}
}

// TestMessagesReadsSenderAndBody verifies the sender, the body, the subject,
// the attachments, and the deleted mark decode, and that an app sender has no user.
func TestMessagesReadsSenderAndBody(t *testing.T) {
	t.Parallel()
	roots := []fakeapi.GraphMessage{
		{ID: "a", Created: testT0, FromUserID: "u1", Subject: "Cutover", HTML: "<p>hello</p>",
			Attachments: []string{"plan.pdf"}},
		{ID: "b", Created: testT0.Add(time.Minute), HTML: "from a bot"},
		{ID: "c", Created: testT0.Add(2 * time.Minute), FromUserID: "u1", Deleted: true},
	}
	c := newTestTeamsClient(t, testTeamsFake(roots))
	byID := map[string]Message{}
	for _, m := range testVisitAll(t, c) {
		byID[m.ID] = m
	}
	a := byID["a"]
	if s := a.Sender(); s == nil || s.ID != "u1" || s.UserIdentityType != "aadUser" || s.DisplayName != "Ada" {
		t.Errorf("sender of a = %+v", s)
	}
	if a.Subject != "Cutover" || a.Body.Content != "<p>hello</p>" || a.Body.ContentType != "html" {
		t.Errorf("a = subject %q body %+v", a.Subject, a.Body)
	}
	if len(a.Attachments) != 1 || a.Attachments[0].Name != "plan.pdf" {
		t.Errorf("attachments = %+v", a.Attachments)
	}
	if byID["b"].Sender() != nil {
		t.Error("an app's message has a user sender")
	}
	if byID["c"].DeletedDateTime == nil || a.DeletedDateTime != nil {
		t.Error("the deleted mark did not decode")
	}
}

// TestMessagesStopsWhenVisitSaysSo verifies paging ends at the root where the
// caller stops, without fetching another page.
func TestMessagesStopsWhenVisitSaysSo(t *testing.T) {
	t.Parallel()
	fake := testTeamsFake(testRoots(120))
	c := newTestTeamsClient(t, fake)
	seen := 0
	err := c.Messages(context.Background(), "t1", "c1", func(Message) bool {
		seen++
		return seen < 10
	})
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if seen != 10 || fake.Calls("/messages") != 1 {
		t.Errorf("visited %d roots over %d calls, want 10 over 1", seen, fake.Calls("/messages"))
	}
	if all := testVisitAll(t, c); len(all) != 120 || all[0].ID != "m119" {
		t.Errorf("full read gave %d roots starting at %q, want 120 newest first", len(all), all[0].ID)
	}
}

// TestNextLinkOffHostRefused verifies a next link to another host fails the
// read with ErrPagination instead of carrying the token there.
func TestNextLinkOffHostRefused(t *testing.T) {
	t.Parallel()
	fake := testTeamsFake(testRoots(60))
	fake.ForeignNextLink = true
	c := newTestTeamsClient(t, fake)
	err := c.Messages(context.Background(), "t1", "c1", func(Message) bool { return true })
	if !errors.Is(err, ErrPagination) {
		t.Errorf("err = %v, want ErrPagination", err)
	}
	if fake.Calls("/messages") != 1 {
		t.Errorf("messages calls = %d, want 1", fake.Calls("/messages"))
	}
}

// TestThrottledThenRead verifies message calls ride out 429s within their
// budget and report ErrRateLimited past it.
func TestThrottledThenRead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Throttle int
		Retries  int
		Want     error
	}{{ // Test 0: Two 429s inside the default budget.
		Throttle: 2, Retries: -1,
	}, { // Test 1: Two 429s past a budget of one.
		Throttle: 2, Retries: 1, Want: ErrRateLimited,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsFake(testRoots(3))
			fake.ThrottleFirst = test.Throttle
			c := newTestTeamsClient(t, fake, WithMessageRetries(test.Retries))
			err := c.Messages(context.Background(), "t1", "c1", func(Message) bool { return true })
			if !errors.Is(err, test.Want) {
				t.Errorf("err = %v, want %v", err, test.Want)
			}
		})
	}
}

// TestPaceBetweenPagesOfOneChannel verifies the client waits out the pace
// between requests for one channel, and not before the first.
func TestPaceBetweenPagesOfOneChannel(t *testing.T) {
	t.Parallel()
	fake := testTeamsFake(testRoots(25))
	c := newTestTeamsClient(t, fake, WithPace(1250*time.Millisecond))
	var mu sync.Mutex
	now := testT0
	var waits []time.Duration
	c.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	c.sleep = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
		now = now.Add(d)
		return nil
	}
	if got := len(testVisitAll(t, c)); got != 25 {
		t.Fatalf("roots = %d, want 25", got)
	}
	want := []time.Duration{1250 * time.Millisecond, 1250 * time.Millisecond}
	if diff := cmp.Diff(want, waits); diff != "" {
		t.Errorf("waits mismatch (-want +got):\n%s", diff)
	}
}

// TestPerson verifies a profile reads back, and a removed user reports ErrNotFound.
func TestPerson(t *testing.T) {
	t.Parallel()
	fake := &fakeapi.Graph{Users: []fakeapi.GraphUser{
		{ID: "u1", DisplayName: "Ada", UserPrincipalName: "ada@example.com", JobTitle: "Engineer"},
		{ID: "u2", DisplayName: "Gone", Removed: true},
	}}
	c := newTestTeamsClient(t, fake)
	p, err := c.Person(context.Background(), "u1")
	if err != nil {
		t.Fatalf("Person: %v", err)
	}
	if diff := cmp.Diff(Person{ID: "u1", DisplayName: "Ada", UserPrincipalName: "ada@example.com"}, p); diff != "" {
		t.Errorf("person mismatch (-want +got):\n%s", diff)
	}
	if p.Email() != "ada@example.com" {
		t.Errorf("email = %q, want the sign-in name", p.Email())
	}
	if _, err := c.Person(context.Background(), "u2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed user err = %v, want ErrNotFound", err)
	}
}

// TestTeamsCallsNeedScopes verifies a token without the channel message scope
// is refused on messages, which reports ErrStatus.
func TestTeamsCallsNeedScopes(t *testing.T) {
	t.Parallel()
	fake := testTeamsFake(testRoots(1))
	srv := fake.Server()
	t.Cleanup(srv.Close)
	c := New(fake.IssueToken("User.Read Team.ReadBasic.All"), WithBaseURL(srv.URL),
		WithHTTPClient(srv.Client()), WithPace(0))
	if _, err := c.JoinedTeams(context.Background()); err != nil {
		t.Errorf("JoinedTeams: %v", err)
	}
	err := c.Messages(context.Background(), "t1", "c1", func(Message) bool { return true })
	if !errors.Is(err, ErrStatus) {
		t.Errorf("err = %v, want ErrStatus for the missing scope", err)
	}
}

// TestCheckNextLink verifies a next link is followed only on the Graph host and
// scheme, so the token is never sent elsewhere or in the clear.
func TestCheckNextLink(t *testing.T) {
	t.Parallel()
	base, err := url.Parse("https://graph.microsoft.com")
	if err != nil {
		t.Fatalf("base: %v", err)
	}
	tests := []struct {
		Want error
		Link string
	}{{ // Test 0: The next page on the same address.
		Link: "https://graph.microsoft.com/v1.0/teams?$skiptoken=x",
	}, { // Test 1: The same host over plain HTTP.
		Link: "http://graph.microsoft.com/v1.0/teams?$skiptoken=x", Want: ErrPagination,
	}, { // Test 2: Another host.
		Link: "https://graph.example/v1.0/teams", Want: ErrPagination,
	}, { // Test 3: A link with no scheme or host.
		Link: "/v1.0/teams", Want: ErrPagination,
	}, { // Test 4: Not a URL.
		Link: "https://graph.microsoft.com/%zz", Want: ErrPagination,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if err := checkNextLink(base, test.Link); !errors.Is(err, test.Want) {
				t.Errorf("err = %v, want %v", err, test.Want)
			}
		})
	}
}
