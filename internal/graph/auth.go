package graph

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// Scopes is the delegated permission set a Microsoft Teams sign-in asks for,
// written in this one place. It reads teams, channels, channel messages, and
// basic profiles, and holds nothing that reads chats or writes anything.
const Scopes = "offline_access User.Read Team.ReadBasic.All Channel.ReadBasic.All " +
	"ChannelMessage.Read.All User.ReadBasic.All"

const (
	// defaultAuthority is the public Microsoft identity platform root.
	defaultAuthority = "https://login.microsoftonline.com"
	// refreshMargin is how long before expiry a cached access token counts as stale.
	refreshMargin = 5 * time.Minute
	// signInRetries bounds retries on HTTP 429 from the token endpoint.
	signInRetries = 3
)

// tenantPattern matches a directory id or a verified domain, the two forms a
// tenant takes in the authority path. Anything else could rewrite the URL.
var tenantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// aadstsPattern matches the code that leads a Microsoft sign-in error description.
var aadstsPattern = regexp.MustCompile(`^AADSTS\d+`)

// TokenSource supplies a bearer token for one Graph request.
type TokenSource interface {
	// Token returns a current access token.
	Token(ctx context.Context) (string, error)
}

// TokenSourceFunc adapts a function to a TokenSource.
type TokenSourceFunc func(ctx context.Context) (string, error)

