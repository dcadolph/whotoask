package simorg

import (
	stdbytes "bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
)

// The Teams fill writes a generated company into a Microsoft 365 tenant
// through Graph's import API, the only way to give a message a past time and
// another person as its author. The import API is app only, so the fill signs
// in as a second app registration, the test filler, granted the application
// permissions User.ReadWrite.All, LicenseAssignment.ReadWrite.All,
// Organization.Read.All, Team.Create, Team.ReadBasic.All, Channel.Create,
// Channel.ReadBasic.All, TeamMember.ReadWrite.All, and Teamwork.Migrate.All.
const (
	// teamsFillUsageLocation is the country every filled user is licensed in.
	// Microsoft refuses a license to a user with none.
	teamsFillUsageLocation = "US"
	// teamsFillPlan is the service plan a subscription must include to carry Teams.
	teamsFillPlan = "TEAMS1"
	// teamsImportPace is the least time between two imports into one channel,
	// under Microsoft's five a second with room for jitter.
	teamsImportPace = 220 * time.Millisecond
	// teamsProvisionWait bounds the wait for a new team to accept channels.
	teamsProvisionWait = 3 * time.Minute
	// teamsProvisionStep is the first wait between channel create retries.
	teamsProvisionStep = 2 * time.Second
	// teamsFillRetries bounds retries of one call answered 429.
	teamsFillRetries = 8
	// teamsFillChannels is how many channels are imported at once.
	teamsFillChannels = 8
	// teamsFillTime is the createdDateTime layout: UTC to the millisecond.
	teamsFillTime = "2006-01-02T15:04:05.000Z07:00"
)

// teamsIDPattern finds the team id in a Content-Location or Location header.
var teamsIDPattern = regexp.MustCompile(`teams\('([^']+)'\)`)

// teamsAtPattern finds each mention tag in a message body.
var teamsAtPattern = regexp.MustCompile(`<at id="(\d+)">(.*?)</at>`)

// teamsFiller writes a company model into a tenant.
type teamsFiller struct {
	// base is the Graph root, such as https://graph.microsoft.com.
	base string
	// tokens supplies the app token, which is never logged.
	tokens graph.TokenSource
	// http performs requests.
	http httputil.Doer
	// admin is the sign-in name of the tenant admin who owns every team.
	admin string
	// pace is the least time between two imports into one channel.
	pace time.Duration
	// provisionWait bounds the wait for a new team to accept channels.
	provisionWait time.Duration
	// provisionStep is the first wait between channel create retries.
	provisionStep time.Duration
	// log receives one progress line per step and never a secret.
	log io.Writer
}

// newTeamsFiller returns a filler that writes through the Graph root base as
// the app tokens names, with admin as every team's owner.
func newTeamsFiller(base string, tokens graph.TokenSource, doer httputil.Doer, admin string, log io.Writer) *teamsFiller {
	if tokens == nil || doer == nil {
		panic("simorg: newTeamsFiller requires a token source and a doer")
	}
	if log == nil {
		log = io.Discard
	}
	return &teamsFiller{
		base: strings.TrimRight(base, "/"), tokens: tokens, http: doer, admin: admin,
		pace: teamsImportPace, provisionWait: teamsProvisionWait, provisionStep: teamsProvisionStep, log: log,
	}
}

// teamsFillModel is the company a fill wrote, as the fake serves it.
type teamsFillModel struct {
	// Tenant is the model's tenant id.
	Tenant string `json:"tenant"`
	// Users are the model's directory users.
	Users []fakeapi.GraphUser `json:"users"`
	// Teams are the model's teams with their channels and messages.
	Teams []fakeapi.GraphTeam `json:"teams"`
}

// teamsFillResult records what a fill wrote and where, so a later read of the
// tenant can be compared with the same company served by the fake.
type teamsFillResult struct {
	// Tenant is the filled tenant's directory id.
	Tenant string `json:"tenant"`
	// Domain is the tenant's default domain the sign-in names use.
	Domain string `json:"domain"`
	// Users maps each model user id to the tenant's directory id.
	Users map[string]string `json:"users"`
	// Teams maps each model team id to the tenant's team id.
	Teams map[string]string `json:"teams"`
	// Channels maps each model channel id to the tenant's channel id.
	Channels map[string]string `json:"channels"`
	// Model is the exact company written. Message times come from the clock
	// the company was built on, so a later comparison serves this model rather
	// than building the company again.
	Model teamsFillModel `json:"model"`
}

