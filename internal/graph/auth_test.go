package graph

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/fakeapi"
)

// testRedirect is the loopback redirect the command line registers.
const testRedirect = "http://localhost:53682/"

// testClock is a settable clock for refresher tests.
type testClock struct {
	// mu guards now.
	mu sync.Mutex
	// now is the current time.
	now time.Time
}

// Now returns the current time.
func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward by d.
func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// newTestSignIn starts a fake identity platform and returns a SignIn against it.
func newTestSignIn(t *testing.T, fake *fakeapi.Graph, opts ...SignInOption) (*SignIn, *httptest.Server) {
	t.Helper()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	all := append([]SignInOption{WithAuthority(srv.URL), WithSignInHTTPClient(srv.Client())}, opts...)
	s, err := NewSignIn("tenant-1", "client-1", all...)
	if err != nil {
		t.Fatalf("NewSignIn: %v", err)
	}
	return s, srv
}

// testAuthorize follows the authorize URL the way a browser would, and returns
// the code and state the redirect carries.
func testAuthorize(t *testing.T, srv *httptest.Server, authURL string) (code, state string) {
	t.Helper()
	client := *srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, authURL, nil)
	if err != nil {
		t.Fatalf("build authorize request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if e := loc.Query().Get("error"); e != "" {
		t.Fatalf("authorize refused: %s %s", e, loc.Query().Get("error_description"))
	}
	return loc.Query().Get("code"), loc.Query().Get("state")
}

// testSignedIn runs the whole sign-in against the fake and returns its tokens.
func testSignedIn(t *testing.T, s *SignIn, srv *httptest.Server) Tokens {
	t.Helper()
	authURL, state, verifier, err := s.AuthorizeURL(testRedirect)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	code, gotState := testAuthorize(t, srv, authURL)
	if gotState != state {
		t.Fatalf("state = %q, want %q", gotState, state)
	}
	tokens, err := s.Exchange(context.Background(), code, verifier, testRedirect)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	return tokens
}

// TestNewSignInValidates verifies a tenant or client id that could rewrite the
// authority URL is refused.
func TestNewSignInValidates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Tenant   string
		ClientID string
		Want     error
	}{{ // Test 0: A directory id and an application id.
		Tenant: "9f1c2b7e-0000-4000-8000-000000000001", ClientID: "11111111-2222-3333-4444-555555555555",
	}, { // Test 1: A verified domain as the tenant.
		Tenant: "contoso.onmicrosoft.com", ClientID: "abc",
	}, { // Test 2: An empty tenant.
		Tenant: "", ClientID: "abc", Want: ErrSignIn,
	}, { // Test 3: A tenant carrying a path.
		Tenant: "contoso/../evil", ClientID: "abc", Want: ErrSignIn,
	}, { // Test 4: An empty client id.
		Tenant: "contoso", ClientID: "  ", Want: ErrSignIn,
	}, { // Test 5: A client id carrying a query.
		Tenant: "contoso", ClientID: "abc&scope=x", Want: ErrSignIn,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, err := NewSignIn(test.Tenant, test.ClientID)
			if !errors.Is(err, test.Want) {
				t.Errorf("err = %v, want %v", err, test.Want)
			}
		})
	}
}

// TestCallback verifies the answer a sign-in brings back gives its code only
// when it carries the sign-in's state, and that a refusal names Microsoft's
// error and AADSTS code and nothing else from the description.
func TestCallback(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Query    url.Values
		State    string
		WantCode string
		WantText string
		Want     error
	}{{ // Test 0: The state and a code.
		Query: url.Values{"state": {"s-1"}, "code": {"c-1"}}, State: "s-1", WantCode: "c-1",
	}, { // Test 1: Another state.
		Query: url.Values{"state": {"forged"}, "code": {"c-1"}}, State: "s-1",
		WantText: "the answer did not carry this sign-in's state", Want: ErrSignIn,
	}, { // Test 2: No state on the answer.
		Query: url.Values{"code": {"c-1"}}, State: "s-1",
		WantText: "the answer did not carry this sign-in's state", Want: ErrSignIn,
	}, { // Test 3: No state was drawn, so nothing matches it, not even an empty one.
		Query: url.Values{"code": {"c-1"}}, State: "",
		WantText: "the answer did not carry this sign-in's state", Want: ErrSignIn,
	}, { // Test 4: Microsoft's refusal with a description that holds more than the code.
		Query: url.Values{"state": {"s-1"}, "error": {"access_denied"},
			"error_description": {"AADSTS65004: User declined to consent. Trace ID: 1"}},
		State: "s-1", WantText: "access_denied AADSTS65004", Want: ErrSignIn,
	}, { // Test 5: A refusal under another state is a wrong state first.
		Query: url.Values{"state": {"forged"}, "error": {"access_denied"}}, State: "s-1",
		WantText: "the answer did not carry this sign-in's state", Want: ErrSignIn,
	}, { // Test 6: The state and no code.
		Query: url.Values{"state": {"s-1"}}, State: "s-1",
		WantText: "the answer carried no code", Want: ErrSignIn,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			code, err := Callback(test.Query, test.State)
			if !errors.Is(err, test.Want) {
				t.Fatalf("err = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantCode, code); diff != "" {
				t.Errorf("code mismatch (-want +got):\n%s", diff)
			}
			if err != nil && !strings.HasSuffix(err.Error(), ErrSignIn.Error()+": "+test.WantText) {
				t.Errorf("err = %q, want it to end with %q", err, test.WantText)
			}
			if err != nil && strings.Contains(err.Error(), "Trace") {
				t.Errorf("err = %q carries the description past its code", err)
			}
		})
	}
}

