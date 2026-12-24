// Package httputil holds the shared request loop for whotoask's API clients:
// bounded rate-limit retries, a size-limited body read, and Retry-After
// parsing. Each client supplies its own request, auth, and status handling.
package httputil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrRateLimited indicates the retry budget was spent on rate-limit responses.
// Each API client's own sentinel wraps it, so either one matches.
var ErrRateLimited = errors.New("rate limited")

// StatusError reports an unexpected HTTP status from an API call. A cheap
// credential check returns it so a caller can map a specific status, such as
// 401 for a bad token, to a specific fix instead of a generic failure.
type StatusError struct {
	// Code is the HTTP status code the server returned.
	Code int
	// URL is the address that was asked, without its query, empty when the
	// caller did not say.
	URL string
}

// Error describes the unexpected status.
func (e *StatusError) Error() string {
	return fmt.Sprintf("unexpected status %d", e.Code)
}

// WebPageError reports a web page where an API answer was expected, which is
// what a site sends for an address that is one of its pages or for a visitor it
// wants to sign in.
type WebPageError struct {
	// URL is the address that was asked, without its query.
	URL string
}

// Error names the address that answered with a web page.
func (e *WebPageError) Error() string {
	return fmt.Sprintf("%s answered with a web page, not data", e.URL)
}

// Asked returns endpoint as a message may show it: without its query, its
// fragment, or any user and password in it. It is empty for an address that
// does not parse.
func Asked(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// maxResponseBytes bounds a response body read so a hostile or broken server
// cannot exhaust memory. It sits far above any real API page.
const maxResponseBytes = 64 << 20

// defaultBackoff is the wait between retries when a rate-limited response
// carries no usable Retry-After header.
const defaultBackoff = time.Second

// Doer performs an HTTP request. *http.Client satisfies it; tests inject a stub.
type Doer interface {
	// Do performs the request and returns the response.
	Do(req *http.Request) (*http.Response, error)
}

// Do sends the request built by build, retrying while retryable reports a
// rate-limited response and the budget allows, honoring Retry-After between
// attempts. A nil retryable retries any HTTP 429. On success it returns the
// final response and its body, already read under a size limit and closed; the
// caller must not read resp.Body again. When the budget is spent it returns
// ErrRateLimited. A connection that fails comes back as a *ConnError. build runs
// once per attempt so each retry gets a fresh body.
func Do(
	ctx context.Context,
	d Doer,
	maxRetries int,
	retryable func(*http.Response) bool,
	build func() (*http.Request, error),
) (*http.Response, []byte, error) {
	if retryable == nil {
		retryable = func(resp *http.Response) bool {
			return resp.StatusCode == http.StatusTooManyRequests
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := build()
		if err != nil {
			return nil, nil, err
		}
		resp, err := d.Do(req)
		if err != nil {
			return nil, nil, newConnError(req.URL, err)
		}
		if retryable(resp) {
			wait, ok := RetryAfter(resp)
			if !ok {
				wait = defaultBackoff
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
			_ = resp.Body.Close()
			if attempt >= maxRetries {
				return nil, nil, ErrRateLimited
			}
			if err := Sleep(ctx, wait); err != nil {
				return nil, nil, err
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if err != nil {
			return resp, nil, fmt.Errorf("read body: %w", newConnError(req.URL, err))
		}
		return resp, body, nil
	}
}

// RetryAfter reports how long to wait before retrying when resp carries a
// Retry-After header. It accepts both the integer-seconds form and the
// HTTP-date form; any other value reports no wait.
func RetryAfter(resp *http.Response) (time.Duration, bool) {
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
		return 0, true
	}
	return 0, false
}

// Sleep waits for d or until ctx is canceled.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Get returns a request builder for a GET carrying the given headers, as pairs
// of name then value. Every API client wrote the same seven lines to build one,
// differing only in which credential and which media type they sent, so the one
// place a request is actually made was the one place hardest to change.
//
// An odd trailing name with no value is ignored rather than panicking: a header
// missing from an outgoing request is a far smaller problem than a crash in a
// connector midway through a long read.
func Get(ctx context.Context, endpoint string, headers ...string) func() (*http.Request, error) {
	return func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("new request: %w", err)
		}
		for i := 0; i+1 < len(headers); i += 2 {
			if headers[i] != "" && headers[i+1] != "" {
				req.Header.Set(headers[i], headers[i+1])
			}
		}
		return req, nil
	}
}

// GetJSON fetches endpoint and decodes the JSON body into out, retrying on HTTP
// 429 up to retries. Headers are passed as alternating name and value.
//
// It reports the four failures every caller has to tell apart, and no more:
// ErrRateLimited when the retries ran out, a *StatusError for any non-200, a
// *WebPageError for a page of HTML, and the *ConnError or decode error
// otherwise. Naming the source and labeling the path is left to the caller,
// since that is the only part each API client does differently.
func GetJSON(ctx context.Context, d Doer, retries int, endpoint string, out any, headers ...string) error {
	resp, body, err := Do(ctx, d, retries, nil, Get(ctx, endpoint, headers...))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{Code: resp.StatusCode, URL: Asked(endpoint)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
			return &WebPageError{URL: Asked(endpoint)}
		}
		return fmt.Errorf("decode: %w", err)
	}
	return nil
}

// NewClient returns an http.Client with the given timeout and its own
// connection pool. Sharing http.DefaultTransport looks harmless until
// something purges it: closing any httptest server calls
// CloseIdleConnections on the default transport, which breaks another
// client's request mid-flight when tests run in parallel. A private
// transport keeps every client's connections its own. Every request it
// sends reports its host to the Recorder on the request's context, when
// there is one.
func NewClient(timeout time.Duration) *http.Client {
	var base http.RoundTripper
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		base = transport.Clone()
	}
	return &http.Client{Timeout: timeout, Transport: &recordingTransport{base: base}}
}
