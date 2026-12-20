package fakeapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GraphSku is one license subscription of the tenant.
type GraphSku struct {
	// ID is the subscription's skuId.
	ID string
	// PartNumber is the product's name, such as O365_BUSINESS_ESSENTIALS.
	PartNumber string
	// Units is how many seats the subscription holds.
	Units int
	// Consumed is how many seats are assigned.
	Consumed int
	// ServicePlans are the names of the services the product includes.
	ServicePlans []string
}

// graphMentionPattern finds each mention tag in a message body.
var graphMentionPattern = regexp.MustCompile(`<at id="(\d+)">(.*?)</at>`)

// graphIdentity is a user reference in a message's from or mentions.
type graphIdentity struct {
	// ID is the user's directory id.
	ID string `json:"id"`
	// DisplayName is the name the message shows.
	DisplayName string `json:"displayName"`
	// UserIdentityType is aadUser for a directory user.
	UserIdentityType string `json:"userIdentityType"`
}

// graphMention is one mention in an imported message.
type graphMention struct {
	// ID matches the id of the body's at tag.
	ID int `json:"id"`
	// MentionText is the name the tag shows.
	MentionText string `json:"mentionText"`
	// Mentioned names the user mentioned.
	Mentioned struct {
		// User is the mentioned directory user.
		User *graphIdentity `json:"user"`
	} `json:"mentioned"`
}

// graphMemberBody is a conversation member in a create or add request.
type graphMemberBody struct {
	// Type is the member's OData type.
	Type string `json:"@odata.type"`
	// Roles are owner, or empty for a member.
	Roles []string `json:"roles"`
	// User binds the member to a directory user.
	User string `json:"user@odata.bind"`
}

// writeRoutes registers the routes a migration fill calls: users, licenses,
// managers, teams and channels in migration mode, message import, migration
// completion, and members.
func (g *Graph) writeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1.0/teams", g.authed("/teams", g.handleTeams))
	mux.HandleFunc("GET /v1.0/subscribedSkus", g.authed("/subscribedSkus", g.handleSkus))
	mux.HandleFunc("POST /v1.0/users", g.authed("/createUser", g.handleCreateUser))
	mux.HandleFunc("POST /v1.0/users/{id}/assignLicense", g.authed("/assignLicense", g.handleAssignLicense))
	mux.HandleFunc("PUT /v1.0/users/{id}/manager/$ref", g.authed("/manager", g.handleManager))
	mux.HandleFunc("POST /v1.0/teams", g.authed("/createTeam", g.handleCreateTeam))
	mux.HandleFunc("POST /v1.0/teams/{team}/channels", g.authed("/createChannel", g.handleCreateChannel))
	mux.HandleFunc("POST /v1.0/teams/{team}/channels/{channel}/messages",
		g.authed("/importMessage", g.handleImportMessage))
	mux.HandleFunc("POST /v1.0/teams/{team}/channels/{channel}/completeMigration",
		g.authed("/completeMigration", g.handleCompleteChannel))
	mux.HandleFunc("POST /v1.0/teams/{team}/completeMigration",
		g.authed("/completeMigration", g.handleCompleteTeam))
	mux.HandleFunc("POST /v1.0/teams/{team}/members", g.authed("/addMember", g.handleAddMember))
}

// readBody decodes a JSON request body into v, answering 400 when it cannot.
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		graphError(w, http.StatusBadRequest, "BadRequest", "unreadable body: "+err.Error())
		return false
	}
	return true
}

// guid returns a directory style id for the next sequence number. The
// caller holds mu.
func (g *Graph) guid() string {
	g.seq++
	return fmt.Sprintf("%08x-0000-4000-8000-%012x", g.seq, g.seq)
}

// userIndex returns the index of the user named by directory id or sign-in
// name, or -1. The caller holds mu.
func (g *Graph) userIndex(key string) int {
	return slices.IndexFunc(g.Users, func(u GraphUser) bool {
		return u.ID == key || (u.UserPrincipalName != "" && strings.EqualFold(u.UserPrincipalName, key))
	})
}