// fake returns a fake Graph holding the written model.
func (r teamsFillResult) fake() *fakeapi.Graph {
	return &fakeapi.Graph{Tenant: r.Model.Tenant, Users: r.Model.Users, Teams: r.Model.Teams}
}

// saveTeamsFill writes a fill's result to path, readable by its owner only.
func saveTeamsFill(path string, res teamsFillResult) error {
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return fmt.Errorf("teams fill result encode failed: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("teams fill result write failed: %w", err)
	}
	return nil
}

// loadTeamsFill reads a fill's result from path.
func loadTeamsFill(path string) (teamsFillResult, error) {
	var res teamsFillResult
	data, err := os.ReadFile(path)
	if err != nil {
		return res, fmt.Errorf("teams fill result read failed: %w", err)
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return res, fmt.Errorf("teams fill result decode failed: %w", err)
	}
	return res, nil
}

// teamsAppToken exchanges the filler registration's secret for an app token
// with the client credentials grant at authority, such as
// https://login.microsoftonline.com. It clears the secret before it returns
// and never logs it.
func teamsAppToken(ctx context.Context, doer httputil.Doer, authority, tenant, clientID string, secret *string,
) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", *secret)
	form.Set("scope", "https://graph.microsoft.com/.default")
	*secret = ""
	encoded := form.Encode()
	form.Del("client_secret")
	endpoint := strings.TrimRight(authority, "/") + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
	resp, body, err := httputil.Do(ctx, doer, teamsFillRetries, nil, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(encoded))
		if err != nil {
			return nil, fmt.Errorf("new request: %w", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	})
	if err != nil {
		return "", fmt.Errorf("%w: app token: %w", ErrFill, err)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || resp.StatusCode != http.StatusOK || tok.AccessToken == "" {
		return "", fmt.Errorf("%w: app token: status %d: %s %s", ErrFill, resp.StatusCode, tok.Error, tok.Description)
	}
	return tok.AccessToken, nil
}

// call sends one Graph request with a JSON body and decodes a JSON answer into
// out. A status outside accept is an error carrying Microsoft's error body.
// The request body is zeroed once sent, since a user create carries a password.
func (f *teamsFiller) call(ctx context.Context, method, path string, body, out any, accept ...int,
) (*http.Response, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("%w: %s %s: encode: %w", ErrFill, method, path, err)
		}
	}
	defer clear(payload)
	token, err := f.tokens.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: token: %w", ErrFill, err)
	}
	resp, answer, err := httputil.Do(ctx, f.http, teamsFillRetries, nil, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, method, f.base+"/v1.0"+path, stdbytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("new request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s %s: %w", ErrFill, method, path, err)
	}
	if !slices.Contains(accept, resp.StatusCode) {
		return resp, fmt.Errorf("%w: %s %s: status %d: %s", ErrFill, method, path, resp.StatusCode,
			strings.TrimSpace(string(answer[:min(len(answer), 600)])))
	}
	if out != nil && len(answer) > 0 && resp.StatusCode != http.StatusNotFound {
		if err := json.Unmarshal(answer, out); err != nil {
			return resp, fmt.Errorf("%w: %s %s: decode: %w", ErrFill, method, path, err)
		}
	}
	return resp, nil
}

// userBind returns the OData bind of the directory user id.
func (f *teamsFiller) userBind(id string) string {
	return f.base + "/v1.0/users('" + id + "')"
}