// TestAuthorizeURL verifies the authorize URL names the tenant, the app, the
// redirect, the scope string, an S256 challenge of the returned verifier, and
// the account picker prompt, and that two calls draw different states and verifiers.
func TestAuthorizeURL(t *testing.T) {
	t.Parallel()
	s, err := NewSignIn("tenant-1", "client-1", WithAuthority("https://login.example/"))
	if err != nil {
		t.Fatalf("NewSignIn: %v", err)
	}
	first, state1, verifier1, err := s.AuthorizeURL(testRedirect)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	_, state2, verifier2, err := s.AuthorizeURL(testRedirect)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	u, err := url.Parse(first)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://login.example/tenant-1/oauth2/v2.0/authorize" {
		t.Errorf("endpoint = %q", got)
	}
	q := u.Query()
	want := map[string]string{
		"client_id":             "client-1",
		"response_type":         "code",
		"redirect_uri":          testRedirect,
		"response_mode":         "query",
		"scope":                 Scopes,
		"state":                 state1,
		"code_challenge":        Challenge(verifier1),
		"code_challenge_method": "S256",
		"prompt":                "select_account",
	}
	got := map[string]string{}
	for k := range q {
		got[k] = q.Get(k)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("query mismatch (-want +got):\n%s", diff)
	}
	if state1 == state2 || verifier1 == verifier2 {
		t.Error("two calls drew the same state or verifier")
	}
	if len(verifier1) < 43 {
		t.Errorf("verifier is %d characters, PKCE requires at least 43", len(verifier1))
	}
	if _, _, _, err := s.AuthorizeURL(""); !errors.Is(err, ErrSignIn) {
		t.Errorf("empty redirect err = %v, want ErrSignIn", err)
	}
}

// TestScopesNameNoChat verifies the scope string reads no chats and writes
// nothing, and that the check itself catches a scope that would.
func TestScopesNameNoChat(t *testing.T) {
	t.Parallel()
	forbidden := func(scopes string) []string {
		var bad []string
		for _, s := range strings.Fields(scopes) {
			if strings.HasPrefix(s, "Chat.") || strings.Contains(s, ".ReadWrite") ||
				strings.HasPrefix(s, "Mail.") || strings.HasSuffix(s, ".Send") {
				bad = append(bad, s)
			}
		}
		return bad
	}
	if bad := forbidden(Scopes); len(bad) != 0 {
		t.Errorf("Scopes holds %v", bad)
	}
	if bad := forbidden(Scopes + " Chat.Read"); len(bad) != 1 {
		t.Errorf("negative control: the check missed Chat.Read, found %v", bad)
	}
	if !strings.Contains(" "+Scopes+" ", " offline_access ") {
		t.Error("Scopes lacks offline_access, so no refresh token would be issued")
	}
}

