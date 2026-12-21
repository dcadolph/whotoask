package simorg

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
)

// testLogWriter sends each write to the test log.
type testLogWriter struct {
	// t is the test the lines belong to.
	t testing.TB
}

// Write logs p as one line.
func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// testTrialTenant returns an empty fake tenant like a new Microsoft 365 trial:
// an admin holding one of 25 seats, a default domain, a test filler secret,
// and teams that take a moment to provision.
func testTrialTenant() *fakeapi.Graph {
	const sku = "sku-basic"
	return &fakeapi.Graph{
		Tenant: "tenant-trial", ClientID: "filler-1", AppSecret: "filler-secret",
		Domain: "trialco.onmicrosoft.com", ProvisionDelay: 2,
		Skus: []fakeapi.GraphSku{{
			ID: sku, PartNumber: "O365_BUSINESS_ESSENTIALS", Units: 25, Consumed: 1,
			ServicePlans: []string{"EXCHANGE_S_STANDARD", "TEAMS1"},
		}},
		Users: []fakeapi.GraphUser{{
			ID: "admin-0", DisplayName: "Trial Admin", Mail: "admin@trialco.onmicrosoft.com",
			UserPrincipalName: "admin@trialco.onmicrosoft.com", UsageLocation: "US", Licenses: []string{sku},
		}},
	}
}

// testFill fills tenant with model through the fake, signing in as the test
// filler, and returns the result with the fill's error.
func testFill(t *testing.T, tenant *fakeapi.Graph, model *fakeapi.Graph) (teamsFillResult, error) {
	t.Helper()
	srv := tenant.Server()
	t.Cleanup(srv.Close)
	ctx := context.Background()
	secret := tenant.AppSecret
	token, err := teamsAppToken(ctx, srv.Client(), srv.URL, tenant.Tenant, tenant.ClientID, &secret)
	if err != nil {
		t.Fatalf("app token: %v", err)
	}
	if secret != "" {
		t.Error("the secret was not cleared after the token exchange")
	}
	f := newTeamsFiller(srv.URL, graph.TokenSourceFunc(func(context.Context) (string, error) {
		return token, nil
	}), srv.Client(), "admin@trialco.onmicrosoft.com", testLogWriter{t})
	f.provisionStep = 10 * time.Millisecond
	return f.fill(ctx, model)
}

// teamsReadFake reads fake with the Teams connector, signed in with the
// delegated scopes the product asks for.
func teamsReadFake(t testing.TB, fake *fakeapi.Graph) []connector.Record {
	t.Helper()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	client := graph.New(fake.IssueToken(graph.Scopes), graph.WithBaseURL(srv.URL),
		graph.WithHTTPClient(srv.Client()), graph.WithPace(0))
	recs, err := connector.NewTeams(client, connector.TeamsOptions{}).Fetch(context.Background())
	if err != nil {
		t.Fatalf("teams: %v", err)
	}
	return recs
}

// teamsFakeChannelLink is the web link the fake gives the channel id.
func teamsFakeChannelLink(id string) string {
	return "https://teams.example/l/channel/" + url.PathEscape(id)
}