// bindID returns the user id an OData bind or reference names, in either the
// users('id') or the users/id form.
func bindID(ref string) string {
	_, rest, ok := strings.Cut(ref, "/users")
	if !ok {
		return ""
	}
	rest = strings.TrimPrefix(rest, "/")
	rest = strings.TrimPrefix(rest, "('")
	return strings.TrimSuffix(rest, "')")
}

// handleTeams lists every team in the tenant, migrating or not.
func (g *Graph) handleTeams(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	items := make([]any, 0, len(g.Teams))
	for _, t := range g.Teams {
		items = append(items, map[string]any{"id": t.ID, "displayName": t.DisplayName})
	}
	g.mu.Unlock()
	g.servePage(w, r, items)
}

// handleSkus lists the tenant's license subscriptions.
func (g *Graph) handleSkus(w http.ResponseWriter, _ *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	items := make([]any, 0, len(g.Skus))
	for _, s := range g.Skus {
		plans := make([]any, 0, len(s.ServicePlans))
		for _, p := range s.ServicePlans {
			plans = append(plans, map[string]any{"servicePlanName": p})
		}
		items = append(items, map[string]any{
			"skuId": s.ID, "skuPartNumber": s.PartNumber, "capabilityStatus": "Enabled",
			"consumedUnits": s.Consumed, "prepaidUnits": map[string]any{"enabled": s.Units},
			"servicePlans": plans,
		})
	}
	writeJSON(w, map[string]any{"value": items})
}

// handleCreateUser creates a directory user. The password is checked for
// presence and then dropped, since the fake never signs anyone in with it.
func (g *Graph) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountEnabled    bool   `json:"accountEnabled"`
		DisplayName       string `json:"displayName"`
		MailNickname      string `json:"mailNickname"`
		UserPrincipalName string `json:"userPrincipalName"`
		UsageLocation     string `json:"usageLocation"`
		JobTitle          string `json:"jobTitle"`
		PasswordProfile   struct {
			Password string `json:"password"`
		} `json:"passwordProfile"`
	}
	if !readBody(w, r, &body) {
		return
	}
	hasPassword := body.PasswordProfile.Password != ""
	body.PasswordProfile.Password = ""
	upn := body.UserPrincipalName
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case !body.AccountEnabled || body.DisplayName == "" || body.MailNickname == "" || upn == "" || !hasPassword:
		graphError(w, http.StatusBadRequest, "Request_BadRequest",
			"accountEnabled, displayName, mailNickname, userPrincipalName, and passwordProfile are required")
		return
	case g.Domain != "" && !strings.HasSuffix(strings.ToLower(upn), "@"+strings.ToLower(g.Domain)):
		graphError(w, http.StatusBadRequest, "Request_BadRequest",
			"the domain portion of the userPrincipalName property is invalid")
		return
	case g.userIndex(upn) >= 0:
		graphError(w, http.StatusBadRequest, "Request_BadRequest",
			"another object with the same value for property userPrincipalName already exists")
		return
	}
	u := GraphUser{
		ID: g.guid(), DisplayName: body.DisplayName, Mail: upn, UserPrincipalName: upn,
		JobTitle: body.JobTitle, UsageLocation: body.UsageLocation,
	}
	g.Users = append(g.Users, u)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"id": u.ID, "displayName": u.DisplayName, "userPrincipalName": upn})
}

// handleAssignLicense assigns subscriptions to a user, refusing a user with
// no usage location and a subscription with no seat left, as Microsoft does.
func (g *Graph) handleAssignLicense(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AddLicenses []struct {
			SkuID string `json:"skuId"`
		} `json:"addLicenses"`
		RemoveLicenses []string `json:"removeLicenses"`
	}
	if !readBody(w, r, &body) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	i := g.userIndex(r.PathValue("id"))
	switch {
	case i < 0:
		graphError(w, http.StatusNotFound, "Request_ResourceNotFound", "user not found")
		return
	case body.RemoveLicenses == nil:
		graphError(w, http.StatusBadRequest, "Request_BadRequest", "removeLicenses is required")
		return
	case g.Users[i].UsageLocation == "":
		graphError(w, http.StatusBadRequest, "Request_BadRequest",
			"license assignment cannot be done for user with invalid usage location")
		return
	}
	for _, add := range body.AddLicenses {
		k := slices.IndexFunc(g.Skus, func(s GraphSku) bool { return s.ID == add.SkuID })
		switch {
		case k < 0:
			graphError(w, http.StatusBadRequest, "Request_BadRequest", "license "+add.SkuID+" does not correspond")
			return
		case slices.Contains(g.Users[i].Licenses, add.SkuID):
			continue
		case g.Skus[k].Consumed >= g.Skus[k].Units:
			graphError(w, http.StatusBadRequest, "Request_BadRequest",
				"subscription "+add.SkuID+" does not have any available licenses")
			return
		}
		g.Skus[k].Consumed++
		g.Users[i].Licenses = append(g.Users[i].Licenses, add.SkuID)
	}
	writeJSON(w, map[string]any{"id": g.Users[i].ID})
}

