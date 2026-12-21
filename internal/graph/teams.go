package graph

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/dcadolph/whotoask/internal/httputil"
)

const (
	// defaultPace is the least time between two requests for one channel's
	// messages. Microsoft allows one a second per channel and watches a rate
	// near the limit, so this stays a quarter second under it.
	defaultPace = 1250 * time.Millisecond
	// defaultMessageRetries bounds retries on HTTP 429 for message and reply calls.
	defaultMessageRetries = 10
	// messagesPage is how many roots one messages request asks for. Microsoft answers
	// ten with their replies in about half a second and takes ten seconds or more
	// for fifty, so small pages read a channel sooner even at the pace, and a
	// catch-up with nothing new costs one quick call.
	messagesPage = "10"
	// repliesPage is how many replies one request past the inline ones asks for,
	// the most Microsoft allows. The link it hands out serves 20 at a time.
	repliesPage = "50"
	// deltaTime is the time layout of a change feed filter.
	deltaTime = "2006-01-02T15:04:05.000Z"
	// maxListPages bounds how many pages one teams, channels, messages, or
	// replies listing may follow before it counts as a looping cursor.
	maxListPages = 10000
	// preferUnknownEnums asks Graph to name newer enum values, such as a shared
	// channel, instead of writing them as unknownFutureValue.
	preferUnknownEnums = "include-unknown-enum-members"
)

// WithPace sets the least time between two requests for one channel's messages
// or replies. Zero turns pacing off, for tests.
func WithPace(d time.Duration) Option {
	return func(c *Client) {
		if d >= 0 {
			c.pace = d
		}
	}
}

// WithMessageRetries sets the retry budget on HTTP 429 for message and reply calls.
func WithMessageRetries(n int) Option {
	return func(c *Client) {
		if n >= 0 {
			c.messageRetries = n
		}
	}
}

// Team is a team the signed-in person belongs to.
type Team struct {
	// ID is the team's id.
	ID string `json:"id"`
	// DisplayName is the team's name.
	DisplayName string `json:"displayName"`
	// IsArchived reports whether the team is archived.
	IsArchived bool `json:"isArchived"`
	// TenantID is the directory the team lives in.
	TenantID string `json:"tenantId"`
}

// Channel is one channel of a team.
type Channel struct {
	// ID is the channel's id, unique across teams.
	ID string `json:"id"`
	// DisplayName is the channel's name.
	DisplayName string `json:"displayName"`
	// Description is the channel's description.
	Description string `json:"description"`
	// MembershipType is standard, private, shared, or unknownFutureValue.
	MembershipType string `json:"membershipType"`
	// WebURL opens the channel in Teams.
	WebURL string `json:"webUrl"`
	// IsArchived reports whether the channel takes no new posts, because it or
	// its team was archived.
	IsArchived bool `json:"isArchived"`
	// TenantID is the directory the channel lives in.
	TenantID string `json:"tenantId"`
}

// Body is a message body.
type Body struct {
	// ContentType is html or text.
	ContentType string `json:"contentType"`
	// Content is the body itself.
	Content string `json:"content"`
}

// FromUser is the person who sent a message.
type FromUser struct {
	// ID is the sender's directory object id.
	ID string `json:"id"`
	// DisplayName is the sender's name.
	DisplayName string `json:"displayName"`
	// UserIdentityType is aadUser for a directory user, and other values for
	// guests, anonymous users, and federated users.
	UserIdentityType string `json:"userIdentityType"`
	// TenantID is the sender's home directory.
	TenantID string `json:"tenantId"`
}

// From names a message's sender. User is nil for an app or a bot.
type From struct {
	// User is the sending person, nil when an app sent the message.
	User *FromUser `json:"user"`
}

// Attachment is a file or card attached to a message.
type Attachment struct {
	// Name is the attachment's name.
	Name string `json:"name"`
}

// Message is a channel message. A root carries its replies.
type Message struct {
	// ID is the message id, unique within its reply chain.
	ID string `json:"id"`
	// MessageType is message, systemEventMessage, or unknownFutureValue.
	MessageType string `json:"messageType"`
	// CreatedDateTime is when the message was sent.
	CreatedDateTime time.Time `json:"createdDateTime"`
	// LastModifiedDateTime moves on an edit or a reaction.
	LastModifiedDateTime time.Time `json:"lastModifiedDateTime"`
	// DeletedDateTime is set when the message was deleted.
	DeletedDateTime *time.Time `json:"deletedDateTime"`
	// Subject is a root's subject line, when one was written.
	Subject string `json:"subject"`
	// Body is the message body.
	Body Body `json:"body"`
	// From is the sender, nil for some system messages.
	From *From `json:"from"`
	// Attachments are the message's attachments.
	Attachments []Attachment `json:"attachments"`
	// WebURL opens the message in Teams.
	WebURL string `json:"webUrl"`
	// Replies are a root's replies, all of them once Messages returns it.
	Replies []Message `json:"replies"`
	// RepliesNext is the link to more replies than came inline. Messages
	// follows it and clears it before a root reaches the caller.
	RepliesNext string `json:"replies@odata.nextLink"`
}

