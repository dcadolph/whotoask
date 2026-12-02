package httputil

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Reply is how one request ended, as a host log reads it.
type Reply int

const (
	// Answered is a response with a status below 400.
	Answered Reply = iota
	// Refused is a response with a status of 400 or above, 429 included.
	Refused
	// Unreached is no response: a name that did not resolve, a refused connection, a TLS
	// failure, or a timeout.
	Unreached
	// Stopped is no response because the caller canceled the request.
	Stopped
)

// Recorder hears each request a client from NewClient sends under a context carrying it.
type Recorder interface {
	// Contacted is called once for each request after it ends, with the request's host name
	// in lower case and how it ended. It may be called from several goroutines at once.
	Contacted(host string, reply Reply)
}

// RecorderFunc adapts a function to a Recorder.
type RecorderFunc func(host string, reply Reply)

// Contacted calls f.
func (f RecorderFunc) Contacted(host string, reply Reply) { f(host, reply) }

// recorderKey is the context key a Recorder travels under.
type recorderKey struct{}

// WithRecorder returns a copy of ctx carrying r, so every request a client from NewClient sends
// under it reports to r. An inner WithRecorder replaces an outer one. A nil r returns ctx.
func WithRecorder(ctx context.Context, r Recorder) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, recorderKey{}, r)
}

// recorderFrom returns the Recorder ctx carries, nil when it carries none.
func recorderFrom(ctx context.Context) Recorder {
	r, _ := ctx.Value(recorderKey{}).(Recorder)
	return r
}

// recordingTransport tells the Recorder on each request's context which host the request went
// to and how it ended. It reads nothing else from the request or the response.
type recordingTransport struct {
	// base sends the request. Nil means http.DefaultTransport at the time of the call.
	base http.RoundTripper
}

// RoundTrip sends req through base, then reports its host and how it ended.
func (t *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if rec := recorderFrom(req.Context()); rec != nil {
		if host := strings.ToLower(req.URL.Hostname()); host != "" {
			rec.Contacted(host, replyOf(req, resp, err))
		}
	}
	return resp, err
}

// CloseIdleConnections closes base's idle connections when base keeps any.
func (t *recordingTransport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// replyOf says how a request ended.
func replyOf(req *http.Request, resp *http.Response, err error) Reply {
	switch {
	case err != nil && (errors.Is(err, context.Canceled) || errors.Is(req.Context().Err(), context.Canceled)):
		return Stopped
	case err != nil:
		return Unreached
	case resp.StatusCode >= http.StatusBadRequest:
		return Refused
	default:
		return Answered
	}
}