// handleManager sets a user's manager from an OData reference.
func (g *Graph) handleManager(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ref string `json:"@odata.id"`
	}
	if !readBody(w, r, &body) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	i, m := g.userIndex(r.PathValue("id")), g.userIndex(bindID(body.Ref))
	switch {
	case i < 0 || m < 0:
		graphError(w, http.StatusNotFound, "Request_ResourceNotFound", "user or manager not found")
		return
	case i == m:
		graphError(w, http.StatusBadRequest, "Request_BadRequest", "a user cannot manage themselves")
		return
	}
	g.Users[i].ManagerID = g.Users[m].ID
	w.WriteHeader(http.StatusNoContent)
}

// handleCreateTeam creates a team in migration mode from the standard
// template, with a General channel of its own, and answers 202 with the team
// in Content-Location, as Microsoft does. Only migration mode is modeled, and
// like Microsoft it refuses members at creation in that mode.
func (g *Graph) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode        string            `json:"@microsoft.graph.teamCreationMode"`
		Template    string            `json:"template@odata.bind"`
		DisplayName string            `json:"displayName"`
		Description string            `json:"description"`
		Created     time.Time         `json:"createdDateTime"`
		Members     []graphMemberBody `json:"members"`
	}
	if !readBody(w, r, &body) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case body.Mode != "migration":
		graphError(w, http.StatusBadRequest, "BadRequest", "the fake creates teams in migration mode only")
		return
	case !strings.HasSuffix(body.Template, "teamsTemplates('standard')"):
		graphError(w, http.StatusBadRequest, "BadRequest", "template must bind teamsTemplates('standard')")
		return
	case body.DisplayName == "" || body.Created.IsZero() || !body.Created.Before(time.Now()):
		graphError(w, http.StatusBadRequest, "BadRequest", "displayName and a past createdDateTime are required")
		return
	case len(body.Members) > 0:
		graphError(w, http.StatusBadRequest, "BadRequest", "Members cannot be specified for creationMode 'migration'")
		return
	}
	team := GraphTeam{
		ID: g.guid(), DisplayName: body.DisplayName, Created: body.Created, Migrating: true,
		provisioning: g.ProvisionDelay,
	}
	team.Channels = []GraphChannel{{
		ID: "19:general-" + team.ID + "@thread.tacv2", DisplayName: "General", MembershipType: "standard",
		Created: body.Created, Migrating: true,
	}}
	g.Teams = append(g.Teams, team)
	w.Header().Set("Location", "/teams('"+team.ID+"')/operations('"+g.guid()+"')")
	w.Header().Set("Content-Location", "/teams('"+team.ID+"')")
	w.WriteHeader(http.StatusAccepted)
}