// Sender returns the sending person, or nil when an app or nobody sent it.
func (m Message) Sender() *FromUser {
	if m.From == nil {
		return nil
	}
	return m.From.User
}

// ChainTime returns the latest change in the reply chain: the root's or any
// reply's last modified time.
func (m Message) ChainTime() time.Time {
	t := m.LastModifiedDateTime
	for _, r := range m.Replies {
		if r.LastModifiedDateTime.After(t) {
			t = r.LastModifiedDateTime
		}
	}
	return t
}

// Person is a directory user's basic profile.
type Person struct {
	// ID is the directory object id.
	ID string `json:"id"`
	// DisplayName is the person's name.
	DisplayName string `json:"displayName"`
	// Mail is the primary email, when set.
	Mail string `json:"mail"`
	// UserPrincipalName is the sign-in name, used as email when Mail is empty.
	UserPrincipalName string `json:"userPrincipalName"`
}

// Email returns the person's best email: the primary mail, else the sign-in name.
func (p Person) Email() string {
	if p.Mail != "" {
		return p.Mail
	}
	return p.UserPrincipalName
}

// listPage is one page of a Graph collection.
type listPage[T any] struct {
	// Value holds this page's items.
	Value []T `json:"value"`
	// NextLink is the URL of the next page, empty on the last.
	NextLink string `json:"@odata.nextLink"`
}

// TenantID returns the signed-in person's directory id.
func (c *Client) TenantID(ctx context.Context) (string, error) {
	var p listPage[struct {
		ID string `json:"id"`
	}]
	if err := c.getURL(ctx, c.baseURL+"/v1.0/organization?$select=id", &p); err != nil {
		return "", err
	}
	if len(p.Value) == 0 || p.Value[0].ID == "" {
		return "", fmt.Errorf("graph: %w: no organization in the response", ErrStatus)
	}
	return p.Value[0].ID, nil
}

// JoinedTeams lists the teams the signed-in person belongs to.
func (c *Client) JoinedTeams(ctx context.Context) ([]Team, error) {
	var teams []Team
	err := listAll(ctx, c, c.baseURL+"/v1.0/me/joinedTeams", c.maxRetries, nil,
		func(p listPage[Team]) bool {
			teams = append(teams, p.Value...)
			return true
		})
	return teams, err
}

// Channels lists the channels of a team that the signed-in person can see.
func (c *Client) Channels(ctx context.Context, teamID string) ([]Channel, error) {
	q := url.Values{"$select": {"id,displayName,description,membershipType,webUrl,isArchived,tenantId"}}
	first := c.baseURL + "/v1.0/teams/" + url.PathEscape(teamID) + "/channels?" + q.Encode()
	var channels []Channel
	err := listAll(ctx, c, first, c.maxRetries, nil, func(p listPage[Channel]) bool {
		channels = append(channels, p.Value...)
		return true
	})
	return channels, err
}

// Messages pages a channel's roots, newest first, and calls visit with each root
// once all its replies are in. Microsoft documents the order as newest reply
// chain first, but a new reply leaves an old root where it was, so a caller that
// stops early asks Changed for the rest. Paging stops when visit returns false
// or the listing ends. Two requests for the channel are started at least the
// pace apart.
func (c *Client) Messages(ctx context.Context, teamID, channelID string, visit func(Message) bool) error {
	if visit == nil {
		panic("graph: Messages requires a visit function")
	}
	q := url.Values{"$top": {messagesPage}, "$expand": {"replies"}}
	return c.roots(ctx, messagesURL(c.baseURL, teamID, channelID)+"?"+q.Encode(), visit)
}