// fill writes model into the tenant: its users, licensed and placed in the
// org chart, then each team and standard channel in migration mode with the
// messages imported under their original times and authors, then completes
// the migration and adds every person to every team. It refuses a tenant that
// already holds any team. Tenant ids replace the model's, and the result maps
// the one to the other.
func (f *teamsFiller) fill(ctx context.Context, model *fakeapi.Graph) (teamsFillResult, error) {
	res := teamsFillResult{
		Users: map[string]string{}, Teams: map[string]string{}, Channels: map[string]string{},
		Model: teamsFillModel{Tenant: model.Tenant, Users: model.Users, Teams: model.Teams},
	}
	byName, earliest, err := checkFillModel(model)
	if err != nil {
		return res, err
	}
	if res.Tenant, res.Domain, err = f.organization(ctx); err != nil {
		return res, err
	}
	var existing struct {
		Value []json.RawMessage `json:"value"`
	}
	if _, err := f.call(ctx, http.MethodGet, "/teams?$top=1", nil, &existing, http.StatusOK); err != nil {
		return res, err
	}
	if len(existing.Value) > 0 {
		return res, fmt.Errorf("%w: refusing to fill %s", ErrTenantNotEmpty, res.Tenant)
	}
	found, err := f.existingUsers(ctx, model, res.Domain)
	if err != nil {
		return res, err
	}
	sku, err := f.sku(ctx, len(model.Users)-len(found))
	if err != nil {
		return res, err
	}
	admin, err := f.adminID(ctx)
	if err != nil {
		return res, err
	}
	if err := f.users(ctx, model, res, sku, found); err != nil {
		return res, err
	}
	for _, t := range model.Teams {
		if err := f.team(ctx, t, earliest, res); err != nil {
			return res, err
		}
	}
	if err := f.importAll(ctx, model, res, byName); err != nil {
		return res, err
	}
	return res, f.finish(ctx, model, res, admin)
}

// adminID returns the directory id of the admin who owns every team.
func (f *teamsFiller) adminID(ctx context.Context) (string, error) {
	var admin struct {
		ID string `json:"id"`
	}
	if _, err := f.call(ctx, http.MethodGet, "/users/"+url.PathEscape(f.admin), nil, &admin,
		http.StatusOK); err != nil {
		return "", fmt.Errorf("admin %s: %w", f.admin, err)
	}
	return admin.ID, nil
}

// finish completes the migration of every team of model the fill created and
// adds the admin and everyone else to it. A fill that stopped while finishing
// is carried on from its saved result by calling finish again.
func (f *teamsFiller) finish(ctx context.Context, model *fakeapi.Graph, res teamsFillResult, admin string,
) error {
	for _, t := range model.Teams {
		if err := f.complete(ctx, t, admin, model, res); err != nil {
			return err
		}
	}
	return nil
}

// checkFillModel refuses what the fill cannot write as it is: a removed user,
// a manager outside the company, a reply, a deleted or app message, a channel
// that is not standard, a mention of a name that is not one person, and two
// messages in a channel at the same millisecond, which Microsoft refuses and
// the fill never nudges. It returns each display name's user id and the
// earliest message time.
func checkFillModel(model *fakeapi.Graph) (map[string]string, time.Time, error) {
	ids := make(map[string]bool, len(model.Users))
	byName := make(map[string]string, len(model.Users))
	twice := map[string]bool{}
	for _, u := range model.Users {
		local, _, ok := strings.Cut(u.UserPrincipalName, "@")
		if u.Removed || !ok || local == "" || ids[u.ID] {
			return nil, time.Time{}, fmt.Errorf("%w: user %s must be present, once, with a sign-in name",
				ErrFillModel, u.ID)
		}
		ids[u.ID] = true
		if _, ok := byName[u.DisplayName]; ok {
			twice[u.DisplayName] = true
		}
		byName[u.DisplayName] = u.ID
	}
	for _, u := range model.Users {
		if u.ManagerID != "" && !ids[u.ManagerID] {
			return nil, time.Time{}, fmt.Errorf("%w: manager %s of %s is not in the company", ErrFillModel,
				u.ManagerID, u.ID)
		}
	}
	var earliest time.Time
	for _, t := range model.Teams {
		for _, ch := range t.Channels {
			if ch.Hidden || (ch.MembershipType != "" && ch.MembershipType != "standard") {
				return nil, time.Time{}, fmt.Errorf("%w: channel %s is not standard", ErrFillModel, ch.ID)
			}
			seen := map[int64]bool{}
			for _, m := range ch.Messages {
				switch {
				case (m.Type != "" && m.Type != "message") || m.Deleted || len(m.Replies) > 0 ||
					m.Subject != "" || len(m.Attachments) > 0:
					return nil, time.Time{}, fmt.Errorf("%w: message %s is not a plain root", ErrFillModel, m.ID)
				case !ids[m.FromUserID] || (m.FromIdentity != "" && m.FromIdentity != "aadUser"):
					return nil, time.Time{}, fmt.Errorf("%w: message %s has no author in the company",
						ErrFillModel, m.ID)
				case seen[m.Created.UnixMilli()]:
					return nil, time.Time{}, fmt.Errorf("%w: channel %s has two messages at %s", ErrFillModel,
						ch.ID, m.Created.Format(teamsFillTime))
				}
				seen[m.Created.UnixMilli()] = true
				for _, tag := range teamsAtPattern.FindAllStringSubmatch(m.HTML, -1) {
					name := html.UnescapeString(tag[2])
					if _, ok := byName[name]; !ok || twice[name] {
						return nil, time.Time{}, fmt.Errorf("%w: message %s mentions %q, not one person",
							ErrFillModel, m.ID, name)
					}
				}
				if earliest.IsZero() || m.Created.Before(earliest) {
					earliest = m.Created
				}
			}
		}
	}
	if earliest.IsZero() {
		return nil, time.Time{}, fmt.Errorf("%w: the company has no messages", ErrFillModel)
	}
	return byName, earliest, nil
}