// TestExchangeAndRefresh signs in against the fake, then lets a refresher renew
// the access token and save the rotated refresh token exactly once.
func TestExchangeAndRefresh(t *testing.T) {
	t.Parallel()
	clock := &testClock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	fake := &fakeapi.Graph{Tenant: "tenant-1", ClientID: "client-1"}
	s, srv := newTestSignIn(t, fake, WithClock(clock.Now))
	tokens := testSignedIn(t, s, srv)
	if tokens.Access == "" || tokens.Refresh == "" {
		t.Fatalf("exchange returned access %t refresh %t, want both", tokens.Access != "", tokens.Refresh != "")
	}
	if want := clock.Now().Add(time.Hour); !tokens.Expires.Equal(want) {
		t.Errorf("expires = %v, want %v", tokens.Expires, want)
	}

	var saved []string
	r := NewRefresher(s, tokens.Refresh, func(v string) error {
		saved = append(saved, v)
		return nil
	})
	ctx := context.Background()
	first, err := r.Token(ctx)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	again, err := r.Token(ctx)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if first != again {
		t.Error("a fresh access token was not reused")
	}
	if got := fake.Calls("/token"); got != 2 {
		t.Errorf("token calls = %d, want 2 (exchange and one refresh)", got)
	}
	if len(saved) != 1 || saved[0] == tokens.Refresh {
		t.Errorf("saved %d rotated tokens, want one new token", len(saved))
	}

	clock.Advance(56 * time.Minute)
	third, err := r.Token(ctx)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if third == first {
		t.Error("a token inside five minutes of expiry was not renewed")
	}
	if len(saved) != 2 {
		t.Errorf("saved %d rotated tokens after the renewal, want 2", len(saved))
	}
	if err := r.SaveErr(); err != nil {
		t.Errorf("SaveErr = %v, want nil", err)
	}
}

// TestRefreshRefused verifies a refused refresh or exchange reports ErrSignIn
// with the OAuth error and AADSTS code, and that the error text holds no token.
func TestRefreshRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Fake       *fakeapi.Graph
		Exchange   bool
		Token      string
		WantInText string
	}{{ // Test 0: A refresh token the service never issued.
		Token: "refresh-never-issued", WantInText: "invalid_grant AADSTS70000",
	}, { // Test 1: A tenant with no admin consent.
		Fake: &fakeapi.Graph{NoAdminConsent: true}, Exchange: true, WantInText: "invalid_grant AADSTS65001",
	}, { // Test 2: The wrong application id.
		Fake: &fakeapi.Graph{ClientID: "someone-else"}, Token: "refresh-x",
		WantInText: "unauthorized_client AADSTS700016",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := test.Fake
			if fake == nil {
				fake = &fakeapi.Graph{}
			}
			s, srv := newTestSignIn(t, fake)
			var err error
			if test.Exchange {
				authURL, _, verifier, aerr := s.AuthorizeURL(testRedirect)
				if aerr != nil {
					t.Fatalf("AuthorizeURL: %v", aerr)
				}
				code, _ := testAuthorize(t, srv, authURL)
				_, err = s.Exchange(context.Background(), code, verifier, testRedirect)
			} else {
				_, err = s.Refresh(context.Background(), test.Token)
			}
			if !errors.Is(err, ErrSignIn) {
				t.Fatalf("err = %v, want ErrSignIn", err)
			}
			if !strings.Contains(err.Error(), test.WantInText) {
				t.Errorf("err = %q, want it to hold %q", err, test.WantInText)
			}
			if test.Token != "" && strings.Contains(err.Error(), test.Token) {
				t.Errorf("err = %q leaks the refresh token", err)
			}
			if strings.Contains(err.Error(), "consented") || strings.Contains(err.Error(), "not valid") {
				t.Errorf("err = %q carries the description text, want the code only", err)
			}
		})
	}
}

// TestExchangeWrongVerifier verifies a code redeemed with another sign-in's
// verifier is refused, so a broken PKCE pair cannot pass.
func TestExchangeWrongVerifier(t *testing.T) {
	t.Parallel()
	s, srv := newTestSignIn(t, &fakeapi.Graph{})
	authURL, _, _, err := s.AuthorizeURL(testRedirect)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	_, _, otherVerifier, err := s.AuthorizeURL(testRedirect)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	code, _ := testAuthorize(t, srv, authURL)
	_, err = s.Exchange(context.Background(), code, otherVerifier, testRedirect)
	if !errors.Is(err, ErrSignIn) || !strings.Contains(err.Error(), "AADSTS501481") {
		t.Errorf("err = %v, want ErrSignIn with AADSTS501481", err)
	}
	if _, err := s.Exchange(context.Background(), "", "v", testRedirect); !errors.Is(err, ErrSignIn) {
		t.Errorf("empty code err = %v, want ErrSignIn", err)
	}
	if _, err := s.Refresh(context.Background(), ""); !errors.Is(err, ErrSignIn) {
		t.Errorf("empty refresh err = %v, want ErrSignIn", err)
	}
}

