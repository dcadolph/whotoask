package fakeapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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
	// Users are the directory's users.
	Users []GraphUser
	// Teams are the teams the signed-in person belongs to.
	Teams []GraphTeam
	// PageSize is the default page size; zero means 20, Graph's default for messages.
	PageSize int
	// InlineReplies caps replies returned inline with a root; zero means 200.
	InlineReplies int
	// OldestFirst lists roots oldest chain first, to test a client's order guard.
	OldestFirst bool
	// RootOrder lists roots by their own time, so a new reply does not move an
	// old root up. The live service lists imported replies this way.
	RootOrder bool
	// NoFeed answers a channel's change feed with 400, as a cloud without it would.
	NoFeed bool
	// ThrottleFirst answers the first N message and reply calls with 429.
	ThrottleFirst int
	// ForeignNextLink points the first next link served at another host.
	ForeignNextLink bool
	// Domain is the tenant's default verified domain. When set, the
	// organization lists it and a created user's sign-in name must end in it.
	Domain string
	// AppSecret, when set, lets a confidential client exchange it for an app
	// token with the client credentials grant. Empty refuses every secret, as
	// a public client registration does.
	AppSecret string
	// Skus are the tenant's license subscriptions.
	Skus []GraphSku
	// ProvisionDelay answers 404 to the first N channel creates of each new
	// team, as Microsoft does while a team created with a 202 is provisioned.
	ProvisionDelay int
	// ImportPerSecond caps imported messages per channel in any one second, and
	// zero means 5, Microsoft's limit.
	ImportPerSecond int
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
	// throttled counts 429s served.
	throttled int
	// foreignServed records that the foreign next link was served.
	foreignServed bool
	// imports holds each channel's recent import arrival times, by channel id.
	imports map[string][]time.Time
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
	g.imports = map[string][]time.Time{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{tenant}/oauth2/v2.0/authorize", g.handleAuthorize)
	mux.HandleFunc("POST /{tenant}/oauth2/v2.0/token", g.handleToken)
	g.graphRoutes(mux)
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
	if f.Get("grant_type") == "client_credentials" && g.AppSecret != "" {
		g.appToken(w, r, f)
		return
	}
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

// appToken answers a client credentials grant with an app token holding the
// application permissions the test filler registration is granted.
func (g *Graph) appToken(w http.ResponseWriter, r *http.Request, f url.Values) {
	switch {
	case g.Tenant != "" && r.PathValue("tenant") != g.Tenant:
		graphOAuthError(w, http.StatusBadRequest, "invalid_request", "AADSTS90002: tenant not found")
	case g.ClientID != "" && f.Get("client_id") != g.ClientID:
		graphOAuthError(w, http.StatusBadRequest, "unauthorized_client",
			"AADSTS700016: application not found in the directory")
	case subtle.ConstantTimeCompare([]byte(f.Get("client_secret")), []byte(g.AppSecret)) != 1:
		graphOAuthError(w, http.StatusUnauthorized, "invalid_client",
			"AADSTS7000215: invalid client secret provided")
	case f.Get("scope") != "https://graph.microsoft.com/.default":
		graphOAuthError(w, http.StatusBadRequest, "invalid_scope",
			"AADSTS1002012: the client credentials grant takes the .default scope only")
	default:
		g.issue(w, graphAppRoles)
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

// GraphUser is one directory user the fake holds.
type GraphUser struct {
	// ID is the directory object id.
	ID string
	// DisplayName is the person's name.
	DisplayName string
	// Mail is the primary email.
	Mail string
	// UserPrincipalName is the sign-in name.
	UserPrincipalName string
	// JobTitle is held but never served, since the basic profile leaves it out.
	JobTitle string
	// Removed makes the directory answer 404 for this user.
	Removed bool
	// UsageLocation is the two letter country a license needs.
	UsageLocation string
	// ManagerID is the directory id of the user's manager, empty at the top.
	ManagerID string
	// Licenses are the ids of the subscriptions assigned to the user.
	Licenses []string
}

// GraphMessage is one channel message. A root carries its replies.
type GraphMessage struct {
	// ID is the message id.
	ID string
	// Type is the message type; empty means message.
	Type string
	// Created is when the message was sent.
	Created time.Time
	// Modified is the last edit or reaction; zero means Created.
	Modified time.Time
	// Deleted marks a deleted message.
	Deleted bool
	// Subject is a root's subject line.
	Subject string
	// HTML is the body, served as html.
	HTML string
	// FromUserID is the sender's directory id; empty means an app sent it.
	FromUserID string
	// FromIdentity is the sender's identity type; empty means aadUser.
	FromIdentity string
	// FromTenant is the sender's home tenant; empty means the fake's tenant.
	FromTenant string
	// Attachments are attachment names.
	Attachments []string
	// Replies are a root's replies.
	Replies []GraphMessage
}

// GraphChannel is one channel of a team.
type GraphChannel struct {
	// ID is the channel id.
	ID string
	// DisplayName is the channel name.
	DisplayName string
	// Description is the channel description.
	Description string
	// MembershipType is standard, private, or shared; empty means standard.
	MembershipType string
	// Hidden keeps the channel out of the list and refuses its messages, as a
	// private channel does for a non-member.
	Hidden bool
	// Archived marks a channel archived on its own. An archived team's channels
	// all count as archived.
	Archived bool
	// Messages are the channel's roots.
	Messages []GraphMessage
	// Created is when the channel says it was made.
	Created time.Time
	// Migrating marks a channel created in migration mode and not yet
	// completed. It takes imported messages and is listed to nobody.
	Migrating bool
}

// GraphTeam is one team the signed-in person belongs to.
type GraphTeam struct {
	// ID is the team id.
	ID string
	// DisplayName is the team name.
	DisplayName string
	// Archived marks an archived team.
	Archived bool
	// TenantID is the team's tenant; empty means the fake's tenant.
	TenantID string
	// Channels are the team's channels.
	Channels []GraphChannel
	// Created is when the team says it was made.
	Created time.Time
	// Migrating marks a team created in migration mode and not yet completed.
	// Nobody sees it among their joined teams.
	Migrating bool
	// Owners are the directory ids of the team's owners.
	Owners []string
	// Members are the directory ids of the team's other members.
	Members []string
	// provisioning counts the channel creates still answered 404.
	provisioning int
}

// graphScopes names the scopes each Graph route accepts, any one of them
// enough.
var graphScopes = map[string]string{
	"/organization":      "User.Read Organization.Read.All",
	"/joinedTeams":       "Team.ReadBasic.All",
	"/channels":          "Channel.ReadBasic.All",
	"/messages":          "ChannelMessage.Read.All",
	"/delta":             "ChannelMessage.Read.All",
	"/replies":           "ChannelMessage.Read.All",
	"/users":             "User.ReadBasic.All User.ReadWrite.All",
	"/teams":             "Team.ReadBasic.All",
	"/subscribedSkus":    "Organization.Read.All",
	"/createUser":        "User.ReadWrite.All",
	"/assignLicense":     "LicenseAssignment.ReadWrite.All",
	"/manager":           "User.ReadWrite.All",
	"/createTeam":        "Teamwork.Migrate.All",
	"/createChannel":     "Teamwork.Migrate.All",
	"/importMessage":     "Teamwork.Migrate.All",
	"/completeMigration": "Teamwork.Migrate.All",
	"/addMember":         "TeamMember.ReadWrite.All",
}

// graphAppRoles are the application permissions an app token from the fake
// holds: those the test filler registration is granted.
const graphAppRoles = "User.ReadWrite.All LicenseAssignment.ReadWrite.All Organization.Read.All " +
	"Team.Create Team.ReadBasic.All Channel.Create Channel.ReadBasic.All TeamMember.ReadWrite.All " +
	"Teamwork.Migrate.All"

// hasScope reports whether the scopes a token holds include one of the scopes in need.
func hasScope(have, need string) bool {
	held := strings.Fields(have)
	return slices.ContainsFunc(strings.Fields(need), func(s string) bool { return slices.Contains(held, s) })
}

// graphRoutes registers the Graph read routes on mux.
func (g *Graph) graphRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1.0/organization", g.authed("/organization", g.handleOrganization))
	mux.HandleFunc("GET /v1.0/me/joinedTeams", g.authed("/joinedTeams", g.handleJoinedTeams))
	mux.HandleFunc("GET /v1.0/teams/{team}/channels", g.authed("/channels", g.handleChannels))
	mux.HandleFunc("GET /v1.0/teams/{team}/primaryChannel", g.authed("/channels", g.handlePrimaryChannel))
	mux.HandleFunc("GET /v1.0/teams/{team}/channels/{channel}/messages",
		g.authed("/messages", g.handleMessages))
	mux.HandleFunc("GET /v1.0/teams/{team}/channels/{channel}/messages/delta",
		g.authed("/delta", g.handleDelta))
	mux.HandleFunc("GET /v1.0/teams/{team}/channels/{channel}/messages/{message}/replies",
		g.authed("/replies", g.handleReplies))
	mux.HandleFunc("GET /v1.0/users/{id}", g.authed("/users", g.handleUser))
	g.writeRoutes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getAllMessages") || strings.Contains(r.URL.Path, "/chats") {
			g.count("/forbidden")
			graphError(w, http.StatusForbidden, "Forbidden", "chats and exports are not read")
			return
		}
		graphError(w, http.StatusNotFound, "NotFound", "no such resource")
	})
}