// handleCreateChannel creates a standard channel in migration mode, answering
// 404 while the team is still provisioning.
func (g *Graph) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode           string    `json:"@microsoft.graph.channelCreationMode"`
		DisplayName    string    `json:"displayName"`
		Description    string    `json:"description"`
		MembershipType string    `json:"membershipType"`
		Created        time.Time `json:"createdDateTime"`
	}
	if !readBody(w, r, &body) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	team := g.team(r.PathValue("team"))
	if team == nil || team.provisioning > 0 {
		if team != nil {
			team.provisioning--
		}
		graphError(w, http.StatusNotFound, "NotFound", "no such team")
		return
	}
	switch {
	case body.Mode != "migration":
		graphError(w, http.StatusBadRequest, "BadRequest", "the fake creates channels in migration mode only")
		return
	case body.MembershipType != "" && body.MembershipType != "standard":
		graphError(w, http.StatusBadRequest, "BadRequest", "only standard channels can be migrated")
		return
	case body.DisplayName == "" || body.Created.IsZero() || !body.Created.Before(time.Now()):
		graphError(w, http.StatusBadRequest, "BadRequest", "displayName and a past createdDateTime are required")
		return
	case slices.ContainsFunc(team.Channels, func(c GraphChannel) bool {
		return strings.EqualFold(c.DisplayName, body.DisplayName)
	}):
		graphError(w, http.StatusBadRequest, "BadRequest", "channel name already existed")
		return
	}
	ch := GraphChannel{
		ID: "19:" + strings.ReplaceAll(g.guid(), "-", "") + "@thread.tacv2", DisplayName: body.DisplayName,
		Description: body.Description, MembershipType: "standard", Created: body.Created, Migrating: true,
	}
	team.Channels = append(team.Channels, ch)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{
		"id": ch.ID, "displayName": ch.DisplayName, "description": ch.Description, "membershipType": "standard",
	})
}

// migrationChannel returns the request's channel, or nil. The caller holds mu.
func (g *Graph) migrationChannel(r *http.Request) *GraphChannel {
	team := g.team(r.PathValue("team"))
	if team == nil {
		return nil
	}
	for i := range team.Channels {
		if team.Channels[i].ID == r.PathValue("channel") {
			return &team.Channels[i]
		}
	}
	return nil
}

// importAllowed records one import into channel and reports whether it stays
// within the per second limit. The caller holds mu.
func (g *Graph) importAllowed(channel string, now time.Time) bool {
	limit := g.ImportPerSecond
	if limit <= 0 {
		limit = 5
	}
	recent := slices.DeleteFunc(g.imports[channel], func(t time.Time) bool { return now.Sub(t) >= time.Second })
	if len(recent) >= limit {
		g.imports[channel] = recent
		return false
	}
	g.imports[channel] = append(recent, now)
	return true
}

// handleImportMessage imports one root into a channel in migration mode with
// its original time and author. It refuses more than ImportPerSecond imports a
// second in a channel, a time already taken in the channel to the
// millisecond, and a mention tag with no matching mention.
func (g *Graph) handleImportMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Created time.Time `json:"createdDateTime"`
		From    struct {
			User *graphIdentity `json:"user"`
		} `json:"from"`
		Body struct {
			ContentType string `json:"contentType"`
			Content     string `json:"content"`
		} `json:"body"`
		Mentions []graphMention `json:"mentions"`
	}
	if !readBody(w, r, &body) {
		return
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	ch := g.migrationChannel(r)
	switch {
	case ch == nil:
		graphError(w, http.StatusNotFound, "NotFound", "no such channel")
		return
	case !ch.Migrating:
		graphError(w, http.StatusForbidden, "Forbidden", "the channel is not in migration mode")
		return
	case !g.importAllowed(ch.ID, now):
		w.Header().Set("Retry-After", "1")
		graphError(w, http.StatusTooManyRequests, "TooManyRequests", "more than the import limit a second")
		return
	case body.Created.IsZero() || body.Created.After(now) || body.Created.Before(ch.Created):
		graphError(w, http.StatusBadRequest, "BadRequest", "createdDateTime must fall between the channel's and now")
		return
	case body.From.User == nil || g.userIndex(body.From.User.ID) < 0 || body.From.User.UserIdentityType != "aadUser":
		graphError(w, http.StatusBadRequest, "BadRequest", "from.user must be a directory user")
		return
	case body.Body.ContentType != "html":
		graphError(w, http.StatusBadRequest, "BadRequest", "the body must be html")
		return
	case slices.ContainsFunc(ch.Messages, func(m GraphMessage) bool {
		return m.Created.UnixMilli() == body.Created.UnixMilli()
	}):
		graphError(w, http.StatusConflict, "Conflict", "a message in this channel already has that time")
		return
	}
	tags := graphMentionPattern.FindAllStringSubmatch(body.Body.Content, -1)
	if len(tags) != len(body.Mentions) {
		graphError(w, http.StatusBadRequest, "BadRequest", "every mention tag needs one mention")
		return
	}
	for _, tag := range tags {
		id, _ := strconv.Atoi(tag[1])
		k := slices.IndexFunc(body.Mentions, func(m graphMention) bool { return m.ID == id })
		if k < 0 || body.Mentions[k].MentionText != html.UnescapeString(tag[2]) ||
			body.Mentions[k].Mentioned.User == nil || g.userIndex(body.Mentions[k].Mentioned.User.ID) < 0 {
			graphError(w, http.StatusBadRequest, "BadRequest", "mention "+tag[1]+" does not match its tag")
			return
		}
	}
	m := GraphMessage{
		ID: strconv.FormatInt(body.Created.UnixMilli(), 10), Created: body.Created.UTC(),
		HTML: body.Body.Content, FromUserID: body.From.User.ID,
	}
	ch.Messages = append(ch.Messages, m)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"id": m.ID, "createdDateTime": m.Created.Format(time.RFC3339Nano)})
}