// teamsMapBack rewrites records read from a filled tenant into the model's
// terms: directory ids back to model ids, the tenant's domain and id back to
// the model's, and each team's General channel dropped, since the model has
// none. A channel id is mapped when it is the tenant's id for the channel of
// that name. A channel link is mapped when it is the fake's link for the channel's
// tenant id, or, live, when it contains that id at all.
func teamsMapBack(recs []connector.Record, res teamsFillResult, live bool) []connector.Record {
	users := make(map[string]string, len(res.Users))
	for m, d := range res.Users {
		users[d] = m
	}
	channelOf := map[string]string{}
	for _, tm := range res.Model.Teams {
		for _, ch := range tm.Channels {
			channelOf[tm.DisplayName+" / "+ch.DisplayName] = ch.ID
		}
	}
	_, modelDomain, _ := strings.Cut(res.Model.Users[0].UserPrincipalName, "@")
	domain := func(s string) string {
		if head, ok := strings.CutSuffix(strings.ToLower(s), "@"+strings.ToLower(res.Domain)); ok {
			return head + "@" + modelDomain
		}
		return s
	}
	id := func(s string) string {
		if m, ok := users[s]; ok {
			return m
		}
		return s
	}
	out := make([]connector.Record, 0, len(recs))
	for _, r := range recs {
		if r.Kind == connector.KindChannel && strings.HasSuffix(r.Name, " / General") {
			continue
		}
		r.PersonID = id(r.PersonID)
		r.Email = domain(r.Email)
		r.AltIDs = slices.Clone(r.AltIDs)
		for i := range r.AltIDs {
			r.AltIDs[i] = domain(r.AltIDs[i])
		}
		r.Members = slices.Clone(r.Members)
		for i := range r.Members {
			r.Members[i] = id(r.Members[i])
		}
		switch r.Kind {
		case connector.KindChannel:
			m, ok := channelOf[r.Name]
			d := res.Channels[m]
			if ok && r.ChannelID == d {
				r.ChannelID = m
			}
			if ok && (r.Link == teamsFakeChannelLink(d) ||
				(live && (strings.Contains(r.Link, d) || strings.Contains(r.Link, url.QueryEscape(d))))) {
				r.Link = teamsFakeChannelLink(m)
			}
		case connector.KindPerson:
			if u, err := url.Parse(r.Link); err == nil && r.Link != "" {
				q := u.Query()
				if q.Get("tenantId") == res.Tenant {
					r.Link = "https://teams.microsoft.com/l/chat/0/0?tenantId=" + url.QueryEscape(res.Model.Tenant) +
						"&users=" + url.QueryEscape(domain(q.Get("users")))
				}
			}
		}
		out = append(out, r)
	}
	return out
}

// teamsSortRecords orders records so two reads compare regardless of the
// order ids sort in.
func teamsSortRecords(recs []connector.Record) []connector.Record {
	out := slices.Clone(recs)
	slices.SortStableFunc(out, func(a, b connector.Record) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name),
			strings.Compare(a.PersonID, b.PersonID), strings.Compare(a.Link, b.Link))
	})
	return out
}

// teamsOnlyIndex indexes records alone, the way a Teams-only company is read.
func teamsOnlyIndex(recs []connector.Record) *index.Index {
	ix := index.New()
	ix.Add(recs)
	ix.AutoJoin()
	ix.Canonicalize()
	return ix
}

// compareTeamsFill compares a read of the filled tenant, got, with a read of
// the same company from the fake, want: the records field by field after the
// id and domain mapping, then each subject's top three people on a Teams-only
// index of each read. It returns every difference found.
func compareTeamsFill(t *testing.T, want, got []connector.Record, res teamsFillResult, live bool) []string {
	t.Helper()
	var problems []string
	mapped := teamsMapBack(got, res, live)
	if diff := gocmp.Diff(teamsSortRecords(want), teamsSortRecords(mapped), cmpopts.EquateEmpty()); diff != "" {
		problems = append(problems, fmt.Sprintf("records differ (-fake +tenant):\n%s", diff))
	}
	wantIx, gotIx := teamsOnlyIndex(want), teamsOnlyIndex(got)
	named := 0
	for _, sub := range subjects {
		w := topThree(t, wantIx, sub.Topic)
		g := topThree(t, gotIx, sub.Topic)
		for i := range g {
			g[i] = teamsMapID(g[i], res)
		}
		slices.Sort(g)
		if len(w) > 0 {
			named++
		}
		if diff := gocmp.Diff(w, g, cmpopts.EquateEmpty()); diff != "" {
			problems = append(problems, fmt.Sprintf("top three for %q differ (-fake +tenant):\n%s", sub.Topic, diff))
		}
	}
	if named < teamsTrialSpec().Channels {
		problems = append(problems, fmt.Sprintf("the fake names somebody for %d subjects, want at least %d",
			named, teamsTrialSpec().Channels))
	}
	return problems
}

