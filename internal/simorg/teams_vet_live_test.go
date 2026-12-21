//go:build live

package simorg

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
)

// tracingDoer logs each request's path, status, time, and Retry-After, never a header it sent.
type tracingDoer struct {
	// t receives the lines.
	t *testing.T
	// next performs the request.
	next httputil.Doer
}

// Do performs req and logs how it went.
func (d tracingDoer) Do(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := d.next.Do(req)
	took := time.Since(start).Round(time.Millisecond)
	if err != nil {
		d.t.Logf("%8s ERR %s", took, req.URL.Path)
		return resp, err
	}
	d.t.Logf("%8s %d retry-after=%q bytes=%d %s", took, resp.StatusCode,
		resp.Header.Get("Retry-After"), resp.ContentLength, req.URL.Path)
	return resp, err
}

// liveClient returns a Graph client signed in as the admin, with every request traced.
func liveClient(t *testing.T) *graph.Client {
	t.Helper()
	env := liveEnv(t, engine.TeamsTenantEnv, engine.TeamsClientIDEnv, engine.TeamsRefreshTokenEnv)
	signIn, err := graph.NewSignIn(env[engine.TeamsTenantEnv], env[engine.TeamsClientIDEnv])
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	return graph.NewWithTokens(graph.NewRefresher(signIn, env[engine.TeamsRefreshTokenEnv], nil),
		graph.WithHTTPClient(tracingDoer{t: t, next: httputil.NewClient(time.Minute)}))
}

// TestLiveCatchUpTrace reads the filled tenant as a catch-up read with nothing new and logs
// where the time goes.
func TestLiveCatchUpTrace(t *testing.T) {
	res, err := loadTeamsFill(liveEnv(t, liveMapEnv)[liveMapEnv])
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	resume := map[string]connector.Position{}
	for _, id := range res.Channels {
		resume[id] = connector.Position{Cursor: time.Now().Add(-time.Hour)}
	}
	start := time.Now()
	_, err = connector.NewTeams(liveClient(t), connector.TeamsOptions{Log: testLogWriter{t}, Resume: resume}).
		Fetch(context.Background())
	if err != nil {
		t.Fatalf("teams: %v", err)
	}
	t.Logf("catch-up read took %s", time.Since(start).Round(time.Second))
}
