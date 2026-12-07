package fakeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// testGraphRedirect is the redirect URI the fake sign-in tests use.
const testGraphRedirect = "http://localhost:1/"

// testGraphAuthorize calls the fake's authorize endpoint and returns the
// redirect's query.
func testGraphAuthorize(t *testing.T, srv *httptest.Server, q url.Values) url.Values {
	t.Helper()
	client := *srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		srv.URL+"/tenant-1/oauth2/v2.0/authorize?"+q.Encode(), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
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
	return loc.Query()
}

// testGraphToken posts form to the fake's token endpoint and returns the status
// and decoded body.
func testGraphToken(t *testing.T, srv *httptest.Server, form url.Values) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		srv.URL+"/tenant-1/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.StatusCode, body
}

// testGraphCode runs authorize with a challenge for verifier and scope, and
// returns the code.
func testGraphCode(t *testing.T, srv *httptest.Server, verifier, scope string) string {
	t.Helper()
	back := testGraphAuthorize(t, srv, url.Values{
		"client_id": {"client-1"}, "response_type": {"code"}, "redirect_uri": {testGraphRedirect},
		"scope": {scope}, "state": {"s1"}, "code_challenge": {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	})
	if back.Get("state") != "s1" {
		t.Fatalf("state = %q, want s1", back.Get("state"))
	}
	if back.Get("code") == "" {
		t.Fatalf("no code: %s %s", back.Get("error"), back.Get("error_description"))
	}
	return back.Get("code")
}

// testGraphExchange is the form that redeems code with verifier.
func testGraphExchange(code, verifier string) url.Values {
	return url.Values{
		"client_id": {"client-1"}, "grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {testGraphRedirect}, "code_verifier": {verifier},
	}
}

// TestGraphExchangeRefusals verifies the fake refuses each exchange the real
// service would: a wrong verifier, a secret from a public client, a reused
// code, a changed redirect, and a tenant with no admin consent.
func TestGraphExchangeRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Fake       *Graph
		Tamper     func(form url.Values)
		Reuse      bool
		WantStatus int
		WantError  string
		WantCode   string
	}{{ // Test 0: The matching verifier is accepted.
		WantStatus: http.StatusOK,
	}, { // Test 1: Another verifier is refused.
		Tamper:     func(f url.Values) { f.Set("code_verifier", "another-verifier-of-enough-length-to-pass-1234") },
		WantStatus: http.StatusBadRequest, WantError: "invalid_grant", WantCode: "AADSTS501481",
	}, { // Test 2: No verifier is refused.
		Tamper:     func(f url.Values) { f.Del("code_verifier") },
		WantStatus: http.StatusBadRequest, WantError: "invalid_grant", WantCode: "AADSTS501481",
	}, { // Test 3: A secret from a public client is refused.
		Tamper:     func(f url.Values) { f.Set("client_secret", "s") },
		WantStatus: http.StatusUnauthorized, WantError: "invalid_client", WantCode: "AADSTS700025",
	}, { // Test 4: A code redeemed twice is refused the second time.
		Reuse:      true,
		WantStatus: http.StatusBadRequest, WantError: "invalid_grant", WantCode: "AADSTS70000",
	}, { // Test 5: A redirect that differs from the authorize request is refused.
		Tamper:     func(f url.Values) { f.Set("redirect_uri", "http://localhost:2/") },
		WantStatus: http.StatusBadRequest, WantError: "invalid_grant", WantCode: "AADSTS70000",
	}, { // Test 6: No admin consent.
		Fake:       &Graph{NoAdminConsent: true},
		WantStatus: http.StatusBadRequest, WantError: "invalid_grant", WantCode: "AADSTS65001",
	}, { // Test 7: A token request naming another application.
		Fake:       &Graph{ClientID: "client-1"},
		Tamper:     func(f url.Values) { f.Set("client_id", "client-2") },
		WantStatus: http.StatusBadRequest, WantError: "unauthorized_client", WantCode: "AADSTS700016",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := test.Fake
			if fake == nil {
				fake = &Graph{}
			}
			srv := fake.Server()
			t.Cleanup(srv.Close)
			const verifier = "verifier-0123456789-0123456789-0123456789-abc"
			code := testGraphCode(t, srv, verifier, "offline_access User.Read")
			form := testGraphExchange(code, verifier)
			if test.Tamper != nil {
				test.Tamper(form)
			}
			if test.Reuse {
				if status, _ := testGraphToken(t, srv, form); status != http.StatusOK {
					t.Fatalf("first redeem status = %d, want 200", status)
				}
			}
			status, body := testGraphToken(t, srv, form)
			if status != test.WantStatus {
				t.Errorf("status = %d, want %d (%v)", status, test.WantStatus, body)
			}
			if test.WantError == "" {
				return
			}
			if body["error"] != test.WantError {
				t.Errorf("error = %v, want %s", body["error"], test.WantError)
			}
			if d, _ := body["error_description"].(string); !strings.HasPrefix(d, test.WantCode+":") {
				t.Errorf("description = %q, want it led by %s", d, test.WantCode)
			}
		})
	}
}

