package httputil

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"
)

// ConnError reports a request that got no usable answer because the connection
// failed. Its text names the host and the cause and never the request, whose
// query can say what a person is looking for.
type ConnError struct {
	// Host is the host that was asked, with its port when that is not the
	// usual one for the scheme.
	Host string
	// Err is why the connection failed.
	Err error
}

// newConnError wraps err, met while asking u. The address err itself names wins,
// since a redirect can fail at another host than the one first asked.
func newConnError(u *url.URL, err error) *ConnError {
	var ue *url.Error
	if errors.As(err, &ue) {
		if at, perr := url.Parse(ue.URL); perr == nil && at.Host != "" {
			u = at
		}
	}
	return &ConnError{Host: shownHost(u), Err: err}
}

// shownHost returns u's host, with its port only when it is not the scheme's own.
func shownHost(u *url.URL) string {
	if u == nil {
		return ""
	}
	switch u.Scheme {
	case "https":
		return strings.TrimSuffix(u.Host, ":443")
	case "http":
		return strings.TrimSuffix(u.Host, ":80")
	}
	return u.Host
}

// Error names the host and the cause.
func (e *ConnError) Error() string {
	return "no answer from " + e.Host + ": " + e.Cause()
}

// Unwrap returns why the connection failed.
func (e *ConnError) Unwrap() error { return e.Err }

// Untrusted reports a server whose certificate this computer does not trust.
func (e *ConnError) Untrusted() bool {
	var cert *tls.CertificateVerificationError
	return errors.As(e.Err, &cert)
}

// Unreachable reports a host that could not be reached or that dropped the
// connection: a timeout, a name that does not exist, a refused connection, or
// no route. A canceled request, an untrusted certificate, and a secure
// connection the two sides could not agree on are not that.
func (e *ConnError) Unreachable() bool {
	if errors.Is(e.Err, context.Canceled) || e.Untrusted() {
		return false
	}
	// The tls package reports an alert as an OpError with one of these two
	// operations, and an alert means the host did answer.
	var op *net.OpError
	if errors.As(e.Err, &op) {
		return op.Op != "remote error" && op.Op != "local error"
	}
	var dns *net.DNSError
	var timed net.Error
	var errno syscall.Errno
	return errors.As(e.Err, &dns) || errors.As(e.Err, &errno) ||
		errors.As(e.Err, &timed) && timed.Timeout() ||
		errors.Is(e.Err, io.EOF) || errors.Is(e.Err, io.ErrUnexpectedEOF)
}

// Cause says in a few words why the connection failed, without the request.
func (e *ConnError) Cause() string {
	var timed net.Error
	var dns *net.DNSError
	var errno syscall.Errno
	var cert *tls.CertificateVerificationError
	var ue *url.Error
	switch {
	case errors.As(e.Err, &cert):
		return cert.Err.Error()
	case errors.As(e.Err, &dns) && dns.IsNotFound:
		return "no such host"
	case errors.As(e.Err, &timed) && timed.Timeout():
		return "timed out"
	case errors.As(e.Err, &dns):
		return "name lookup failed"
	case errors.As(e.Err, &errno):
		return errno.Error()
	case errors.Is(e.Err, io.EOF), errors.Is(e.Err, io.ErrUnexpectedEOF):
		return "connection dropped"
	case errors.As(e.Err, &ue):
		return ue.Err.Error()
	}
	return e.Err.Error()
}