// teamsMapID maps one person id from an index of the tenant's records back to
// the model's: the tenant's domain to the model's, and a directory id to the
// model id, in the lower case the index keys people by.
func teamsMapID(s string, res teamsFillResult) string {
	_, modelDomain, _ := strings.Cut(res.Model.Users[0].UserPrincipalName, "@")
	if head, ok := strings.CutSuffix(s, "@"+strings.ToLower(res.Domain)); ok {
		return head + "@" + strings.ToLower(modelDomain)
	}
	for m, d := range res.Users {
		if strings.Contains(s, strings.ToLower(d)) {
			return strings.ReplaceAll(s, strings.ToLower(d), strings.ToLower(m))
		}
	}
	return s
}

// TestTeamsTrialCompany checks the trial company fits the trial: its people
// and the admin within 25 seats, everyone present, names that are one person
// each, ten of the thirteen teams holding a channel, and a few hundred messages.
func TestTeamsTrialCompany(t *testing.T) {
	t.Parallel()
	_, model := teamsTrialModel()
	if n := len(model.Users) + 1; n > 25 {
		t.Errorf("people with the admin = %d, want at most 25", n)
	}
	names := map[string]bool{}
	for _, u := range model.Users {
		if u.Removed {
			t.Errorf("%s is removed, want everyone present", u.ID)
		}
		if names[u.DisplayName] {
			t.Errorf("%q names two people", u.DisplayName)
		}
		names[u.DisplayName] = true
	}
	withChannel, messages := 0, 0
	for _, tm := range model.Teams {
		if len(tm.Channels) > 0 {
			withChannel++
		}
		for _, ch := range tm.Channels {
			messages += len(ch.Messages)
		}
	}
	if diff := gocmp.Diff(13, len(model.Teams)); diff != "" {
		t.Errorf("teams (-want +got):\n%s", diff)
	}
	if withChannel < 10 {
		t.Errorf("teams with a channel = %d, want at least 10", withChannel)
	}
	if messages < 300 || messages > 600 {
		t.Errorf("messages = %d, want a few hundred", messages)
	}
	if _, _, err := checkFillModel(model); err != nil {
		t.Errorf("checkFillModel: %v", err)
	}
}

// TestTeamsFillMatchesFake writes the trial company into an empty fake tenant
// the way the live fill writes a real one, then reads that tenant and the
// same company served straight from the fake with the Teams connector. The
// two reads must be the same records after the id and domain mapping, and
// name the same top three people for every subject. A second fill into the
// now full tenant must be refused.
func TestTeamsFillMatchesFake(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("imports the trial company at Microsoft's pace")
	}
	c, model := teamsTrialModel()
	tenant := testTrialTenant()
	res, err := testFill(t, tenant, model)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}

	path := filepath.Join(t.TempDir(), "fill.json")
	if err := saveTeamsFill(path, res); err != nil {
		t.Fatalf("save: %v", err)
	}
	saved, err := loadTeamsFill(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	checkFilledTenant(t, tenant, model, res)
	if _, err := testFill(t, tenant, model); !errors.Is(err, ErrTenantNotEmpty) {
		t.Errorf("second fill error = %v, want %v", err, ErrTenantNotEmpty)
	}

	fake, srv := teamsServerFor(c.people, c.channels, c.history)
	srv.Close()
	want := teamsReadFake(t, fake)
	got := teamsReadFake(t, tenant)
	for _, p := range compareTeamsFill(t, want, got, saved, false) {
		t.Error(p)
	}
	if diff := gocmp.Diff(teamsSortRecords(want), teamsSortRecords(teamsReadFake(t, saved.fake())),
		cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("the saved model reads differently (-company +saved):\n%s", diff)
	}
}