// authed wraps a Graph route: it counts the call, refuses a token the fake
// never issued with 401 and one lacking the route's scope with 403, and serves
// a 429 while ThrottleFirst has calls left on the message routes.
func (g *Graph) authed(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g.count(name)
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		g.mu.Lock()
		scope, issued := g.access[token]
		throttle := (name == "/messages" || name == "/delta" || name == "/replies") && g.throttled < g.ThrottleFirst
		if throttle {
			g.throttled++
		}
		g.mu.Unlock()
		switch {
		case !ok || !issued:
			graphError(w, http.StatusUnauthorized, "InvalidAuthenticationToken", "access token is empty or not valid")
		case !hasScope(scope, graphScopes[name]):
			graphError(w, http.StatusForbidden, "Forbidden", "missing scope "+graphScopes[name])
		case throttle:
			w.Header().Set("Retry-After", "0")
			graphError(w, http.StatusTooManyRequests, "TooManyRequests", "throttled")
		default:
			h(w, r)
		}
	}
}

// IssueToken returns an access token for scope without a sign-in, for tests of
// the Graph reads.
func (g *Graph) IssueToken(scope string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	t := g.next("access")
	g.access[t] = scope
	return t
}

// tenant returns the fake's tenant id.
func (g *Graph) tenant() string {
	if g.Tenant != "" {
		return g.Tenant
	}
	return "tenant-1"
}

