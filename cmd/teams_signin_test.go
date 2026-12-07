package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
)

// testTeamsSignIn returns a sign-in against a fresh fake, and the fake.
func testTeamsSignIn(t *testing.T) (*graph.SignIn, *fakeapi.Graph) {
	t.Helper()
	fake := testTeamsCompany()
	srv := fake.Server()
	t.Cleanup(srv.Close)
	s, err := graph.NewSignIn(fake.Tenant, fake.ClientID, graph.WithAuthority(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return s, fake
}

// testCallback returns a browser that skips the sign-in page and calls the
// loopback listener straight back with query, filled from the authorize URL by
// fill. It records the HTTP status the listener answered with.
func testCallback(fill func(state string) url.Values, status *int) func(string) error {
	return func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		q := u.Query()
		back := q.Get("redirect_uri") + "/?" + fill(q.Get("state")).Encode()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, back, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		*status = resp.StatusCode
		return nil
	}
}

// TestTeamsSignInRejectsWrongState verifies an answer that does not carry the
// sign-in's state is refused without any code exchange, and that Microsoft's
// own refusal comes back with its code.
func TestTeamsSignInRejectsWrongState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Fill     func(state string) url.Values
		WantCode string
		Want     error
	}{{ // Test 0: Another state.
		Fill:     func(string) url.Values { return url.Values{"code": {"code-1"}, "state": {"forged"}} },
		WantCode: "the answer did not carry this sign-in's state", Want: graph.ErrSignIn,
	}, { // Test 1: No state.
		Fill:     func(string) url.Values { return url.Values{"code": {"code-1"}} },
		WantCode: "the answer did not carry this sign-in's state", Want: graph.ErrSignIn,
	}, { // Test 2: The right state with Microsoft's refusal.
		Fill: func(state string) url.Values {
			return url.Values{
				"state": {state}, "error": {"access_denied"},
				"error_description": {"AADSTS65004: User declined to consent. Trace ID: 1"},
			}
		},
		WantCode: "access_denied AADSTS65004", Want: graph.ErrSignIn,
	}, { // Test 3: The right state and no code.
		Fill:     func(state string) url.Values { return url.Values{"state": {state}} },
		WantCode: "the answer carried no code", Want: graph.ErrSignIn,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s, fake := testTeamsSignIn(t)
			status := 0
			l := &teamsLoopback{open: testCallback(test.Fill, &status), after: time.After}
			_, err := l.signIn(context.Background(), s, io.Discard)
			if !errors.Is(err, test.Want) {
				t.Fatalf("signIn = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantCode, engine.SignInCode(err)); diff != "" {
				t.Errorf("code mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(http.StatusBadRequest, status); diff != "" {
				t.Errorf("listener status mismatch (-want +got):\n%s", diff)
			}
			if got := fake.Calls("/token"); got != 0 {
				t.Errorf("a refused answer reached the token endpoint %d times", got)
			}
		})
	}
}

// TestTeamsSignInTimesOut verifies the wait for the browser ends when the
// clock passes five minutes or the run is stopped, and that the listener is
// gone afterward.
func TestTeamsSignInTimesOut(t *testing.T) {
	t.Parallel()
	fired := func(time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}
	never := func(time.Duration) <-chan time.Time { return nil }
	tests := []struct {
		After    func(time.Duration) <-chan time.Time
		Canceled bool
		WantWait time.Duration
		Want     error
	}{{ // Test 0: Five minutes pass with no answer.
		After: fired, WantWait: 5 * time.Minute, Want: ErrSignInTimeout,
	}, { // Test 1: The run is stopped first.
		After: never, Canceled: true, WantWait: 5 * time.Minute, Want: context.Canceled,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s, fake := testTeamsSignIn(t)
			var redirect string
			var waited time.Duration
			l := &teamsLoopback{
				open: func(authURL string) error {
					u, err := url.Parse(authURL)
					if err != nil {
						return err
					}
					redirect = u.Query().Get("redirect_uri")
					return nil
				},
				after: func(d time.Duration) <-chan time.Time {
					waited = d
					return test.After(d)
				},
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.Canceled {
				cancel()
			}
			_, err := l.signIn(ctx, s, io.Discard)
			if !errors.Is(err, test.Want) {
				t.Fatalf("signIn = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantWait, waited); diff != "" {
				t.Errorf("wait mismatch (-want +got):\n%s", diff)
			}
			if got := fake.Calls("/token"); got != 0 {
				t.Errorf("a sign-in with no answer reached the token endpoint %d times", got)
			}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, redirect+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
				t.Errorf("the listener at %s still answers after the sign-in ended", redirect)
			}
		})
	}
}
