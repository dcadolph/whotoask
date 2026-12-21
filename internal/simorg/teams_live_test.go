//go:build live

package simorg

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
)

// The live trial reads its settings from these variables. The fill signs in as
// the test filler registration with its client secret. The match signs in as
// the admin through the delegated Teams sign-in WhoToAsk keeps. The map file
// carries the fill's result from one run to the other.
const (
	// liveTenantEnv is the trial tenant's directory id or domain.
	liveTenantEnv = "WHOTOASK_LIVE_TENANT"
	// liveClientIDEnv is the test filler registration's application id.
	liveClientIDEnv = "WHOTOASK_LIVE_CLIENT_ID"
	// liveSecretEnv is the test filler registration's client secret.
	liveSecretEnv = "WHOTOASK_LIVE_CLIENT_SECRET"
	// liveAdminEnv is the admin's sign-in name, the owner of every team.
	liveAdminEnv = "WHOTOASK_LIVE_ADMIN"
	// liveMapEnv is the path of the JSON file holding the fill's result.
	liveMapEnv = "WHOTOASK_LIVE_MAP"
	// liveAuthority is the Microsoft identity platform root.
	liveAuthority = "https://login.microsoftonline.com"
	// liveGraph is the Microsoft Graph root.
	liveGraph = "https://graph.microsoft.com"
)

// liveEnv returns the named variables, skipping the test when any is unset.
func liveEnv(t *testing.T, names ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(names))
	var missing []string
	for _, name := range names {
		v := os.Getenv(name)
		if v == "" {
			missing = append(missing, name)
		}
		out[name] = v
	}
	if len(missing) > 0 {
		t.Skipf("live trial not configured: set %v", missing)
	}
	return out
}

// TestLiveFill writes the trial company into the real tenant through the test
// filler registration, which holds User.ReadWrite.All,
// LicenseAssignment.ReadWrite.All, Organization.Read.All, Team.Create,
// Team.ReadBasic.All, Channel.Create, TeamMember.ReadWrite.All, and
// Teamwork.Migrate.All. It refuses a tenant that already holds a team, and
// saves what it wrote to the map file, partway through when it stops early.
func TestLiveFill(t *testing.T) {
	env := liveEnv(t, liveTenantEnv, liveClientIDEnv, liveSecretEnv, liveAdminEnv, liveMapEnv)
	secret := env[liveSecretEnv]
	delete(env, liveSecretEnv)
	if err := os.Unsetenv(liveSecretEnv); err != nil {
		t.Fatalf("clear %s: %v", liveSecretEnv, err)
	}
	ctx := context.Background()
	doer := httputil.NewClient(time.Minute)
	token, err := teamsAppToken(ctx, doer, liveAuthority, env[liveTenantEnv], env[liveClientIDEnv], &secret)
	if err != nil {
		t.Fatalf("app token: %v", err)
	}
	_, model := teamsTrialModel()
	f := newTeamsFiller(liveGraph, graph.TokenSourceFunc(func(context.Context) (string, error) {
		return token, nil
	}), doer, env[liveAdminEnv], testLogWriter{t})
	res, err := f.fill(ctx, model)
	token = ""
	if len(res.Users) > 0 {
		if serr := saveTeamsFill(env[liveMapEnv], res); serr != nil {
			t.Errorf("save: %v", serr)
		}
	}
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	t.Logf("filled %s: %d users, %d teams, %d channels; result saved to %s", res.Domain, len(res.Users),
		len(res.Teams), len(res.Channels), env[liveMapEnv])
}

// TestLiveFinish carries on a live fill that stopped while finishing its
// teams, from the result it saved: it completes each team's migration and adds
// its people, signing in as the test filler.
func TestLiveFinish(t *testing.T) {
	env := liveEnv(t, liveTenantEnv, liveClientIDEnv, liveSecretEnv, liveAdminEnv, liveMapEnv)
	secret := env[liveSecretEnv]
	delete(env, liveSecretEnv)
	if err := os.Unsetenv(liveSecretEnv); err != nil {
		t.Fatalf("clear %s: %v", liveSecretEnv, err)
	}
	res, err := loadTeamsFill(env[liveMapEnv])
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	ctx := context.Background()
	doer := httputil.NewClient(time.Minute)
	token, err := teamsAppToken(ctx, doer, liveAuthority, env[liveTenantEnv], env[liveClientIDEnv], &secret)
	if err != nil {
		t.Fatalf("app token: %v", err)
	}
	f := newTeamsFiller(liveGraph, graph.TokenSourceFunc(func(context.Context) (string, error) {
		return token, nil
	}), doer, env[liveAdminEnv], testLogWriter{t})
	admin, err := f.adminID(ctx)
	if err == nil {
		err = f.finish(ctx, res.fake(), res, admin)
	}
	token = ""
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	t.Logf("finished %d teams in %s", len(res.Teams), res.Domain)
}

// onlyFilledTeams hides every team the fill did not make from the joined teams
// listing, so teams added to the tenant since do not count against the match.
type onlyFilledTeams struct {
	// next performs the request.
	next httputil.Doer
	// res is the saved fill.
	res teamsFillResult
}

// Do performs req, dropping unknown teams from a joined teams page.
func (d onlyFilledTeams) Do(req *http.Request) (*http.Response, error) {
	resp, err := d.next.Do(req)
	if err != nil || !strings.HasSuffix(req.URL.Path, "/me/joinedTeams") || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	var page map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, err
	}
	filled := map[string]bool{}
	for _, id := range d.res.Teams {
		filled[id] = true
	}
	teams, _ := page["value"].([]any)
	page["value"] = slices.DeleteFunc(teams, func(v any) bool {
		team, _ := v.(map[string]any)
		id, _ := team["id"].(string)
		return !filled[id]
	})
	body, err := json.Marshal(page)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(strings.NewReader(string(body)))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

// TestLiveTeamsMatchesFake reads the filled tenant with the Teams connector,
// signed in as the admin through the delegated sign-in WhoToAsk keeps, and
// compares it with the company the fill saved, served by the fake: the
// records after the id and domain mapping, then each subject's top three.
func TestLiveTeamsMatchesFake(t *testing.T) {
	env := liveEnv(t, engine.TeamsTenantEnv, engine.TeamsClientIDEnv, engine.TeamsRefreshTokenEnv, liveMapEnv)
	res, err := loadTeamsFill(env[liveMapEnv])
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	signIn, err := graph.NewSignIn(env[engine.TeamsTenantEnv], env[engine.TeamsClientIDEnv],
		graph.WithAuthority(os.Getenv(engine.TeamsAuthorityEnv)))
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	client := graph.NewWithTokens(graph.NewRefresher(signIn, env[engine.TeamsRefreshTokenEnv], nil),
		graph.WithBaseURL(os.Getenv(engine.GraphURLEnv)),
		graph.WithHTTPClient(onlyFilledTeams{next: httputil.NewClient(time.Minute), res: res}))
	got, err := connector.NewTeams(client, connector.TeamsOptions{Log: testLogWriter{t}}).
		Fetch(context.Background())
	if err != nil {
		t.Fatalf("teams: %v", err)
	}
	want := teamsReadFake(t, res.fake())
	for _, p := range compareTeamsFill(t, want, got, res, true) {
		t.Error(p)
	}
}