// TestGraphAuthorizeRequiresS256 verifies the fake withholds a code from a
// sign-in that sends no S256 challenge.
func TestGraphAuthorizeRequiresS256(t *testing.T) {
	t.Parallel()
	srv := (&Graph{}).Server()
	t.Cleanup(srv.Close)
	tests := []struct {
		Method    string
		Challenge string
	}{{ // Test 0: The plain method.
		Method: "plain", Challenge: "abc",
	}, { // Test 1: No challenge at all.
		Method: "S256",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			back := testGraphAuthorize(t, srv, url.Values{
				"client_id": {"c"}, "response_type": {"code"}, "redirect_uri": {testGraphRedirect},
				"state": {"s"}, "code_challenge": {test.Challenge}, "code_challenge_method": {test.Method},
			})
			if back.Get("code") != "" || back.Get("error") != "invalid_request" {
				t.Errorf("redirect = %v, want invalid_request and no code", back)
			}
			if back.Get("state") != "s" {
				t.Errorf("state = %q, want it echoed on an error", back.Get("state"))
			}
		})
	}
}

// TestGraphRefreshRotates verifies each refresh issues a new refresh token, a
// token the fake never issued is refused, and no refresh token is issued to a
// sign-in that did not ask for offline_access.
func TestGraphRefreshRotates(t *testing.T) {
	t.Parallel()
	fake := &Graph{}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	const verifier = "verifier-0123456789-0123456789-0123456789-abc"
	_, body := testGraphToken(t, srv, testGraphExchange(testGraphCode(t, srv, verifier, "offline_access User.Read"),
		verifier))
	first, _ := body["refresh_token"].(string)
	if first == "" {
		t.Fatal("no refresh token for a sign-in with offline_access")
	}
	if body["scope"] != "User.Read" {
		t.Errorf("scope = %v, want User.Read with offline_access left out", body["scope"])
	}
	refresh := func(token string) (int, map[string]any) {
		return testGraphToken(t, srv, url.Values{
			"client_id": {"client-1"}, "grant_type": {"refresh_token"}, "refresh_token": {token},
		})
	}
	status, body := refresh(first)
	second, _ := body["refresh_token"].(string)
	if status != http.StatusOK || second == "" || second == first {
		t.Errorf("refresh status %d gave %q, want a new token", status, second)
	}
	if status, body := refresh("refresh-never-issued"); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("unknown refresh = %d %v, want 400 invalid_grant", status, body)
	}
	_, body = testGraphToken(t, srv, testGraphExchange(testGraphCode(t, srv, verifier, "User.Read"), verifier))
	if _, ok := body["refresh_token"]; ok {
		t.Error("a refresh token was issued without offline_access")
	}
	if got := fake.Calls("/token"); got != 4 {
		t.Errorf("token calls = %d, want 4", got)
	}
}
