package confluence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dcadolph/whotoask/internal/httputil"
)

// TestPing verifies the auth check hits the current-user endpoint, returns nil
// on success, and a *httputil.StatusError carrying the code on bad credentials.
func TestPing(t *testing.T) {
	t.Parallel()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != apiBaseCloud+"/user/current" {
			t.Errorf("path = %q, want %q", r.URL.Path, apiBaseCloud+"/user/current")
		}
		io.WriteString(w, `{"accountId":"1","displayName":"Me"}`)
	}))
	t.Cleanup(ok.Close)
	if err := New(ok.URL, "e", "t").Ping(context.Background()); err != nil {
		t.Errorf("ping on 200: %v", err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(bad.Close)
	err := New(bad.URL, "e", "t").Ping(context.Background())
	var se *httputil.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusUnauthorized {
		t.Errorf("ping on 401 = %v, want StatusError 401", err)
	}
}

// TestServerPing verifies a Server connection checks its token on the
// current-user endpoint, an anonymous one asks a public endpoint, and an address
// that answers with a web page is not taken for a working site.
func TestServerPing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Token    string
		Body     string
		Code     int
		WantPath string
		WantCode int
		WantPage bool
	}{{ // Test 0: A good token.
		Token: "good", Body: "{}", Code: http.StatusOK, WantPath: apiBaseServer + "/user/current",
	}, { // Test 1: A rejected token.
		Token: "bad", Code: http.StatusUnauthorized, WantPath: apiBaseServer + "/user/current",
		WantCode: http.StatusUnauthorized,
	}, { // Test 2: No token.
		Body: "{}", Code: http.StatusOK, WantPath: apiBaseServer + "/space",
	}, { // Test 3: A login page in place of an answer.
		Token: "good", Body: "\n<!DOCTYPE html><html></html>", Code: http.StatusOK,
		WantPath: apiBaseServer + "/user/current", WantPage: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != test.WantPath {
					t.Errorf("path = %q, want %q", r.URL.Path, test.WantPath)
				}
				w.WriteHeader(test.Code)
				_, _ = io.WriteString(w, test.Body)
			}))
			t.Cleanup(srv.Close)
			err := NewServer(srv.URL, test.Token).Ping(context.Background())
			var status *httputil.StatusError
			var page *httputil.WebPageError
			switch {
			case test.WantCode != 0:
				if !errors.As(err, &status) || status.Code != test.WantCode {
					t.Errorf("Ping = %v, want status %d", err, test.WantCode)
				}
			case test.WantPage:
				if !errors.As(err, &page) || page.URL != srv.URL+test.WantPath {
					t.Errorf("Ping = %v, want a web page at %s", err, srv.URL+test.WantPath)
				}
			case err != nil:
				t.Errorf("Ping: %v", err)
			}
		})
	}
}

// TestServerRejectedToken verifies a read stops on a rejected token when the site
// would search anonymously and answer with nothing, and goes on when the
// current-user call fails some other way.
func TestServerRejectedToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Code     int
		WantCode int
	}{ // Test 0-3: the current-user statuses.
		{Code: http.StatusUnauthorized, WantCode: http.StatusUnauthorized},
		{Code: http.StatusForbidden, WantCode: http.StatusForbidden},
		{Code: http.StatusInternalServerError},
		{Code: http.StatusOK},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == apiBaseServer+"/user/current" {
					w.WriteHeader(test.Code)
				}
				_, _ = io.WriteString(w, `{"results":[],"size":0}`)
			}))
			t.Cleanup(srv.Close)
			_, err := NewServer(srv.URL, "token").Pages(context.Background(), Query{Max: 10})
			var status *httputil.StatusError
			if test.WantCode == 0 {
				if err != nil {
					t.Errorf("read: %v", err)
				}
				return
			}
			if !errors.As(err, &status) || status.Code != test.WantCode {
				t.Errorf("read = %v, want status %d", err, test.WantCode)
			}
		})
	}
}
