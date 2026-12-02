package httputil

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// heard is one call a test recorder heard.
type heard struct {
	// Host is the host name the recorder was handed.
	Host string
	// Reply is how the request ended.
	Reply Reply
}

// testRecorder keeps every call it hears, in order. It is safe for concurrent use.
type testRecorder struct {
	// mu guards calls.
	mu sync.Mutex
	// calls are the calls heard so far.
	calls []heard
}

// Contacted notes one call.
func (r *testRecorder) Contacted(host string, reply Reply) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, heard{Host: host, Reply: reply})
}

// heard returns a copy of the calls heard so far.
func (r *testRecorder) heard() []heard {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]heard(nil), r.calls...)
}

// asLocalhost returns url with its 127.0.0.1 host spelled localhost, so one test can reach two
// servers under two host names.
func asLocalhost(url string) string {
	return strings.Replace(url, "127.0.0.1", "localhost", 1)
}

// statusHandler answers every request with code.
func statusHandler(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// waitHandler answers after a second, or as soon as the request goes away.
func waitHandler(w http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(time.Second):
	}
	w.WriteHeader(http.StatusOK)
}

// TestRecorderReplies verifies each way a request can end reaches the recorder as the right
// reply, under the right host.
func TestRecorderReplies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Handler     http.HandlerFunc
		Setup       func(t *testing.T, url string) string
		Timeout     time.Duration
		CancelAfter time.Duration
		WantHeard   []heard
	}{{ // Test 0: A 200 is answered.
		Handler:   statusHandler(http.StatusOK),
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Answered}},
	}, { // Test 1: A redirect to a second host hears both hosts, both answered, in order.
		Setup: func(t *testing.T, _ string) string {
			to := httptest.NewServer(statusHandler(http.StatusOK))
			t.Cleanup(to.Close)
			target := asLocalhost(to.URL)
			from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target, http.StatusFound)
			}))
			t.Cleanup(from.Close)
			return from.URL
		},
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Answered}, {Host: "localhost", Reply: Answered}},
	}, { // Test 2: A 401 is refused.
		Handler:   statusHandler(http.StatusUnauthorized),
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Refused}},
	}, { // Test 3: A 404 is refused.
		Handler:   statusHandler(http.StatusNotFound),
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Refused}},
	}, { // Test 4: A 429 is refused.
		Handler:   statusHandler(http.StatusTooManyRequests),
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Refused}},
	}, { // Test 5: A 500 is refused.
		Handler:   statusHandler(http.StatusInternalServerError),
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Refused}},
	}, { // Test 6: A closed server is unreached.
		Setup: func(_ *testing.T, _ string) string {
			gone := httptest.NewServer(statusHandler(http.StatusOK))
			gone.Close()
			return gone.URL
		},
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Unreached}},
	}, { // Test 7: A client timeout is unreached, never stopped.
		Handler:   waitHandler,
		Timeout:   50 * time.Millisecond,
		WantHeard: []heard{{Host: "127.0.0.1", Reply: Unreached}},
	}, { // Test 8: A context canceled while the handler waits is stopped.
		Handler:     waitHandler,
		CancelAfter: 50 * time.Millisecond,
		WantHeard:   []heard{{Host: "127.0.0.1", Reply: Stopped}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var url string
			if test.Handler != nil {
				srv := httptest.NewServer(test.Handler)
				t.Cleanup(srv.Close)
				url = srv.URL
			}
			if test.Setup != nil {
				url = test.Setup(t, url)
			}
			timeout := test.Timeout
			if timeout == 0 {
				timeout = 5 * time.Second
			}
			rec := &testRecorder{}
			ctx, cancel := context.WithCancel(WithRecorder(context.Background(), rec))
			defer cancel()
			if test.CancelAfter > 0 {
				time.AfterFunc(test.CancelAfter, cancel)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if resp, err := NewClient(timeout).Do(req); err == nil {
				resp.Body.Close()
			}
			if diff := cmp.Diff(test.WantHeard, rec.heard(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("heard mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRecorderHostOnly verifies the recorder hears the bare host name in lower case and none of
// the scheme, user, password, port, path, query, or fragment.
func TestRecorderHostOnly(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(statusHandler(http.StatusOK))
	t.Cleanup(srv.Close)
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	url := "http://user:secret@LOCALHOST:" + port + "/a/b?q=planted#f"

	rec := &testRecorder{}
	req, err := http.NewRequestWithContext(WithRecorder(context.Background(), rec), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := NewClient(5 * time.Second).Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	resp.Body.Close()
	want := []heard{{Host: "localhost", Reply: Answered}}
	if diff := cmp.Diff(want, rec.heard()); diff != "" {
		t.Errorf("heard mismatch (-want +got):\n%s", diff)
	}
}

// TestRecorderAbsent verifies a request with no recorder on its context still succeeds, and a
// recorder on some other context hears nothing.
func TestRecorderAbsent(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(statusHandler(http.StatusOK))
	t.Cleanup(srv.Close)

	rec := &testRecorder{}
	_ = WithRecorder(context.Background(), rec)
	if got := WithRecorder(context.Background(), nil); recorderFrom(got) != nil {
		t.Error("a nil recorder was carried")
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := NewClient(5 * time.Second).Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	if got := rec.heard(); len(got) != 0 {
		t.Errorf("a recorder on another context heard %v", got)
	}
}

// TestRecorderInnerReplacesOuter verifies a nested WithRecorder sends the request to the inner
// recorder only.
func TestRecorderInnerReplacesOuter(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(statusHandler(http.StatusOK))
	t.Cleanup(srv.Close)

	outer, inner := &testRecorder{}, &testRecorder{}
	ctx := WithRecorder(WithRecorder(context.Background(), outer), inner)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := NewClient(5 * time.Second).Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	resp.Body.Close()
	if got := outer.heard(); len(got) != 0 {
		t.Errorf("outer recorder heard %v", got)
	}
	want := []heard{{Host: "127.0.0.1", Reply: Answered}}
	if diff := cmp.Diff(want, inner.heard()); diff != "" {
		t.Errorf("inner heard mismatch (-want +got):\n%s", diff)
	}
}