// TestTokenEndpointBadBodies verifies a failure body that is not an OAuth error,
// and a success with no access token, both report ErrSignIn.
func TestTokenEndpointBadBodies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Status int
		Body   string
	}{{ // Test 0: A gateway page instead of JSON.
		Status: http.StatusBadGateway, Body: "<html>bad gateway</html>",
	}, { // Test 1: A success with no access token.
		Status: http.StatusOK, Body: `{"token_type":"Bearer","expires_in":3600}`,
	}, { // Test 2: A success that is not JSON.
		Status: http.StatusOK, Body: "not json",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.Status)
				_, _ = w.Write([]byte(test.Body))
			}))
			t.Cleanup(srv.Close)
			s, err := NewSignIn("t", "c", WithAuthority(srv.URL), WithSignInHTTPClient(srv.Client()))
			if err != nil {
				t.Fatalf("NewSignIn: %v", err)
			}
			if _, err := s.Refresh(context.Background(), "r"); !errors.Is(err, ErrSignIn) {
				t.Errorf("err = %v, want ErrSignIn", err)
			}
		})
	}
}

// TestSaveFailureDoesNotFailRun verifies a refresher whose save fails still
// returns the access token and reports the failure through SaveErr.
func TestSaveFailureDoesNotFailRun(t *testing.T) {
	t.Parallel()
	s, srv := newTestSignIn(t, &fakeapi.Graph{})
	tokens := testSignedIn(t, s, srv)
	errKeychain := errors.New("keychain locked")
	r := NewRefresher(s, tokens.Refresh, func(string) error { return errKeychain })
	tok, err := r.Token(context.Background())
	if err != nil || tok == "" {
		t.Fatalf("Token = %q, %v, want a token and no error", tok, err)
	}
	if err := r.SaveErr(); !errors.Is(err, errKeychain) {
		t.Errorf("SaveErr = %v, want the keychain failure", err)
	}
}

// TestNewRefresherPanics verifies a refresher with no sign-in or no refresh
// token is a developer error.
func TestNewRefresherPanics(t *testing.T) {
	t.Parallel()
	s, err := NewSignIn("t", "c")
	if err != nil {
		t.Fatalf("NewSignIn: %v", err)
	}
	tests := []struct {
		SignIn  *SignIn
		Refresh string
	}{{ // Test 0: No sign-in.
		Refresh: "r",
	}, { // Test 1: No refresh token.
		SignIn: s,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Error("NewRefresher did not panic")
				}
			}()
			NewRefresher(test.SignIn, test.Refresh, nil)
		})
	}
}

// TestTokensStringHidesValues verifies printing Tokens shows no token.
func TestTokensStringHidesValues(t *testing.T) {
	t.Parallel()
	tok := Tokens{Access: "secret-access", Refresh: "secret-refresh", Expires: time.Unix(0, 0).UTC()}
	for _, got := range []string{fmt.Sprint(tok), fmt.Sprintf("%v", tok), fmt.Sprintf("%+v", tok)} {
		if strings.Contains(got, "secret") {
			t.Errorf("printed %q", got)
		}
	}
}

// TestClientAsksTokenSource verifies a client built on a TokenSource sends the
// token it supplies, and surfaces a failure to get one without calling Graph.
func TestClientAsksTokenSource(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	t.Cleanup(srv.Close)
	ok := NewWithTokens(TokenSourceFunc(func(context.Context) (string, error) { return "minted", nil }),
		WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	if err := ok.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	mu.Lock()
	if diff := cmp.Diff([]string{"Bearer minted"}, auths); diff != "" {
		t.Errorf("Authorization mismatch (-want +got):\n%s", diff)
	}
	mu.Unlock()
	failed := NewWithTokens(TokenSourceFunc(func(context.Context) (string, error) {
		return "", fmt.Errorf("graph: %w: refresh refused", ErrSignIn)
	}), WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	if err := failed.Ping(context.Background()); !errors.Is(err, ErrSignIn) {
		t.Errorf("Ping err = %v, want ErrSignIn", err)
	}
	mu.Lock()
	if len(auths) != 1 {
		t.Errorf("Graph was called %d times, want once (no call without a token)", len(auths))
	}
	mu.Unlock()
	defer func() {
		if recover() == nil {
			t.Error("NewWithTokens(nil) did not panic")
		}
	}()
	NewWithTokens(nil)
}