// handleOrganization serves the tenant id, and its default domain when it has one.
func (g *Graph) handleOrganization(w http.ResponseWriter, _ *http.Request) {
	org := map[string]any{"id": g.tenant()}
	if g.Domain != "" {
		org["verifiedDomains"] = []any{map[string]any{"name": g.Domain, "isDefault": true, "isInitial": true}}
	}
	writeJSON(w, map[string]any{"value": []any{org}})
}

// handleJoinedTeams serves the teams, with only the fields Graph fills there.
func (g *Graph) handleJoinedTeams(w http.ResponseWriter, r *http.Request) {
	items := make([]any, 0, len(g.Teams))
	for _, t := range g.Teams {
		if t.Migrating {
			continue
		}
		tenant := t.TenantID
		if tenant == "" {
			tenant = g.tenant()
		}
		items = append(items, map[string]any{
			"id": t.ID, "displayName": t.DisplayName, "isArchived": t.Archived, "tenantId": tenant,
		})
	}
	g.servePage(w, r, items)
}

// handleChannels serves a team's visible channels.
func (g *Graph) handleChannels(w http.ResponseWriter, r *http.Request) {
	team := g.team(r.PathValue("team"))
	if team == nil {
		graphError(w, http.StatusNotFound, "NotFound", "no such team")
		return
	}
	prefer := preferUnknown(r)
	var items []any
	for _, c := range team.Channels {
		if c.Hidden || c.Migrating {
			continue
		}
		kind := c.MembershipType
		if kind == "" {
			kind = "standard"
		}
		if kind == "shared" && !prefer {
			kind = "unknownFutureValue"
		}
		items = append(items, map[string]any{
			"id": c.ID, "displayName": c.DisplayName, "description": c.Description,
			"membershipType": kind, "tenantId": g.tenant(), "isArchived": c.Archived || team.Archived,
			"webUrl": "https://teams.example/l/channel/" + url.PathEscape(c.ID),
		})
	}
	g.servePage(w, r, items)
}

// handleMessages serves a channel's roots, newest chain first unless
// OldestFirst or RootOrder, with replies inline only when asked for.
func (g *Graph) handleMessages(w http.ResponseWriter, r *http.Request) {
	ch, ok := g.channelFor(w, r)
	if !ok {
		return
	}
	roots := slices.Clone(ch.Messages)
	slices.SortStableFunc(roots, func(a, b GraphMessage) int {
		switch {
		case g.OldestFirst:
			return graphChainTime(a).Compare(graphChainTime(b))
		case g.RootOrder:
			return b.Created.Compare(a.Created)
		}
		return graphChainTime(b).Compare(graphChainTime(a))
	})
	g.servePage(w, r, g.rootObjects(r, roots, r.URL.Path))
}