// organization returns the tenant's id and default verified domain.
func (f *teamsFiller) organization(ctx context.Context) (string, string, error) {
	var org struct {
		Value []struct {
			ID      string `json:"id"`
			Domains []struct {
				Name      string `json:"name"`
				IsDefault bool   `json:"isDefault"`
			} `json:"verifiedDomains"`
		} `json:"value"`
	}
	if _, err := f.call(ctx, http.MethodGet, "/organization", nil, &org, http.StatusOK); err != nil {
		return "", "", err
	}
	for _, o := range org.Value {
		for _, d := range o.Domains {
			if d.IsDefault {
				return o.ID, d.Name, nil
			}
		}
	}
	return "", "", fmt.Errorf("%w: the organization has no default verified domain", ErrFill)
}

// teamsServicePlan is one service a subscription includes.
type teamsServicePlan struct {
	// Name is the service plan's name, such as TEAMS1.
	Name string `json:"servicePlanName"`
}

// sku returns the subscription with Teams and the most free seats, which must
// cover need.
func (f *teamsFiller) sku(ctx context.Context, need int) (string, error) {
	var skus struct {
		Value []struct {
			ID       string `json:"skuId"`
			Status   string `json:"capabilityStatus"`
			Consumed int    `json:"consumedUnits"`
			Prepaid  struct {
				Enabled int `json:"enabled"`
			} `json:"prepaidUnits"`
			Plans []teamsServicePlan `json:"servicePlans"`
		} `json:"value"`
	}
	if _, err := f.call(ctx, http.MethodGet, "/subscribedSkus", nil, &skus, http.StatusOK); err != nil {
		return "", err
	}
	best, free := "", -1
	for _, s := range skus.Value {
		teams := slices.ContainsFunc(s.Plans, func(p teamsServicePlan) bool { return p.Name == teamsFillPlan })
		if s.Status == "Enabled" && teams && s.Prepaid.Enabled-s.Consumed > free {
			best, free = s.ID, s.Prepaid.Enabled-s.Consumed
		}
	}
	if free < need {
		return "", fmt.Errorf("%w: no subscription with Teams has %d free seats", ErrFill, need)
	}
	return best, nil
}

// existingUsers returns the tenant ids of the model users already in the
// tenant under its domain, keyed by model id, so a fill stopped after its users
// carries on with them rather than failing on their names.
func (f *teamsFiller) existingUsers(ctx context.Context, model *fakeapi.Graph, domain string,
) (map[string]string, error) {
	found := map[string]string{}
	for _, u := range model.Users {
		local, _, _ := strings.Cut(u.UserPrincipalName, "@")
		var user struct {
			ID string `json:"id"`
		}
		resp, err := f.call(ctx, http.MethodGet, "/users/"+url.PathEscape(local+"@"+domain), nil, &user,
			http.StatusOK, http.StatusNotFound)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK && user.ID != "" {
			found[u.ID] = user.ID
		}
	}
	return found, nil
}