// Changed returns a channel's roots whose reply chain changed at or after
// since, each with all its replies, in no useful order. It reads the channel's
// change feed, which finds a new reply on an old root wherever the listing puts
// that root. Microsoft keeps about eight months of changes.
func (c *Client) Changed(ctx context.Context, teamID, channelID string, since time.Time) ([]Message, error) {
	// The filter takes only gt, to the millisecond, so it asks from just before.
	from := since.UTC().Truncate(time.Millisecond).Add(-time.Millisecond)
	q := url.Values{
		"$top": {messagesPage}, "$expand": {"replies"},
		"$filter": {"lastModifiedDateTime gt " + from.Format(deltaTime)},
	}
	var out []Message
	at := map[string]int{}
	err := c.roots(ctx, messagesURL(c.baseURL, teamID, channelID)+"/delta?"+q.Encode(), func(m Message) bool {
		// A root that changes while the feed is read comes back again, newer.
		if i, ok := at[m.ID]; ok {
			out[i] = m
			return true
		}
		at[m.ID] = len(out)
		out = append(out, m)
		return true
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// messagesURL returns the address of a channel's messages under base.
func messagesURL(base, teamID, channelID string) string {
	return base + "/v1.0/teams/" + url.PathEscape(teamID) + "/channels/" +
		url.PathEscape(channelID) + "/messages"
}

// roots pages roots from first and calls visit with each once all its replies
// are in, until visit returns false or the pages end.
func (c *Client) roots(ctx context.Context, first string, visit func(Message) bool) error {
	var last time.Time
	var visitErr error
	err := listAll(ctx, c, first, c.messageRetries, &last, func(p listPage[Message]) bool {
		for _, root := range p.Value {
			if root.RepliesNext != "" {
				if visitErr = c.moreReplies(ctx, &root, &last); visitErr != nil {
					return false
				}
			}
			if !visit(root) {
				return false
			}
		}
		return true
	})
	return errors.Join(err, visitErr)
}

// moreReplies follows a root's replies link to the end and adds what it finds.
func (c *Client) moreReplies(ctx context.Context, root *Message, last *time.Time) error {
	next := withTop(root.RepliesNext, repliesPage)
	root.RepliesNext = ""
	seen := make(map[string]bool, len(root.Replies))
	for _, r := range root.Replies {
		seen[r.ID] = true
	}
	return listAll(ctx, c, next, c.messageRetries, last, func(p listPage[Message]) bool {
		for _, r := range p.Value {
			if !seen[r.ID] {
				seen[r.ID] = true
				root.Replies = append(root.Replies, r)
			}
		}
		return true
	})
}

// withTop adds a page size to a next link that names none. The rest of the link
// is kept byte for byte, since its token is opaque.
func withTop(link, top string) string {
	u, err := url.Parse(link)
	if err != nil || u.RawQuery == "" || u.Query().Has("$top") {
		return link
	}
	return link + "&$top=" + top
}

// Person reads one user's basic profile. A user the directory does not list
// reports ErrNotFound.
func (c *Client) Person(ctx context.Context, id string) (Person, error) {
	q := url.Values{"$select": {"id,displayName,mail,userPrincipalName"}}
	endpoint := c.baseURL + "/v1.0/users/" + url.PathEscape(id) + "?" + q.Encode()
	var p Person
	err := c.getURL(ctx, endpoint, &p)
	var status *httputil.StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotFound {
		return Person{}, fmt.Errorf("graph: %w: user %s", ErrNotFound, id)
	}
	return p, err
}

// listAll pages a Graph collection from first, handing each page to visit
// until visit returns false or the listing ends. A next link is followed only
// while it stays on the Graph address, since the request carries the bearer token.
// When last is set, each request waits until the pace has passed since the one
// before it.
func listAll[T any](ctx context.Context, c *Client, first string, retries int, last *time.Time,
	visit func(listPage[T]) bool,
) error {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return fmt.Errorf("graph: base url: %w", err)
	}
	next := first
	for pages := 0; next != ""; pages++ {
		if pages >= maxListPages {
			return fmt.Errorf("graph: %w: still paging after %d pages", ErrPagination, pages)
		}
		if err := checkNextLink(base, next); err != nil {
			return err
		}
		if last != nil {
			if err := c.wait(ctx, last); err != nil {
				return err
			}
		}
		var p listPage[T]
		if err := c.get(ctx, next, retries, &p, "Prefer", preferUnknownEnums); err != nil {
			return err
		}
		if !visit(p) {
			return nil
		}
		next = p.NextLink
	}
	return nil
}

// checkNextLink refuses a link that leaves the Graph host or its scheme, so the
// token never goes to another server or over plain HTTP.
func checkNextLink(base *url.URL, link string) error {
	u, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("graph: %w: next link is not a URL, so the token is not sent", ErrPagination)
	}
	if u.Host != base.Host {
		return fmt.Errorf("graph: %w: next link points at %s, where the token must not be sent",
			ErrPagination, u.Host)
	}
	if u.Scheme != base.Scheme {
		return fmt.Errorf("graph: %w: next link uses %q and not %q, so the token is not sent",
			ErrPagination, u.Scheme, base.Scheme)
	}
	return nil
}

// wait holds until the pace has passed since *last, then marks now as the
// latest request.
func (c *Client) wait(ctx context.Context, last *time.Time) error {
	if c.pace > 0 && !last.IsZero() {
		if d := c.pace - c.now().Sub(*last); d > 0 {
			if err := c.sleep(ctx, d); err != nil {
				return err
			}
		}
	}
	*last = c.now()
	return nil
}