// handleDelta serves the roots whose reply chain changed after the filter's
// time, in the order the channel holds them, which is no useful order. As the
// live service does, it ends with an empty page that carries a delta link.
func (g *Graph) handleDelta(w http.ResponseWriter, r *http.Request) {
	ch, ok := g.channelFor(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	after, err := time.Parse(time.RFC3339, strings.TrimPrefix(q.Get("$filter"), "lastModifiedDateTime gt "))
	if g.NoFeed || (q.Has("$filter") && err != nil) {
		graphError(w, http.StatusBadRequest, "BadRequest", "change feed or filter not supported")
		return
	}
	roots := slices.DeleteFunc(slices.Clone(ch.Messages), func(m GraphMessage) bool {
		return !graphChainTime(m).After(after)
	})
	base := strings.TrimSuffix(r.URL.Path, "/delta")
	items := g.rootObjects(r, roots, base)
	start, _ := strconv.Atoi(q.Get("$skiptoken"))
	start = max(0, min(start, len(items)))
	if start == len(items) && q.Has("$skiptoken") {
		writeJSON(w, map[string]any{"value": []any{},
			"@odata.deltaLink": graphBase(r) + r.URL.Path + "?$deltatoken=1"})
		return
	}
	size := 20
	if top, err := strconv.Atoi(q.Get("$top")); err == nil && top > 0 {
		size = min(top, 50)
	}
	end := min(start+size, len(items))
	q.Set("$skiptoken", strconv.Itoa(end))
	writeJSON(w, map[string]any{"value": items[start:end],
		"@odata.nextLink": graphBase(r) + r.URL.Path + "?" + q.Encode()})
}

// rootObjects renders roots, with replies inline when the request expands them.
// The path of the channel's messages is where a link to more replies points.
func (g *Graph) rootObjects(r *http.Request, roots []GraphMessage, path string) []any {
	expand := r.URL.Query().Get("$expand") == "replies"
	prefer := preferUnknown(r)
	items := make([]any, 0, len(roots))
	for _, m := range roots {
		obj := g.messageObject(m, prefer)
		if expand {
			inline := g.InlineReplies
			if inline <= 0 {
				inline = 200
			}
			replies := graphNewestFirst(m.Replies)
			shown := replies[:min(inline, len(replies))]
			list := make([]any, 0, len(shown))
			for _, rep := range shown {
				list = append(list, g.messageObject(rep, prefer))
			}
			obj["replies"] = list
			if len(replies) > inline {
				obj["replies@odata.nextLink"] = graphBase(r) + path + "/" + url.PathEscape(m.ID) +
					"/replies?$skiptoken=0"
			}
		}
		items = append(items, obj)
	}
	return items
}

// handleReplies serves a root's replies, newest first.
func (g *Graph) handleReplies(w http.ResponseWriter, r *http.Request) {
	ch, ok := g.channelFor(w, r)
	if !ok {
		return
	}
	i := slices.IndexFunc(ch.Messages, func(m GraphMessage) bool { return m.ID == r.PathValue("message") })
	if i < 0 {
		graphError(w, http.StatusNotFound, "NotFound", "no such message")
		return
	}
	prefer := preferUnknown(r)
	var items []any
	for _, rep := range graphNewestFirst(ch.Messages[i].Replies) {
		items = append(items, g.messageObject(rep, prefer))
	}
	g.servePage(w, r, items)
}

// handleUser serves a basic profile, whatever $select asks for, or 404 for a
// removed or unknown user. The user is named by directory id or sign-in name.
func (g *Graph) handleUser(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	i := g.userIndex(r.PathValue("id"))
	if i < 0 || g.Users[i].Removed {
		graphError(w, http.StatusNotFound, "Request_ResourceNotFound", "user not found")
		return
	}
	u := g.Users[i]
	writeJSON(w, map[string]any{
		"id": u.ID, "displayName": u.DisplayName, "mail": u.Mail, "userPrincipalName": u.UserPrincipalName,
	})
}

// team returns the team with id, or nil.
func (g *Graph) team(id string) *GraphTeam {
	for i := range g.Teams {
		if g.Teams[i].ID == id {
			return &g.Teams[i]
		}
	}
	return nil
}

// channelFor finds the request's channel, answering 404 for an unknown one and
// 403 for a hidden one.
func (g *Graph) channelFor(w http.ResponseWriter, r *http.Request) (*GraphChannel, bool) {
	if team := g.team(r.PathValue("team")); team != nil {
		for i := range team.Channels {
			c := &team.Channels[i]
			if c.ID != r.PathValue("channel") {
				continue
			}
			if c.Hidden {
				graphError(w, http.StatusForbidden, "Forbidden", "not a member of this channel")
				return nil, false
			}
			return c, true
		}
	}
	graphError(w, http.StatusNotFound, "NotFound", "no such channel")
	return nil, false
}

// messageObject renders m in Graph's shape.
func (g *Graph) messageObject(m GraphMessage, prefer bool) map[string]any {
	kind := m.Type
	if kind == "" {
		kind = "message"
	}
	if kind == "systemEventMessage" && !prefer {
		kind = "unknownFutureValue"
	}
	modified := m.Modified
	if modified.IsZero() {
		modified = m.Created
	}
	var deleted any
	if m.Deleted {
		deleted = modified.Format(time.RFC3339Nano)
	}
	from := map[string]any{"user": nil, "application": map[string]any{"id": "app-1", "displayName": "A bot"}}
	if m.FromUserID != "" {
		identity, tenant := m.FromIdentity, m.FromTenant
		if identity == "" {
			identity = "aadUser"
		}
		if tenant == "" {
			tenant = g.tenant()
		}
		name := m.FromUserID
		if i := slices.IndexFunc(g.Users, func(u GraphUser) bool { return u.ID == m.FromUserID }); i >= 0 {
			name = g.Users[i].DisplayName
		}
		from = map[string]any{"application": nil, "user": map[string]any{
			"id": m.FromUserID, "displayName": name, "userIdentityType": identity, "tenantId": tenant,
		}}
	}
	attachments := make([]any, 0, len(m.Attachments))
	for _, a := range m.Attachments {
		attachments = append(attachments, map[string]any{"name": a})
	}
	return map[string]any{
		"id": m.ID, "messageType": kind,
		"createdDateTime":      m.Created.Format(time.RFC3339Nano),
		"lastModifiedDateTime": modified.Format(time.RFC3339Nano),
		"deletedDateTime":      deleted,
		"subject":              m.Subject,
		"body":                 map[string]any{"contentType": "html", "content": m.HTML},
		"from":                 from,
		"attachments":          attachments,
		"webUrl":               "https://teams.example/l/message/" + url.PathEscape(m.ID),
	}
}

// servePage serves one page of items: $top defaults to PageSize or 20 and is
// clamped to 50, and $skiptoken is the offset. The next link carries the
// request's query, so a caller that follows it gets the same shape.
func (g *Graph) servePage(w http.ResponseWriter, r *http.Request, items []any) {
	size := g.PageSize
	if size <= 0 {
		size = 20
	}
	q := r.URL.Query()
	if top, err := strconv.Atoi(q.Get("$top")); err == nil && top > 0 {
		size = top
	}
	size = min(size, 50)
	start, _ := strconv.Atoi(q.Get("$skiptoken"))
	start = max(0, min(start, len(items)))
	end := min(start+size, len(items))
	resp := map[string]any{"value": items[start:end]}
	if end < len(items) {
		q.Set("$skiptoken", strconv.Itoa(end))
		base := graphBase(r)
		g.mu.Lock()
		if g.ForeignNextLink && !g.foreignServed {
			g.foreignServed = true
			base = "https://graph.evil.example"
		}
		g.mu.Unlock()
		resp["@odata.nextLink"] = base + r.URL.Path + "?" + q.Encode()
	}
	writeJSON(w, resp)
}

// graphBase returns the scheme and host the request reached.
func graphBase(r *http.Request) string { return "http://" + r.Host }

// preferUnknown reports whether the request asked for newer enum values by name.
func preferUnknown(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Prefer"), "include-unknown-enum-members")
}

// graphChainTime returns the latest change in m's reply chain.
func graphChainTime(m GraphMessage) time.Time {
	latest := func(x GraphMessage) time.Time {
		if x.Modified.IsZero() {
			return x.Created
		}
		return x.Modified
	}
	t := latest(m)
	for _, rep := range m.Replies {
		if lt := latest(rep); lt.After(t) {
			t = lt
		}
	}
	return t
}

// graphNewestFirst returns replies sorted newest first.
func graphNewestFirst(replies []GraphMessage) []GraphMessage {
	out := slices.Clone(replies)
	slices.SortStableFunc(out, func(a, b GraphMessage) int { return b.Created.Compare(a.Created) })
	return out
}

// graphError writes a Graph error body.
func graphError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, map[string]any{"error": map[string]any{"code": code, "message": message}})
}