// users creates each model user under the tenant's domain with a fresh
// password nobody sees, reuses the ones found already there, licenses them
// all, and then sets each manager.
func (f *teamsFiller) users(ctx context.Context, model *fakeapi.Graph, res teamsFillResult, sku string,
	found map[string]string,
) error {
	for i, u := range model.Users {
		local, _, _ := strings.Cut(u.UserPrincipalName, "@")
		if id, ok := found[u.ID]; ok {
			res.Users[u.ID] = id
			if err := f.license(ctx, id, sku); err != nil {
				return err
			}
			fmt.Fprintf(f.log, "teams fill: user %d of %d already there, licensed: %s\n", i+1,
				len(model.Users), local+"@"+res.Domain)
			continue
		}
		password, err := teamsPassword()
		if err != nil {
			return err
		}
		body := map[string]any{
			"accountEnabled": true, "displayName": u.DisplayName, "mailNickname": local,
			"userPrincipalName": local + "@" + res.Domain, "usageLocation": teamsFillUsageLocation,
			"passwordProfile": map[string]any{"forceChangePasswordNextSignIn": true, "password": password},
		}
		if u.JobTitle != "" {
			body["jobTitle"] = u.JobTitle
		}
		var created struct {
			ID string `json:"id"`
		}
		_, err = f.call(ctx, http.MethodPost, "/users", body, &created, http.StatusCreated)
		delete(body, "passwordProfile")
		if err != nil {
			return err
		}
		res.Users[u.ID] = created.ID
		if err := f.license(ctx, created.ID, sku); err != nil {
			return err
		}
		fmt.Fprintf(f.log, "teams fill: user %d of %d created and licensed: %s\n", i+1, len(model.Users),
			local+"@"+res.Domain)
	}
	for _, u := range model.Users {
		if u.ManagerID == "" {
			continue
		}
		ref := map[string]any{"@odata.id": f.base + "/v1.0/users/" + res.Users[u.ManagerID]}
		_, err := f.call(ctx, http.MethodPut, "/users/"+res.Users[u.ID]+"/manager/$ref", ref, nil,
			http.StatusNoContent, http.StatusOK)
		if err != nil {
			return err
		}
	}
	fmt.Fprintf(f.log, "teams fill: managers set\n")
	return nil
}

// license assigns sku to the user. Assigning a license the user already holds
// changes nothing.
func (f *teamsFiller) license(ctx context.Context, user, sku string) error {
	_, err := f.call(ctx, http.MethodPost, "/users/"+user+"/assignLicense", map[string]any{
		"addLicenses":    []any{map[string]any{"skuId": sku, "disabledPlans": []string{}}},
		"removeLicenses": []string{},
	}, nil, http.StatusOK)
	return err
}

// completeChannel takes one channel out of migration mode. Microsoft answers
// 400 for a channel already taken out, which counts as done, so finishing a
// team again carries on past its finished channels.
func (f *teamsFiller) completeChannel(ctx context.Context, team, channel string) error {
	path := "/teams/" + team + "/channels/" + channel + "/completeMigration"
	var answer struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	resp, err := f.call(ctx, http.MethodPost, path, nil, &answer, http.StatusNoContent, http.StatusOK,
		http.StatusBadRequest)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusBadRequest && !strings.Contains(answer.Error.Message, "already been finalized") {
		return fmt.Errorf("%w: POST %s: status 400: %s", ErrFill, path, answer.Error.Message)
	}
	return nil
}

// teamsPassword returns a random 24 character password meeting Microsoft's
// complexity rule. Nobody signs in with it, and it is never logged.
func teamsPassword() (string, error) {
	sets := []string{"ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnopqrstuvwxyz", "23456789", "!@#$%^*-_=+"}
	all := strings.Join(sets, "")
	pick := func(from string) (byte, error) {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(from))))
		if err != nil {
			return 0, fmt.Errorf("%w: password: %w", ErrFill, err)
		}
		return from[n.Int64()], nil
	}
	out := make([]byte, 0, 24)
	for i := range 24 {
		from := all
		if i < len(sets) {
			from = sets[i]
		}
		c, err := pick(from)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("%w: password: %w", ErrFill, err)
		}
		j := n.Int64()
		out[i], out[j] = out[j], out[i]
	}
	s := string(out)
	clear(out)
	return s, nil
}

