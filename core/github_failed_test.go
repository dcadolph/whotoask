package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fakeapi"
)

// failingGitHub answers for api.github.com, through the default transport, with
// acme/api and acme/web, 20 people each. It returns the status every request
// fails with, zero for none.
func failingGitHub(t *testing.T) *atomic.Int64 {
	t.Helper()
	gh := &fakeapi.GitHub{}
	for _, name := range []string{"api", "web"} {
		contributors := map[string]int{}
		for i := range 20 {
			contributors[fmt.Sprintf("%s-dev%d", name, i)] = 5
		}
		gh.Repos = append(gh.Repos, fakeapi.GitHubRepo{Owner: "acme", Name: name, Contributors: contributors})
	}
	good := gh.Server()
	t.Cleanup(good.Close)
	fail := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(fail.Load()); code != 0 {
			w.WriteHeader(code)
			return
		}
		good.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatal("the default transport is not an *http.Transport")
	}
	dial, proxy := transport.DialTLSContext, transport.Proxy
	transport.DialTLSContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	transport.Proxy = nil
	t.Cleanup(func() { transport.DialTLSContext, transport.Proxy = dial, proxy })
	return fail
}

// statusPeople returns how many people h holds.
func statusPeople(t *testing.T, h *Handle) int {
	t.Helper()
	raw, err := h.Status(3000)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var status struct {
		People int `json:"people"`
	}
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	return status.People
}

// TestGitHubFailedReadKeepsPeople verifies an index and a refresh that read no
// repository fail, say why in GitHub's own words, and leave everyone GitHub held
// in place.
func TestGitHubFailedReadKeepsPeople(t *testing.T) {
	fail := failingGitHub(t)
	const args = "--repo\nacme/api\n--repo\nacme/web\n--full"
	tests := []struct {
		Want string
		Code int64
	}{{ // Test 0: A rejected token.
		Code: http.StatusUnauthorized, Want: "GitHub rejected the token (HTTP 401)",
	}, { // Test 1: No repository the token can see.
		Code: http.StatusNotFound, Want: "GitHub returned not found (HTTP 404) at https://api.github.com/repos/acme/",
	}, { // Test 2: An outage.
		Code: http.StatusBadGateway, Want: "GitHub had a problem on its end (HTTP 502)",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			fail.Store(0)
			h, err := Open(filepath.Join(t.TempDir(), "data"), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			h.SetSecrets(mapSecrets{engine.GitHubTokenEnv: "tok"})
			if _, err := h.Index("github", args, 1000, false); err != nil {
				t.Fatalf("Index: %v", err)
			}
			before := statusPeople(t, h)
			fail.Store(test.Code)
			if raw, err := h.Index("github", args, 2000, false); err == nil || !strings.Contains(err.Error(), test.Want) {
				t.Errorf("Index = %s, %v, want an error that says %q", raw, err, test.Want)
			}
			raw, err := h.Refresh("", 30000, true, false)
			if err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			if !strings.Contains(raw, `"ok":false`) || !strings.Contains(raw, test.Want) {
				t.Errorf("Refresh = %s, want a failure that says %q", raw, test.Want)
			}
			if after := statusPeople(t, h); before == 0 || after != before {
				t.Errorf("people = %d, want the %d held before", after, before)
			}
		})
	}
}
