package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/graph"
)

// teamsSignInWait caps how long the command line waits for the browser to come
// back from the Microsoft sign-in.
const teamsSignInWait = 5 * time.Minute

// teamsCodePattern matches the code that leads a Microsoft error description.
var teamsCodePattern = regexp.MustCompile(`^AADSTS\d+`)

// teamsLoopback runs the Microsoft sign-in for the command line: a listener on
// the loopback address, the system browser on the authorize URL, and one
// request back carrying the code. Its browser and clock are values a test
// replaces.
type teamsLoopback struct {
	// open opens a URL in the system browser.
	open func(url string) error
	// after returns a channel that fires once d has passed. The wait reads it.
	after func(d time.Duration) <-chan time.Time
}

// newTeamsLoopback returns the loopback sign-in with the system browser and clock.
func newTeamsLoopback() *teamsLoopback {
	return &teamsLoopback{open: openSignInPage, after: time.After}
}

// teamsCallback is what the browser brought back: a code, or why there is none.
type teamsCallback struct {
	// code is the authorization code.
	code string
	// err is why the sign-in failed.
	err error
}

// signIn opens the browser on s's authorize URL, waits for the one request that
// brings the code back to the loopback listener, and trades the code for
// tokens. The wait ends after five minutes, or when ctx ends.
func (l *teamsLoopback) signIn(ctx context.Context, s *graph.SignIn, out io.Writer) (graph.Tokens, error) {
	listeners, port, err := teamsListen(ctx)
	if err != nil {
		return graph.Tokens{}, err
	}
	redirect := "http://localhost:" + strconv.Itoa(port)
	authURL, state, verifier, err := s.AuthorizeURL(redirect)
	if err != nil {
		for _, ln := range listeners {
			_ = ln.Close()
		}
		return graph.Tokens{}, err
	}
	results := make(chan teamsCallback, 1)
	srv := &http.Server{Handler: teamsCallbackHandler(state, results), ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range listeners {
		go func() { _ = srv.Serve(ln) }()
	}
	defer func() {
		_ = srv.Close()
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	fmt.Fprintln(out, "Opening your browser to sign in to Microsoft. If it does not open, visit:")
	fmt.Fprintln(out, authURL)
	if err := l.open(authURL); err != nil {
		fmt.Fprintf(out, "Could not open a browser (%v). Open the address above yourself.\n", err)
	}
	select {
	case cb := <-results:
		if cb.err != nil {
			return graph.Tokens{}, cb.err
		}
		return s.Exchange(ctx, cb.code, verifier, redirect)
	case <-ctx.Done():
		return graph.Tokens{}, ctx.Err()
	case <-l.after(teamsSignInWait):
		return graph.Tokens{}, fmt.Errorf("%w: no answer came back from the browser within five minutes",
			ErrSignInTimeout)
	}
}

// teamsListen listens on 127.0.0.1 at a free port, and on [::1] at the same
// port when the machine allows it, since localhost may resolve to either.
func teamsListen(ctx context.Context) ([]net.Listener, int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, fmt.Errorf("teams sign-in: listen: %w", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, 0, errors.New("teams sign-in: listen: no port")
	}
	listeners := []net.Listener{ln}
	if ln6, err := lc.Listen(ctx, "tcp", net.JoinHostPort("::1", strconv.Itoa(addr.Port))); err == nil {
		listeners = append(listeners, ln6)
	}
	return listeners, addr.Port, nil
}

// teamsCallbackHandler answers the browser's return from the sign-in. A
// request at the root path is the answer: it must carry this sign-in's state,
// then either a code or Microsoft's error. The first answer goes to results and
// any later one is ignored. Other paths get a 404.
func teamsCallbackHandler(state string, results chan<- teamsCallback) http.HandlerFunc {
	if results == nil {
		panic("teamsCallbackHandler: results required")
	}
	var once sync.Once
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		var cb teamsCallback
		switch {
		case state == "" || q.Get("state") != state:
			cb.err = fmt.Errorf("%w: the answer did not carry this sign-in's state", graph.ErrSignIn)
		case q.Get("error") != "":
			code := teamsCodePattern.FindString(q.Get("error_description"))
			cb.err = fmt.Errorf("%w: %s", graph.ErrSignIn, strings.TrimSpace(q.Get("error")+" "+code))
		case q.Get("code") == "":
			cb.err = fmt.Errorf("%w: the answer carried no code", graph.ErrSignIn)
		default:
			cb.code = q.Get("code")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if cb.err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w,
				"The sign-in did not finish. You can close this tab and return to the terminal.\n")
		} else {
			_, _ = io.WriteString(w, "You can close this tab.\n")
		}
		once.Do(func() { results <- cb })
	}
}

// openSignInPage opens url in the system browser and returns once the opener
// has started. On Windows it avoids cmd start, which splits the URL at each &.
func openSignInPage(url string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", url) //nolint:gosec,noctx // The URL is the sign-in page this run built.
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url) //nolint:gosec,noctx // As above.
	default:
		c = exec.Command("xdg-open", url) //nolint:gosec,noctx // As above.
	}
	if err := c.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	go func() { _ = c.Wait() }()
	return nil
}