// team creates one team in migration mode, then its channels in migration
// mode, waiting out the team's provisioning. Microsoft refuses members on a
// team created in migration mode, so the admin becomes its owner when the
// migration completes.
func (f *teamsFiller) team(ctx context.Context, t fakeapi.GraphTeam, earliest time.Time, res teamsFillResult,
) error {
	body := map[string]any{
		"@microsoft.graph.teamCreationMode": "migration",
		"template@odata.bind":               f.base + "/v1.0/teamsTemplates('standard')",
		"displayName":                       t.DisplayName,
		"description":                       t.DisplayName,
		"createdDateTime":                   earliest.Add(-48 * time.Hour).UTC().Format(teamsFillTime),
	}
	resp, err := f.call(ctx, http.MethodPost, "/teams", body, nil, http.StatusAccepted, http.StatusCreated)
	if err != nil {
		return err
	}
	found := teamsIDPattern.FindStringSubmatch(resp.Header.Get("Content-Location"))
	if found == nil {
		found = teamsIDPattern.FindStringSubmatch(resp.Header.Get("Location"))
	}
	if found == nil {
		return fmt.Errorf("%w: team %s: no team id in the answer's headers", ErrFill, t.DisplayName)
	}
	res.Teams[t.ID] = found[1]
	fmt.Fprintf(f.log, "teams fill: team %s created\n", t.DisplayName)
	for _, ch := range t.Channels {
		id, err := f.channel(ctx, found[1], ch, earliest)
		if err != nil {
			return err
		}
		res.Channels[ch.ID] = id
		fmt.Fprintf(f.log, "teams fill: channel %s / %s created\n", t.DisplayName, ch.DisplayName)
	}
	return nil
}

// channel creates one standard channel in migration mode, retrying on 404
// with a growing wait while the team is still provisioning.
func (f *teamsFiller) channel(ctx context.Context, team string, ch fakeapi.GraphChannel, earliest time.Time,
) (string, error) {
	body := map[string]any{
		"@microsoft.graph.channelCreationMode": "migration",
		"displayName":                          ch.DisplayName,
		"description":                          ch.Description,
		"membershipType":                       "standard",
		"createdDateTime":                      earliest.Add(-24 * time.Hour).UTC().Format(teamsFillTime),
	}
	deadline := time.Now().Add(f.provisionWait)
	wait := f.provisionStep
	for {
		var created struct {
			ID string `json:"id"`
		}
		resp, err := f.call(ctx, http.MethodPost, "/teams/"+team+"/channels", body, &created,
			http.StatusCreated, http.StatusOK, http.StatusNotFound)
		if err != nil {
			return "", err
		}
		if resp.StatusCode != http.StatusNotFound {
			return created.ID, nil
		}
		if time.Now().Add(wait).After(deadline) {
			return "", fmt.Errorf("%w: team %s did not accept channels within %s", ErrFill, team, f.provisionWait)
		}
		fmt.Fprintf(f.log, "teams fill: team %s is still provisioning, waiting %s\n", team, wait)
		if err := httputil.Sleep(ctx, wait); err != nil {
			return "", fmt.Errorf("%w: %w", ErrFill, err)
		}
		wait = min(2*wait, 20*time.Second)
	}
}

// importAll imports every channel's messages, several channels at once and
// each channel oldest first at the import pace. The first failure stops the rest.
func (f *teamsFiller) importAll(ctx context.Context, model *fakeapi.Graph, res teamsFillResult,
	byName map[string]string,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	sem := make(chan struct{}, teamsFillChannels)
	for _, t := range model.Teams {
		for _, ch := range t.Channels {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				continue
			}
			wg.Add(1)
			go func(team string, ch fakeapi.GraphChannel) {
				defer wg.Done()
				defer func() { <-sem }()
				if err := f.importChannel(ctx, team, ch, res, byName); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
					cancel()
				}
			}(res.Teams[t.ID], ch)
		}
	}
	wg.Wait()
	return first
}

