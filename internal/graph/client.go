package graph

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/httputil"
)

const (
	// defaultBaseURL is the public Microsoft Graph root. A sovereign or national
	// cloud tenant overrides it with WithBaseURL.
	defaultBaseURL = "https://graph.microsoft.com"
	// apiTimeout bounds one HTTP exchange so a hung server cannot stall a run.
	apiTimeout = 60 * time.Second
)

// User is a directory user with the reporting line, the manager reference no
// code crawl can supply.
type User struct {
	// ID is the stable directory object id.
	ID string `json:"id"`
	// DisplayName is the person's name.
	DisplayName string `json:"displayName"`
	// Mail is the primary email, when set.
	Mail string `json:"mail"`
	// UserPrincipalName is the sign-in name, used as email when Mail is empty.
	UserPrincipalName string `json:"userPrincipalName"`
	// JobTitle is the person's title.
	JobTitle string `json:"jobTitle"`
	// Department is the person's department, used as the team.
	Department string `json:"department"`
	// Manager is the expanded manager reference, nil for an org root.
	Manager *struct {
		Mail              string `json:"mail"`
		UserPrincipalName string `json:"userPrincipalName"`
	} `json:"manager"`
}

// Email returns the user's best email: the primary mail, else the sign-in name.
func (u User) Email() string {
	if u.Mail != "" {
		return u.Mail
	}
	return u.UserPrincipalName
}

// ManagerEmail returns the manager's best email, or empty for an org root.
func (u User) ManagerEmail() string {
	if u.Manager == nil {
		return ""
	}
	if u.Manager.Mail != "" {
		return u.Manager.Mail
	}
	return u.Manager.UserPrincipalName
}

// Client reads users from Microsoft Graph.
type Client struct {
	// tokens supplies the bearer token; it is never serialized or logged.
	tokens TokenSource
	// baseURL is the Graph root, overridable for a sovereign cloud or tests.
	baseURL string
	// http performs requests.
	http httputil.Doer
	// maxRetries bounds retries on HTTP 429.
	maxRetries int
	// messageRetries bounds retries on HTTP 429 for message and reply calls.
	messageRetries int
	// pace is the least time between two requests for one channel's messages.
	pace time.Duration
	// now reads the clock.
	now func() time.Time
	// sleep waits, or returns early when the context ends.
	sleep func(context.Context, time.Duration) error
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient sets the HTTP doer, for tests.
func WithHTTPClient(d httputil.Doer) Option {
	return func(c *Client) {
		if d != nil {
			c.http = d
		}
	}
}

// WithBaseURL overrides the Graph root, for a sovereign or national cloud.
func WithBaseURL(u string) Option {
	return func(c *Client) {
		if u != "" {
			c.baseURL = strings.TrimRight(u, "/")
		}
	}
}

// New returns a Client for a fixed token. It panics on an empty token; callers
// validate token presence before constructing the client.
func New(token string, opts ...Option) *Client {
	if token == "" {
		panic("graph: New requires a non-empty token")
	}
	return NewWithTokens(TokenSourceFunc(func(context.Context) (string, error) {
		return token, nil
	}), opts...)
}

// NewWithTokens returns a Client that asks src for a token on every request, so
// a sign-in can renew it mid-run. It panics on a nil src.
func NewWithTokens(src TokenSource, opts ...Option) *Client {
	if src == nil {
		panic("graph: NewWithTokens requires a TokenSource")
	}
	c := &Client{
		tokens:         src,
		baseURL:        defaultBaseURL,
		http:           httputil.NewClient(apiTimeout),
		maxRetries:     3,
		messageRetries: defaultMessageRetries,
		pace:           defaultPace,
		now:            time.Now,
		sleep:          httputil.Sleep,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Users lists every user with their manager, following pagination. A link
// that leaves the Graph host, or a chain that never ends, fails the read with
// ErrPagination rather than quietly returning part of the directory.
func (c *Client) Users(ctx context.Context) ([]User, error) {
	params := url.Values{}
	params.Set("$select", "id,displayName,mail,userPrincipalName,jobTitle,department")
	params.Set("$expand", "manager($select=mail,userPrincipalName)")
	params.Set("$top", "100")
	var users []User
	err := listAll(ctx, c, c.baseURL+"/v1.0/users?"+params.Encode(), c.maxRetries, nil,
		func(p listPage[User]) bool {
			users = append(users, p.Value...)
			return true
		})
	if err != nil {
		return nil, err
	}
	return users, nil
}

// Ping reads a single user to confirm the token and endpoint work.
func (c *Client) Ping(ctx context.Context) error {
	var p listPage[User]
	return c.getURL(ctx, c.baseURL+"/v1.0/users?$top=1", &p)
}

// getURL performs one GET against a full URL and decodes the body into out. It
// takes a full URL so a Graph nextLink is followed as-is. Extra headers come as
// pairs of name then value.
func (c *Client) getURL(ctx context.Context, endpoint string, out any, headers ...string) error {
	return c.get(ctx, endpoint, c.maxRetries, out, headers...)
}

// get performs one GET with a retry budget of retries on HTTP 429.
func (c *Client) get(ctx context.Context, endpoint string, retries int, out any, headers ...string) error {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return err
	}
	all := append([]string{"Authorization", "Bearer " + token, "Accept", "application/json"}, headers...)
	return failure(httputil.GetJSON(ctx, c.http, retries, endpoint, out, all...))
}

// failure names this package in an error from a shared helper, and maps it onto
// the sentinels callers match against.
func failure(err error) error {
	var status *httputil.StatusError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, httputil.ErrRateLimited):
		return fmt.Errorf("graph: %w", ErrRateLimited)
	case errors.As(err, &status):
		return fmt.Errorf("graph: %w: %w", ErrStatus, status)
	default:
		return fmt.Errorf("graph: %w", err)
	}
}