// handlePrimaryChannel answers a team's General channel.
func (g *Graph) handlePrimaryChannel(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	team := g.team(r.PathValue("team"))
	if team == nil {
		graphError(w, http.StatusNotFound, "NotFound", "no such team")
		return
	}
	for _, ch := range team.Channels {
		if ch.DisplayName == "General" {
			writeJSON(w, map[string]any{"id": ch.ID, "displayName": ch.DisplayName, "membershipType": "standard"})
			return
		}
	}
	graphError(w, http.StatusNotFound, "NotFound", "the team has no General channel")
}

// handleCompleteChannel takes a channel out of migration mode.
func (g *Graph) handleCompleteChannel(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ch := g.migrationChannel(r)
	switch {
	case ch == nil:
		graphError(w, http.StatusNotFound, "NotFound", "no such channel")
	case !ch.Migrating:
		graphError(w, http.StatusBadRequest, "BadRequest", "Channel has already been finalized.")
	default:
		ch.Migrating = false
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleCompleteTeam takes a team out of migration mode once none of its
// channels is still migrating, refusing first over the General channel, as
// Microsoft does.
func (g *Graph) handleCompleteTeam(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	team := g.team(r.PathValue("team"))
	switch {
	case team == nil:
		graphError(w, http.StatusNotFound, "NotFound", "no such team")
	case !team.Migrating:
		graphError(w, http.StatusBadRequest, "BadRequest", "the team is not in migration mode")
	case slices.ContainsFunc(team.Channels, func(c GraphChannel) bool { return c.Migrating && c.DisplayName == "General" }):
		graphError(w, http.StatusBadRequest, "BadRequest", "General channel must be finalized before team.")
	case slices.ContainsFunc(team.Channels, func(c GraphChannel) bool { return c.Migrating }):
		graphError(w, http.StatusBadRequest, "BadRequest", "complete every channel before the team")
	default:
		team.Migrating = false
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAddMember adds a directory user to a team that has left migration
// mode, answering 409 for someone already on it.
func (g *Graph) handleAddMember(w http.ResponseWriter, r *http.Request) {
	var body graphMemberBody
	if !readBody(w, r, &body) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	team := g.team(r.PathValue("team"))
	i := g.userIndex(bindID(body.User))
	switch {
	case team == nil || i < 0:
		graphError(w, http.StatusNotFound, "NotFound", "no such team or user")
		return
	case body.Type != "#microsoft.graph.aadUserConversationMember":
		graphError(w, http.StatusBadRequest, "BadRequest", "members must be aadUserConversationMember")
		return
	case team.Migrating:
		graphError(w, http.StatusBadRequest, "BadRequest", "the team is in migration mode")
		return
	case slices.Contains(team.Owners, g.Users[i].ID) || slices.Contains(team.Members, g.Users[i].ID):
		graphError(w, http.StatusConflict, "Conflict", "already a member of the team")
		return
	}
	if slices.Contains(body.Roles, "owner") {
		team.Owners = append(team.Owners, g.Users[i].ID)
	} else {
		team.Members = append(team.Members, g.Users[i].ID)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, map[string]any{"id": team.ID + "-" + g.Users[i].ID, "roles": body.Roles, "userId": g.Users[i].ID})
}