// importChannel imports one channel's messages oldest first, no faster than
// the pace.
func (f *teamsFiller) importChannel(ctx context.Context, team string, ch fakeapi.GraphChannel,
	res teamsFillResult, byName map[string]string,
) error {
	msgs := slices.Clone(ch.Messages)
	slices.SortStableFunc(msgs, func(a, b fakeapi.GraphMessage) int { return a.Created.Compare(b.Created) })
	path := "/teams/" + team + "/channels/" + res.Channels[ch.ID] + "/messages"
	var last time.Time
	for _, m := range msgs {
		if err := httputil.Sleep(ctx, time.Until(last.Add(f.pace))); err != nil {
			return fmt.Errorf("%w: %w", ErrFill, err)
		}
		last = time.Now()
		if _, err := f.call(ctx, http.MethodPost, path, f.messageBody(m, res, byName), nil,
			http.StatusCreated, http.StatusOK); err != nil {
			return fmt.Errorf("message %s: %w", m.ID, err)
		}
	}
	fmt.Fprintf(f.log, "teams fill: channel %s imported (%d messages)\n", ch.DisplayName, len(msgs))
	return nil
}

// messageBody renders one model message as an import request: its time, its
// author by tenant id, its HTML body, and one mention per at tag.
func (f *teamsFiller) messageBody(m fakeapi.GraphMessage, res teamsFillResult, byName map[string]string,
) map[string]any {
	name := func(id string) string {
		i := slices.IndexFunc(res.Model.Users, func(u fakeapi.GraphUser) bool { return u.ID == id })
		return res.Model.Users[i].DisplayName
	}
	body := map[string]any{
		"createdDateTime": m.Created.UTC().Format(teamsFillTime),
		"from": map[string]any{"user": map[string]any{
			"id": res.Users[m.FromUserID], "displayName": name(m.FromUserID), "userIdentityType": "aadUser",
		}},
		"body": map[string]any{"contentType": "html", "content": m.HTML},
	}
	var mentions []any
	for _, tag := range teamsAtPattern.FindAllStringSubmatch(m.HTML, -1) {
		id, _ := strconv.Atoi(tag[1])
		text := html.UnescapeString(tag[2])
		mentions = append(mentions, map[string]any{
			"id": id, "mentionText": text,
			"mentioned": map[string]any{"user": map[string]any{
				"id": res.Users[byName[text]], "displayName": text, "userIdentityType": "aadUser",
			}},
		})
	}
	if len(mentions) > 0 {
		body["mentions"] = mentions
	}
	return body
}

// complete takes one team's channels, its General channel last, and then the
// team out of migration mode, where a 404 for the team means Microsoft needs no
// team step, then adds the admin as owner and everyone else as a member. A 409
// means the person is already on the team.
func (f *teamsFiller) complete(ctx context.Context, t fakeapi.GraphTeam, admin string, model *fakeapi.Graph,
	res teamsFillResult,
) error {
	team := res.Teams[t.ID]
	var general struct {
		ID string `json:"id"`
	}
	if _, err := f.call(ctx, http.MethodGet, "/teams/"+team+"/primaryChannel", nil, &general,
		http.StatusOK); err != nil {
		return err
	}
	channels := make([]string, 0, len(t.Channels)+1)
	for _, ch := range t.Channels {
		channels = append(channels, res.Channels[ch.ID])
	}
	for _, ch := range append(channels, general.ID) {
		if err := f.completeChannel(ctx, team, ch); err != nil {
			return err
		}
	}
	resp, err := f.call(ctx, http.MethodPost, "/teams/"+team+"/completeMigration", nil, nil,
		http.StatusNoContent, http.StatusOK, http.StatusNotFound)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		fmt.Fprintf(f.log, "teams fill: team %s needs no completion step\n", t.DisplayName)
	}
	add := func(id string, roles []string) error {
		_, err := f.call(ctx, http.MethodPost, "/teams/"+team+"/members", map[string]any{
			"@odata.type": "#microsoft.graph.aadUserConversationMember", "roles": roles,
			"user@odata.bind": f.userBind(id),
		}, nil, http.StatusCreated, http.StatusOK, http.StatusConflict)
		return err
	}
	if err := add(admin, []string{"owner"}); err != nil {
		return err
	}
	for _, u := range model.Users {
		if err := add(res.Users[u.ID], []string{}); err != nil {
			return err
		}
	}
	fmt.Fprintf(f.log, "teams fill: team %s completed with %d members\n", t.DisplayName, len(model.Users))
	return nil
}
