package connector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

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

// TestConfluenceUnknownSpaceNeverWidens verifies a space key the site does not
// know is named and never turns into a read of every space, on a full read and on
// a refresh, on Cloud and on a Server site.
func TestConfluenceUnknownSpaceNeverWidens(t *testing.T) {
	t.Parallel()
	resume := map[string]Position{wholeSource: {Cursor: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}}
	tests := []struct {
		Resume      map[string]Position
		Spaces      []string
		WantUnknown []string
		WantSkipped []string
		WantPeople  int
		Server      bool
	}{{ // Test 0: No space by that key.
		Spaces: []string{"ENGG"}, WantUnknown: []string{"ENGG"},
	}, { // Test 1: One of two, so the other is read and this one is named.
		Spaces: []string{"ENGG", "ENG"}, WantSkipped: []string{"ENGG"}, WantPeople: 1,
	}, { // Test 2: A refresh of a space that is gone.
		Spaces: []string{"ENGG"}, Resume: resume, WantUnknown: []string{"ENGG"},
	}, { // Test 3: A Server site, which answers such a search with nothing.
		Spaces: []string{"ENGG"}, Server: true, WantUnknown: []string{"ENGG"},
	}, { // Test 4: A Server site with nothing in a space it knows.
		Spaces: []string{"EMPTY"}, Server: true, Resume: resume,
	}, { // Test 5: No space named reads every space.
		WantPeople: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			known := map[string]string{"ENG": "9", "HR": "8", "EMPTY": "7"}
			mux := http.NewServeMux()
			mux.HandleFunc("/wiki/api/v2/spaces", func(w http.ResponseWriter, r *http.Request) {
				key := r.URL.Query().Get("keys")
				if known[key] == "" {
					io.WriteString(w, `{"results":[]}`)
					return
				}
				fmt.Fprintf(w, `{"results":[{"id":%q,"key":%q}]}`, known[key], key)
			})
			mux.HandleFunc("/wiki/api/v2/pages", func(w http.ResponseWriter, r *http.Request) {
				var pages []string
				for _, id := range []string{"9", "8"} {
					if ids := r.URL.Query()["space-id"]; len(ids) == 0 || slices.Contains(ids, id) {
						pages = append(pages, fmt.Sprintf(`{"id":%q,"title":"Page","spaceId":%q,"authorId":"a%s"}`, id, id, id))
					}
				}
				io.WriteString(w, `{"results":[`+strings.Join(pages, ",")+`]}`)
			})
			mux.HandleFunc("/rest/api/content/search", func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, `{"results":[],"size":0}`)
			})
			mux.HandleFunc("/rest/api/space", func(w http.ResponseWriter, r *http.Request) {
				if known[r.URL.Query().Get("spaceKey")] == "" {
					io.WriteString(w, `{"results":[]}`)
					return
				}
				io.WriteString(w, `{"results":[{"key":"EMPTY"}]}`)
			})
			mux.HandleFunc("/wiki/rest/api/content/search", func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("searched for %q, want no search of a space that is gone", r.URL.Query().Get("cql"))
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{}`) })
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			client := confluence.New(srv.URL, "a@x.com", "t")
			if test.Server {
				client = confluence.NewServer(srv.URL, "")
			}
			var log bytes.Buffer
			c := NewConfluenceWithClient(client, ConfluenceOptions{Spaces: test.Spaces, Resume: test.Resume, Log: &log})
			recs, err := c.Fetch(context.Background())
			var unknown *confluence.UnknownSpaceError
			var keys []string
			if errors.As(err, &unknown) {
				keys = unknown.Keys
			} else if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if diff := cmp.Diff(test.WantUnknown, keys, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("unknown spaces (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSkipped, c.Skipped(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("skipped (-want +got):\n%s", diff)
			}
			if len(recs) != test.WantPeople {
				t.Errorf("records = %+v, want %d people", recs, test.WantPeople)
			}
			for _, key := range test.WantSkipped {
				if !strings.Contains(log.String(), "no space with the key "+key) {
					t.Errorf("log does not name %s:\n%s", key, log.String())
				}
			}
		})
	}
}
