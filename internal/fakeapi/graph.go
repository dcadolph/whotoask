package fakeapi

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// graphTokenLife is the lifetime in seconds of every access token the fake issues.
const graphTokenLife = 3600

// graphCode is one authorization code waiting to be exchanged.
type graphCode struct {
	// challenge is the PKCE challenge sent to the authorize endpoint.
	challenge string
	// redirect is the redirect URI the code was issued for.
	redirect string
	// scope is the scope string the sign-in asked for.
	scope string
}

// Graph is a fake Microsoft identity platform and Graph host. It refuses what
// the real service would: a token exchange without the matching PKCE verifier,
// a secret sent by a public client, a refresh token it never issued, and a
// sign-in no admin has consented to.
type Graph struct {
	// Tenant is the directory id the authority path must name; empty accepts any.
	Tenant string
	// ClientID is the application id the sign-in must name; empty accepts any.
	ClientID string
	// NoAdminConsent answers every code exchange with invalid_grant and
	// AADSTS65001, as a tenant does before an admin grants consent.
	NoAdminConsent bool
	// mu guards the fields below.
	mu sync.Mutex
	// calls counts requests per path.
	calls map[string]int
	// codes holds issued, unused authorization codes.
	codes map[string]graphCode
	// access maps each issued access token to its scope string.
	access map[string]string
	// refresh maps each issued refresh token to its scope string.
	refresh map[string]string
	// seq numbers issued codes and tokens.
	seq int
}

// Calls returns how many requests reached path, such as "/token".
func (g *Graph) Calls(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls[path]
}

// Server starts the fake. The authority and the Graph root are both its URL.
// The caller closes it.
func (g *Graph) Server() *httptest.Server {
	g.calls = map[string]int{}
	g.codes = map[string]graphCode{}
	g.access = map[string]string{}
	g.refresh = map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{tenant}/oauth2/v2.0/authorize", g.handleAuthorize)
	mux.HandleFunc("POST /{tenant}/oauth2/v2.0/token", g.handleToken)
	return httptest.NewServer(mux)
}

// count records one request to name.
func (g *Graph) count(name string) {
	g.mu.Lock()
	g.calls[name]++
	g.mu.Unlock()
}

// next returns a fresh token value with prefix.
func (g *Graph) next(prefix string) string {
	g.seq++
	return fmt.Sprintf("%s-%d", prefix, g.seq)
}

// handleAuthorize stands in for the browser sign-in: it approves at once and
// redirects to the redirect URI with a code, or with an error when the request
// lacks what the real endpoint requires.
func (g *Graph) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	g.count("/authorize")
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if q.Get("redirect_uri") == "" || err != nil {
		graphOAuthError(w, http.StatusBadRequest, "invalid_request", "AADSTS900144: redirect_uri missing")
		return
	}
	back := url.Values{}
	if s := q.Get("state"); s != "" {
		back.Set("state", s)
	}
	switch {
	case g.Tenant != "" && r.PathValue("tenant") != g.Tenant:
		back.Set("error", "invalid_request")
		back.Set("error_description", "AADSTS90002: tenant not found")
	case g.ClientID != "" && q.Get("client_id") != g.ClientID:
		back.Set("error", "unauthorized_client")
		back.Set("error_description", "AADSTS700016: application not found in the directory")
	case q.Get("response_type") != "code":
		back.Set("error", "unsupported_response_type")
		back.Set("error_description", "AADSTS70005: response_type must be code")
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		back.Set("error", "invalid_request")
		back.Set("error_description", "AADSTS501491: a S256 code_challenge is required")
	default:
		g.mu.Lock()
		code := g.next("code")
		g.codes[code] = graphCode{
			challenge: q.Get("code_challenge"),
			redirect:  q.Get("redirect_uri"),
			scope:     q.Get("scope"),
		}
		g.mu.Unlock()
		back.Set("code", code)
	}
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