// TestTeamsFillResumesAfterUsers checks a fill that stopped after writing its
// people carries on with them: it finds each one by sign-in name, needs no new
// seats for them, and creates nobody twice.
func TestTeamsFillResumesAfterUsers(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("imports the trial company at Microsoft's pace")
	}
	_, model := teamsTrialModel()
	tenant := testTrialTenant()
	for i, u := range model.Users {
		local, _, _ := strings.Cut(u.UserPrincipalName, "@")
		tenant.Users = append(tenant.Users, fakeapi.GraphUser{
			ID: fmt.Sprintf("earlier-%d", i), DisplayName: u.DisplayName,
			Mail: local + "@trialco.onmicrosoft.com", UserPrincipalName: local + "@trialco.onmicrosoft.com",
			UsageLocation: "US", Licenses: []string{"sku-basic"},
		})
	}
	tenant.Skus[0].Consumed += len(model.Users)
	res, err := testFill(t, tenant, model)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	if got, want := len(tenant.Users), 1+len(model.Users); got != want {
		t.Errorf("tenant holds %d users, want %d", got, want)
	}
	for i, u := range model.Users {
		if got, want := res.Users[u.ID], fmt.Sprintf("earlier-%d", i); got != want {
			t.Errorf("%s maps to %q, want the earlier user %q", u.ID, got, want)
		}
	}
	checkFilledTenant(t, tenant, model, res)
}

// TestTeamsFinishAgain checks finishing a filled tenant a second time counts
// its finished channels as done instead of failing on them.
func TestTeamsFinishAgain(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("imports the trial company at Microsoft's pace")
	}
	_, model := teamsTrialModel()
	tenant := testTrialTenant()
	res, err := testFill(t, tenant, model)
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	tenant.Teams[0].Migrating = true
	srv := tenant.Server()
	t.Cleanup(srv.Close)
	ctx := context.Background()
	secret := tenant.AppSecret
	token, err := teamsAppToken(ctx, srv.Client(), srv.URL, tenant.Tenant, tenant.ClientID, &secret)
	if err != nil {
		t.Fatalf("app token: %v", err)
	}
	f := newTeamsFiller(srv.URL, graph.TokenSourceFunc(func(context.Context) (string, error) {
		return token, nil
	}), srv.Client(), "admin@trialco.onmicrosoft.com", testLogWriter{t})
	first := slices.IndexFunc(model.Teams, func(m fakeapi.GraphTeam) bool {
		return res.Teams[m.ID] == tenant.Teams[0].ID
	})
	if err := f.complete(ctx, model.Teams[first], "admin-0", model, res); err != nil {
		t.Fatalf("finish again: %v", err)
	}
	if tenant.Teams[0].Migrating {
		t.Error("the team is still migrating")
	}
}

// checkFilledTenant checks what the fill left in the tenant: every person
// under the tenant's domain, licensed, under their manager, and on every team,
// every team and channel out of migration with the admin owning each team.
func checkFilledTenant(t *testing.T, tenant, model *fakeapi.Graph, res teamsFillResult) {
	t.Helper()
	byID := map[string]fakeapi.GraphUser{}
	for _, u := range tenant.Users {
		byID[u.ID] = u
	}
	for _, u := range model.Users {
		got, ok := byID[res.Users[u.ID]]
		local, _, _ := strings.Cut(u.UserPrincipalName, "@")
		switch {
		case !ok:
			t.Errorf("%s was not created", u.ID)
			continue
		case got.UserPrincipalName != local+"@trialco.onmicrosoft.com":
			t.Errorf("%s sign-in name = %q", u.ID, got.UserPrincipalName)
		case !slices.Equal(got.Licenses, []string{"sku-basic"}):
			t.Errorf("%s licenses = %v", u.ID, got.Licenses)
		case u.ManagerID != "" && got.ManagerID != res.Users[u.ManagerID]:
			t.Errorf("%s manager = %q, want %q", u.ID, got.ManagerID, res.Users[u.ManagerID])
		}
	}
	if diff := gocmp.Diff(len(model.Teams), len(tenant.Teams)); diff != "" {
		t.Errorf("teams (-want +got):\n%s", diff)
	}
	for _, tm := range tenant.Teams {
		if tm.Migrating || !slices.Contains(tm.Owners, "admin-0") || len(tm.Members) != len(model.Users) {
			t.Errorf("team %s: migrating %v, owners %v, %d members", tm.DisplayName, tm.Migrating, tm.Owners,
				len(tm.Members))
		}
		for _, ch := range tm.Channels {
			if ch.Migrating {
				t.Errorf("channel %s / %s is still migrating", tm.DisplayName, ch.DisplayName)
			}
		}
	}
}

