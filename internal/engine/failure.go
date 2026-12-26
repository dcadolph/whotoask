package engine

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/siteaddr"
)

// FailureKind says what sort of failure a source's last try was, for a host that
// treats some of them differently. The zero value is any failure with no kind.
type FailureKind string

// KindUnreachable is a source whose host could not be reached, which can pass
// with nobody fixing anything, as when a laptop is away from the company VPN.
const KindUnreachable FailureKind = "unreachable"

// KindOutage is a source that answered with a server error.
const KindOutage FailureKind = "outage"

// KindRateLimit is a source that asked for fewer requests than the run needed.
const KindRateLimit FailureKind = "rate_limit"

// passes reports whether a failure of kind k can pass with nobody fixing anything,
// so a host waits and tries again before it shows the source as failed.
func (k FailureKind) passes() bool {
	return k == KindUnreachable || k == KindOutage || k == KindRateLimit
}

// kindOf returns the kind of failure err is, and the host when it could not be
// reached. The kind is empty for a failure that has none.
func kindOf(err error) (kind FailureKind, host string) {
	var conn *ConnFailure
	if errors.As(err, &conn) && conn.Kind == KindUnreachable {
		return conn.Kind, conn.Host
	}
	var out *Outage
	if errors.As(err, &out) {
		return out.Kind, ""
	}
	return "", ""
}

// wholeSource is a failure that would stop every run of its source, such as a
// rejected token, and not only the run that met it.
type wholeSource struct {
	// err is the failure as a person reads it.
	err error
}

// Error returns the failure's text.
func (w *wholeSource) Error() string { return w.err.Error() }

// Unwrap returns the failure.
func (w *wholeSource) Unwrap() error { return w.err }

// stopsSource reports whether err would stop every run of its source. A failure
// about what one run asked for, such as a project the source does not know, would
// not.
func stopsSource(err error) bool {
	var whole *wholeSource
	var conn *ConnFailure
	var out *Outage
	return errors.As(err, &whole) || errors.As(err, &conn) || errors.As(err, &out)
}

// ConnFailure is a read that failed because the source's host gave no usable
// answer. Its text is a plain sentence that names the host and what to check. It
// leaves out the source's name, which both the app and the command line put
// ahead of it, and the cause, which only the command line shows.
type ConnFailure struct {
	// Source is the source's name as a person knows it.
	Source string
	// Host is the host that did not answer, with its port when it is not the
	// usual one.
	Host string
	// Kind is KindUnreachable, or empty for a certificate that is not trusted.
	Kind FailureKind
	// Cause says in a few words why the connection failed.
	Cause string
	// text is the sentence.
	text string
	// err is the failure as the client reported it.
	err error
}

// Error returns the sentence.
func (f *ConnFailure) Error() string { return f.text }

// Unwrap returns the failure as the client reported it.
func (f *ConnFailure) Unwrap() error { return f.err }

// Detail returns err as the command line prints it: its text, and for a source
// whose host gave no usable answer the source's name ahead of the sentence and
// the cause in brackets after it. A read that was not saved is told in the command
// line's own words, which name the flags.
func Detail(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.detail
	}
	var f *ConnFailure
	if !errors.As(err, &f) {
		return err.Error()
	}
	return fmt.Sprintf("%s: %s (%s)", f.Source, f.text, f.Cause)
}

// explainOutage explains a failure that is not about a credential or a name: a
// host that gave no usable answer, a server error, and a spent rate limit. It
// returns nil for any other.
func explainOutage(source string, err error) error {
	var conn *httputil.ConnError
	if errors.As(err, &conn) {
		if f := connFailure(source, conn, err); f != nil {
			return f
		}
		return nil
	}
	var status *httputil.StatusError
	hasStatus := errors.As(err, &status)
	switch {
	case errors.Is(err, httputil.ErrRateLimited), hasStatus && status.Code == http.StatusTooManyRequests:
		return &Outage{
			Kind: KindRateLimit, text: source + " asked WhoToAsk to slow down. Try again later.", err: err,
		}
	case hasStatus && status.Code >= http.StatusInternalServerError:
		return &Outage{
			Kind: KindOutage,
			text: fmt.Sprintf("%s had a problem on its end (HTTP %d). Try again later.", source, status.Code),
			err:  err,
		}
	}
	return nil
}

// connFailure words conn, met inside err, or returns nil when it is neither an
// unreachable host nor an untrusted certificate, such as a canceled request.
func connFailure(source string, conn *httputil.ConnError, err error) *ConnFailure {
	f := &ConnFailure{Source: source, Host: conn.Host, Cause: conn.Cause(), err: err}
	switch {
	case conn.Untrusted():
		f.text = "couldn't make a secure connection to " + conn.Host +
			". Its certificate isn't trusted on this computer. Ask your IT team."
	case conn.Unreachable():
		f.Kind = KindUnreachable
		f.text = "couldn't reach " + conn.Host + ". " + checkFirst(source, conn.Host)
	default:
		return nil
	}
	return f
}

// checkFirst says what to check when source's host cannot be reached. Only an
// address a person typed can be wrong, and only a site outside Atlassian's cloud
// can be behind a company VPN.
func checkFirst(source, host string) string {
	if !typedSite(source) {
		return "Check your connection."
	}
	const check = "Check the site address and your connection."
	if siteaddr.Clean(host).Cloud {
		return check
	}
	return check + " If it only opens on your company's VPN, connect to that first."
}

// typedSite reports whether a person typed the site address of the source whose
// AuthName is name.
func typedSite(name string) bool {
	for _, spec := range sourceSpecs {
		if spec.AuthName == name {
			return spec.TypedSite
		}
	}
	return false
}

// Outage is a failure on the source's side, a server error or a spent rate limit, in
// a sentence that names it. The source answered without judging the credential.
type Outage struct {
	// Kind is KindOutage or KindRateLimit.
	Kind FailureKind
	// text is the sentence.
	text string
	// err is the failure as the client reported it.
	err error
}

// Error returns the sentence.
func (o *Outage) Error() string { return o.text }

// Unwrap returns the failure as the client reported it.
func (o *Outage) Unwrap() error { return o.err }
