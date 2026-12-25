package connector

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dcadolph/whotoask/internal/confluence"
)

// cloudWiki serves a Confluence Cloud site from the body given for each path. A
// path with no body of its own is empty, and an empty body is not found.
func cloudWiki(t *testing.T, bodies map[string]string) *confluence.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if id := r.URL.Query().Get("accountId"); id != "" {
			body, ok = bodies[id]
		}
		switch {
		case ok && body == "":
			w.WriteHeader(http.StatusNotFound)
		case ok:
			io.WriteString(w, body)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	return confluence.New(srv.URL, "a@x.com", "t")
}

// TestConfluenceCloudFirstRefreshCountsOnce verifies the first refresh after a
// full read of a Cloud site leaves out the page that read already counted,
// though the two come from different endpoints.
func TestConfluenceCloudFirstRefreshCountsOnce(t *testing.T) {
	t.Parallel()
	client := cloudWiki(t, map[string]string{
		"/wiki/api/v2/pages": `{"results":[{"id":"1","title":"Ledger","spaceId":"9","authorId":"a1",` +
			`"version":{"authorId":"a1","createdAt":"2026-12-01T00:00:00Z"}}]}`,
		"/wiki/api/v2/spaces/9": `{"id":"9","key":"ENG","name":"Eng"}`,
		"a1":                    `{"accountId":"a1","displayName":"Ada"}`,
		"/wiki/rest/api/content/search": `{"results":[{"id":"1","title":"Ledger","space":{"key":"ENG"},` +
			`"version":{"by":{"accountId":"a1","displayName":"Ada"},"when":"2026-12-01T00:00:00Z"}}],"size":1}`,
	})
	first := NewConfluenceWithClient(client, ConfluenceOptions{})
	if recs, err := first.Fetch(context.Background()); err != nil || len(recs) != 1 {
		t.Fatalf("first Fetch = %v, %v, want Ada's record", recs, err)
	}
	second := NewConfluenceWithClient(client, ConfluenceOptions{Resume: first.Positions()})
	recs, err := second.Fetch(context.Background())
	if err != nil || len(recs) != 0 {
		t.Errorf("refresh with nothing changed = %+v, %v, want no records", recs, err)
	}
}

// TestConfluenceCloudMissingItemKeepsTheRest verifies a page, an account, or a
// space that is gone by the time its details are asked for does not cost the
// read, while a site with no page listing still fails it.
func TestConfluenceCloudMissingItemKeepsTheRest(t *testing.T) {
	t.Parallel()
	bodies := func(gone string) map[string]string {
		out := map[string]string{
			"/wiki/api/v2/pages": `{"results":[{"id":"1","title":"Ledger","spaceId":"9","authorId":"a1","version":{"authorId":"a1"}},` +
				`{"id":"2","title":"Payroll","spaceId":"8","authorId":"a2","version":{"authorId":"a2"}}]}`,
			"/wiki/api/v2/spaces/9": `{"id":"9","key":"ENG","name":"Eng"}`,
			"/wiki/api/v2/spaces/8": `{"id":"8","key":"OPS","name":"Ops"}`,
			"a1":                    `{"accountId":"a1","displayName":"Ada"}`,
			"a2":                    `{"accountId":"a2","displayName":"Bea"}`,
		}
		out[gone] = ""
		return out
	}
	for _, gone := range []string{"/wiki/api/v2/pages/2/labels", "/wiki/api/v2/spaces/8", "a2"} {
		t.Run(gone, func(t *testing.T) {
			t.Parallel()
			recs, err := NewConfluenceWithClient(cloudWiki(t, bodies(gone)), ConfluenceOptions{}).Fetch(context.Background())
			if err != nil || len(recs) != 2 {
				t.Errorf("Fetch = %+v, %v, want both writers", recs, err)
			}
		})
	}
	if _, err := NewConfluenceWithClient(cloudWiki(t, bodies("/wiki/api/v2/pages")), ConfluenceOptions{}).
		Fetch(context.Background()); err == nil {
		t.Error("a site with no page listing was read without an error")
	}
}