// TestCheckFillModel checks the fill refuses a company it cannot write as it is.
func TestCheckFillModel(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	base := func() *fakeapi.Graph {
		return &fakeapi.Graph{
			Users: []fakeapi.GraphUser{
				{ID: "U1", DisplayName: "Ana Silva", UserPrincipalName: "ana@example.com"},
				{ID: "U2", DisplayName: "Omar Ito", UserPrincipalName: "omar@example.com", ManagerID: "U1"},
			},
			Teams: []fakeapi.GraphTeam{{ID: "T1", DisplayName: "Ledger", Channels: []fakeapi.GraphChannel{{
				ID: "C1", DisplayName: "billing", Messages: []fakeapi.GraphMessage{
					{ID: "m1", Created: at, FromUserID: "U1", HTML: `<p>hi <at id="0">Omar Ito</at></p>`},
					{ID: "m2", Created: at.Add(time.Second), FromUserID: "U2", HTML: "<p>hello</p>"},
				},
			}}}},
		}
	}
	msg := func(g *fakeapi.Graph) *fakeapi.GraphMessage { return &g.Teams[0].Channels[0].Messages[1] }
	tests := []struct {
		Want   error
		Change func(g *fakeapi.Graph)
	}{{ // Test 0: A company it can write.
		Want: nil, Change: func(*fakeapi.Graph) {},
	}, { // Test 1: A removed user.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { g.Users[1].Removed = true },
	}, { // Test 2: A manager outside the company.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { g.Users[1].ManagerID = "U9" },
	}, { // Test 3: Two messages in a channel at one millisecond.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { msg(g).Created = at.Add(time.Microsecond) },
	}, { // Test 4: A reply.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { msg(g).Replies = []fakeapi.GraphMessage{{ID: "r"}} },
	}, { // Test 5: A message from an app.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { msg(g).FromUserID = "" },
	}, { // Test 6: A mention of nobody in the company.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { msg(g).HTML = `<at id="0">Nobody</at>` },
	}, { // Test 7: A private channel.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { g.Teams[0].Channels[0].MembershipType = "private" },
	}, { // Test 8: No messages at all.
		Want: ErrFillModel, Change: func(g *fakeapi.Graph) { g.Teams[0].Channels[0].Messages = nil },
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			g := base()
			test.Change(g)
			if _, _, err := checkFillModel(g); !errors.Is(err, test.Want) {
				t.Errorf("checkFillModel error = %v, want %v", err, test.Want)
			}
		})
	}
}

// TestTeamsAppToken checks the client credentials exchange: the right secret
// gets a token, a wrong one is refused, and the secret is cleared either way.
func TestTeamsAppToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want   error
		Secret string
	}{{ // Test 0: The registered secret.
		Want: nil, Secret: "filler-secret",
	}, { // Test 1: A wrong secret.
		Want: ErrFill, Secret: "wrong",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			tenant := testTrialTenant()
			srv := tenant.Server()
			defer srv.Close()
			secret := test.Secret
			token, err := teamsAppToken(context.Background(), srv.Client(), srv.URL, tenant.Tenant,
				tenant.ClientID, &secret)
			if !errors.Is(err, test.Want) {
				t.Errorf("error = %v, want %v", err, test.Want)
			}
			if secret != "" || strings.Contains(fmt.Sprint(err), test.Secret) {
				t.Error("the secret was kept or reported")
			}
			if (err == nil) == (token == "") {
				t.Errorf("token %q with error %v", token, err)
			}
		})
	}
}
