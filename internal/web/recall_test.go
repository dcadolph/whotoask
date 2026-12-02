package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/recall"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// testRecallHandler builds a handler whose recall function answers for the user's own record
// with one conversation, and sets called when it runs.
func testRecallHandler(t *testing.T, called *bool) http.Handler {
	t.Helper()
	ask := func(_ context.Context, _, _, _ string, _ int) (resolve.Answer, error) {
		return resolve.Answer{}, nil
	}
	h, err := Handler(Config{
		Ask: ask,
		Recall: func(_ context.Context, query string, _ int) (recall.Answer, error) {
			*called = true
			return recall.Answer{
				Query:  query,
				Person: "jane@x.com",
				Episodes: []recall.Episode{{
					People: []recall.Person{{Name: "Billy Ray"}},
					Place:  "infra",
					Source: "slack",
				}},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	return h
}

// TestRecallAPI verifies the endpoint answers from the user's own record, with or without a
// topic, and refuses unread any request that names someone, even with an empty name.
func TestRecallAPI(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Target     string
		WantCode   int
		WantCalled bool
		WantBody   string
	}{{ // Test 0: A topic answers from your own record.
		Target: "/api/recall?q=certificate", WantCode: http.StatusOK, WantCalled: true, WantBody: "Billy Ray",
	}, { // Test 1: No topic is valid.
		Target: "/api/recall", WantCode: http.StatusOK, WantCalled: true,
	}, { // Test 2: Naming someone is refused unread.
		Target: "/api/recall?q=certificate&me=jane@x.com", WantCode: http.StatusBadRequest, WantBody: "takes no name",
	}, { // Test 3: An empty name is refused too.
		Target: "/api/recall?me=", WantCode: http.StatusBadRequest, WantBody: "takes no name",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var called bool
			h := testRecallHandler(t, &called)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.Target, nil))
			if diff := cmp.Diff(test.WantCode, rec.Code); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s\n%s", diff, rec.Body.String())
			}
			if diff := cmp.Diff(test.WantCalled, called); diff != "" {
				t.Errorf("recall called mismatch (-want +got):\n%s", diff)
			}
			if !strings.Contains(rec.Body.String(), test.WantBody) {
				t.Errorf("body = %s, want it to hold %q", rec.Body.String(), test.WantBody)
			}
			if !test.WantCalled {
				return
			}
			var got recall.Answer
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.Person != "jane@x.com" {
				t.Errorf("answer is for %q, want the own record jane@x.com", got.Person)
			}
		})
	}
}

// TestRecallAPIWithNoRecordTied verifies a recall with no record tied to the user answers 403
// and says recall answers only for the user's own record, rather than a server error.
func TestRecallAPIWithNoRecordTied(t *testing.T) {
	t.Parallel()
	ask := func(_ context.Context, _, _, _ string, _ int) (resolve.Answer, error) {
		return resolve.Answer{}, nil
	}
	h, err := Handler(Config{
		Ask: ask,
		Recall: func(context.Context, string, int) (recall.Answer, error) {
			return recall.Answer{}, fmt.Errorf("%w: no record is tied to you", ErrNoIdentity)
		},
	})
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/recall?q=certificate", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "own record") {
		t.Errorf("body = %s, want it to say own record", rec.Body.String())
	}
}

// TestRecallAPIDisabled verifies the endpoint is absent when recall is not
// configured, rather than answering with an empty result.
func TestRecallAPIDisabled(t *testing.T) {
	t.Parallel()
	h := testHandler(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/recall?q=certificate", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when recall is disabled", rec.Code)
	}
}