// Token calls f.
func (f TokenSourceFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

// Tokens is what one token exchange or refresh returns.
type Tokens struct {
	// Access is the bearer token for Graph calls.
	Access string `json:"-"`
	// Refresh is the token that mints the next access token.
	Refresh string `json:"-"`
	// Expires is when Access stops working.
	Expires time.Time `json:"expires"`
}

// String describes the tokens without their values, so a stray print leaks nothing.
func (t Tokens) String() string {
	return fmt.Sprintf("tokens(expires %s)", t.Expires.Format(time.RFC3339))
}

// SignIn runs the authorization code flow with PKCE for a public client: the
// customer's own app registration, with no secret anywhere.
type SignIn struct {
	// authority is the identity platform root.
	authority string
	// tenant is the directory id or domain the app is registered in.
	tenant string
	// clientID is the app registration's application id.
	clientID string
	// http performs requests.
	http httputil.Doer
	// now reads the clock.
	now func() time.Time
}

// SignInOption configures a SignIn.
type SignInOption func(*SignIn)

// WithAuthority overrides the identity platform root, for a national cloud or tests.
func WithAuthority(u string) SignInOption {
	return func(s *SignIn) {
		if u != "" {
			s.authority = strings.TrimRight(u, "/")
		}
	}
}

// WithSignInHTTPClient sets the HTTP doer, for tests.
func WithSignInHTTPClient(d httputil.Doer) SignInOption {
	return func(s *SignIn) {
		if d != nil {
			s.http = d
		}
	}
}

// WithClock sets the clock, for tests.
func WithClock(now func() time.Time) SignInOption {
	return func(s *SignIn) {
		if now != nil {
			s.now = now
		}
	}
}

// NewSignIn returns a SignIn for the app registration clientID in tenant. Both
// come from the person setting up the source, so a bad value is an error.
func NewSignIn(tenant, clientID string, opts ...SignInOption) (*SignIn, error) {
	tenant = strings.TrimSpace(tenant)
	clientID = strings.TrimSpace(clientID)
	if !tenantPattern.MatchString(tenant) {
		return nil, fmt.Errorf("graph: %w: tenant must be a directory id or domain", ErrSignIn)
	}
	if clientID == "" || strings.ContainsAny(clientID, "/?#&= ") {
		return nil, fmt.Errorf("graph: %w: client id must be the application id", ErrSignIn)
	}
	s := &SignIn{
		authority: defaultAuthority,
		tenant:    tenant,
		clientID:  clientID,
		http:      httputil.NewClient(apiTimeout),
		now:       time.Now,
	}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// endpoint returns the URL of one OAuth endpoint for the tenant.
func (s *SignIn) endpoint(name string) string {
	return s.authority + "/" + s.tenant + "/oauth2/v2.0/" + name
}

// AuthorizeURL returns the URL to open in a browser, the state to check on the
// way back, and the verifier the exchange must send. Each call draws a fresh
// state and verifier. The page always asks which account to use, so a browser
// already signed in to another Microsoft account cannot pick it silently.
func (s *SignIn) AuthorizeURL(redirect string) (authURL, state, verifier string, err error) {
	if redirect == "" {
		return "", "", "", fmt.Errorf("graph: %w: redirect required", ErrSignIn)
	}
	if state, err = randomToken(16); err != nil {
		return "", "", "", err
	}
	if verifier, err = randomToken(32); err != nil {
		return "", "", "", err
	}
	q := url.Values{}
	q.Set("client_id", s.clientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("response_mode", "query")
	q.Set("scope", Scopes)
	q.Set("state", state)
	q.Set("code_challenge", Challenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("prompt", "select_account")
	return s.endpoint("authorize") + "?" + q.Encode(), state, verifier, nil
}

// Callback reads the query the sign-in brought back to the redirect URI and
// returns its code. The query must carry state, the value AuthorizeURL drew,
// and then either a code or Microsoft's refusal. A refusal is named by its
// OAuth error and AADSTS code and nothing else from the description.
func Callback(q url.Values, state string) (string, error) {
	got := q.Get("state")
	switch {
	case state == "" || subtle.ConstantTimeCompare([]byte(got), []byte(state)) != 1:
		return "", fmt.Errorf("graph: %w: the answer did not carry this sign-in's state", ErrSignIn)
	case q.Get("error") != "":
		code := aadstsPattern.FindString(q.Get("error_description"))
		return "", fmt.Errorf("graph: %w: %s", ErrSignIn, strings.TrimSpace(q.Get("error")+" "+code))
	case q.Get("code") == "":
		return "", fmt.Errorf("graph: %w: the answer carried no code", ErrSignIn)
	default:
		return q.Get("code"), nil
	}
}

// Exchange trades the authorization code for tokens, proving the sign-in with
// the verifier. A public client sends no secret.
func (s *SignIn) Exchange(ctx context.Context, code, verifier, redirect string) (Tokens, error) {
	if code == "" || verifier == "" {
		return Tokens{}, fmt.Errorf("graph: %w: code and verifier required", ErrSignIn)
	}
	form := url.Values{}
	form.Set("client_id", s.clientID)
	form.Set("grant_type", "authorization_code")
	form.Set("scope", Scopes)
	form.Set("code", code)
	form.Set("redirect_uri", redirect)
	form.Set("code_verifier", verifier)
	return s.token(ctx, form)
}

// Refresh trades a refresh token for new tokens. Microsoft rotates the refresh
// token on every use, so the caller keeps the one returned.
func (s *SignIn) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	if refreshToken == "" {
		return Tokens{}, fmt.Errorf("graph: %w: no refresh token", ErrSignIn)
	}
	form := url.Values{}
	form.Set("client_id", s.clientID)
	form.Set("grant_type", "refresh_token")
	form.Set("scope", Scopes)
	form.Set("refresh_token", refreshToken)
	return s.token(ctx, form)
}

// tokenResponse is the token endpoint's answer, success or failure.
type tokenResponse struct {
	// AccessToken is the bearer token.
	AccessToken string `json:"access_token"`
	// RefreshToken is the rotated refresh token.
	RefreshToken string `json:"refresh_token"`
	// ExpiresIn is the access token's lifetime in seconds.
	ExpiresIn int `json:"expires_in"`
	// Error is the OAuth error value on failure.
	Error string `json:"error"`
	// Description is the error description, led by an AADSTS code.
	Description string `json:"error_description"`
}

// token posts form to the token endpoint and reads the answer. A failure names
// the OAuth error and its AADSTS code and nothing else from the body, so no
// token or request detail reaches a log.
func (s *SignIn) token(ctx context.Context, form url.Values) (Tokens, error) {
	body := form.Encode()
	build := func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint("token"),
			strings.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("new request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		return req, nil
	}
	resp, raw, err := httputil.Do(ctx, s.http, signInRetries, nil, build)
	if err != nil {
		return Tokens{}, failure(err)
	}
	var tr tokenResponse
	decodeErr := json.Unmarshal(raw, &tr)
	if resp.StatusCode != http.StatusOK {
		if decodeErr != nil || tr.Error == "" {
			return Tokens{}, fmt.Errorf("graph: %w: %w", ErrSignIn, &httputil.StatusError{Code: resp.StatusCode})
		}
		code := aadstsPattern.FindString(tr.Description)
		return Tokens{}, fmt.Errorf("graph: %w: %s", ErrSignIn, strings.TrimSpace(tr.Error+" "+code))
	}
	if decodeErr != nil {
		return Tokens{}, fmt.Errorf("graph: %w: decode token response", ErrSignIn)
	}
	if tr.AccessToken == "" {
		return Tokens{}, fmt.Errorf("graph: %w: no access token in the response", ErrSignIn)
	}
	return Tokens{
		Access:  tr.AccessToken,
		Refresh: tr.RefreshToken,
		Expires: s.now().Add(time.Duration(tr.ExpiresIn) * time.Second),
	}, nil
}

// Refresher is a TokenSource that keeps an access token current from a refresh
// token, and hands each rotated refresh token to a save function.
type Refresher struct {
	// signIn performs the refresh.
	signIn *SignIn
	// save stores a rotated refresh token; nil keeps it in memory only.
	save func(string) error
	// mu guards the fields below.
	mu sync.Mutex
	// refresh is the current refresh token.
	refresh string
	// access is the cached access token.
	access string
	// expires is when access stops working.
	expires time.Time
	// saveErr is the last failure to store a rotated refresh token.
	saveErr error
}

// NewRefresher returns a Refresher starting from refresh. It panics on a nil
// SignIn or an empty refresh token, which callers check before building one.
func NewRefresher(s *SignIn, refresh string, save func(string) error) *Refresher {
	if s == nil {
		panic("graph: NewRefresher requires a SignIn")
	}
	if refresh == "" {
		panic("graph: NewRefresher requires a refresh token")
	}
	return &Refresher{signIn: s, refresh: refresh, save: save}
}

// Token returns the cached access token, refreshing it when it is within five
// minutes of expiry. A rotated refresh token is saved. A failed save does not
// fail the call: the run goes on, and SaveErr reports it.
func (r *Refresher) Token(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.access != "" && r.signIn.now().Add(refreshMargin).Before(r.expires) {
		return r.access, nil
	}
	t, err := r.signIn.Refresh(ctx, r.refresh)
	if err != nil {
		return "", err
	}
	r.access, r.expires = t.Access, t.Expires
	if t.Refresh != "" && t.Refresh != r.refresh {
		r.refresh = t.Refresh
		if r.save != nil {
			if err := r.save(t.Refresh); err != nil {
				r.saveErr = fmt.Errorf("graph: save the renewed sign-in: %w", err)
			}
		}
	}
	return r.access, nil
}

// SaveErr returns the last failure to store a rotated refresh token, or nil.
func (r *Refresher) SaveErr() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveErr
}

// Challenge returns the S256 PKCE challenge for verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// randomToken returns n random bytes as unpadded base64url.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("graph: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