// handleToken exchanges a code or a refresh token for tokens.
func (g *Graph) handleToken(w http.ResponseWriter, r *http.Request) {
	g.count("/token")
	if err := r.ParseForm(); err != nil {
		graphOAuthError(w, http.StatusBadRequest, "invalid_request", "AADSTS900144: unreadable body")
		return
	}
	f := r.PostForm
	switch {
	case f.Get("client_secret") != "" || f.Get("client_assertion") != "":
		graphOAuthError(w, http.StatusUnauthorized, "invalid_client",
			"AADSTS700025: client is public so neither client_assertion nor client_secret should be presented")
		return
	case g.Tenant != "" && r.PathValue("tenant") != g.Tenant:
		graphOAuthError(w, http.StatusBadRequest, "invalid_request", "AADSTS90002: tenant not found")
		return
	case g.ClientID != "" && f.Get("client_id") != g.ClientID:
		graphOAuthError(w, http.StatusBadRequest, "unauthorized_client",
			"AADSTS700016: application not found in the directory")
		return
	}
	switch f.Get("grant_type") {
	case "authorization_code":
		g.exchangeCode(w, f)
	case "refresh_token":
		g.mu.Lock()
		scope, ok := g.refresh[f.Get("refresh_token")]
		g.mu.Unlock()
		if !ok {
			graphOAuthError(w, http.StatusBadRequest, "invalid_grant", "AADSTS70000: refresh token not valid")
			return
		}
		g.issue(w, scope)
	default:
		graphOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "AADSTS70003: grant type not supported")
	}
}

// exchangeCode redeems a code once, checking the redirect and the verifier.
func (g *Graph) exchangeCode(w http.ResponseWriter, f url.Values) {
	g.mu.Lock()
	issued, ok := g.codes[f.Get("code")]
	delete(g.codes, f.Get("code"))
	g.mu.Unlock()
	switch {
	case !ok:
		graphOAuthError(w, http.StatusBadRequest, "invalid_grant", "AADSTS70000: code not valid or already used")
	case f.Get("redirect_uri") != issued.redirect:
		graphOAuthError(w, http.StatusBadRequest, "invalid_grant",
			"AADSTS70000: redirect_uri does not match the authorization request")
	case f.Get("code_verifier") == "" || pkceChallenge(f.Get("code_verifier")) != issued.challenge:
		graphOAuthError(w, http.StatusBadRequest, "invalid_grant",
			"AADSTS501481: the code_verifier does not match the code_challenge")
	case g.NoAdminConsent:
		graphOAuthError(w, http.StatusBadRequest, "invalid_grant",
			"AADSTS65001: the user or administrator has not consented to use the application")
	default:
		g.issue(w, issued.scope)
	}
}

// issue answers with a new access token for scope, and a new refresh token
// when the scope holds offline_access. Earlier refresh tokens stay valid, as
// Microsoft's do.
func (g *Graph) issue(w http.ResponseWriter, scope string) {
	scopes := strings.Fields(scope)
	g.mu.Lock()
	access := g.next("access")
	g.access[access] = scope
	resp := map[string]any{
		"token_type":   "Bearer",
		"scope":        strings.Join(slices.DeleteFunc(scopes, isOfflineAccess), " "),
		"expires_in":   graphTokenLife,
		"access_token": access,
	}
	if slices.Contains(strings.Fields(scope), "offline_access") {
		refresh := g.next("refresh")
		g.refresh[refresh] = scope
		resp["refresh_token"] = refresh
	}
	g.mu.Unlock()
	writeJSON(w, resp)
}

// isOfflineAccess reports whether scope is offline_access, which a token
// response never lists.
func isOfflineAccess(scope string) bool { return scope == "offline_access" }

// graphOAuthError writes an OAuth error body in the identity platform's shape.
func graphOAuthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, map[string]any{"error": code, "error_description": description})
}

// pkceChallenge returns the S256 challenge for verifier.
func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
