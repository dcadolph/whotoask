package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// runMainEnv makes the test binary run as whotoask, so a test can signal a real
// process and read its exit code.
const runMainEnv = "WHOTOASK_TEST_RUN_MAIN"

// TestMain runs the package's tests, or whotoask itself when runMainEnv is set.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// ioctl runs one terminal control request on f.
func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// openTerminal returns the two ends of a new pseudo-terminal, the one a test
// types into and the one the process under test runs on.
func openTerminal(t *testing.T) (ptmx, tty *os.File) {
	t.Helper()
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	ptmx = os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { _ = ptmx.Close() })
	var unlock, n int32
	if err := errors.Join(ioctl(ptmx, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)),
		ioctl(ptmx, syscall.TIOCGPTN, unsafe.Pointer(&n))); err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return ptmx, tty
}

// echoes reports whether the terminal shows what is typed.
func echoes(t *testing.T, tty *os.File) bool {
	t.Helper()
	var st syscall.Termios
	if err := ioctl(tty, syscall.TCGETS, unsafe.Pointer(&st)); err != nil {
		t.Fatalf("read the terminal settings: %v", err)
	}
	return st.Lflag&syscall.ECHO != 0
}

// screen collects what a process prints.
type screen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write adds p to the screen.
func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

// String returns everything printed so far.
func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// whotoask returns the command that runs whotoask with args over an empty home
// and no keychain.
func whotoask(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	cmd := exec.Command(exe, args...)
	cmd.Dir = home
	cmd.Env = []string{
		runMainEnv + "=1", "HOME=" + home, "TMPDIR=" + home, "PATH=" + os.Getenv("PATH"),
		"TERM=dumb", "DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(home, "none"),
	}
	return cmd
}

// startOn starts cmd with tty as its terminal and returns what it shows there.
func startOn(t *testing.T, cmd *exec.Cmd, ptmx, tty *os.File) *screen {
	t.Helper()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	shown := &screen{}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			_, _ = shown.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return shown
}

// waitUntil polls ok until it holds, or fails with what the screen shows.
func waitUntil(t *testing.T, what string, shown fmt.Stringer, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s; the screen shows:\n%s", what, shown)
		}
	}
}

// exitWithin waits for cmd to end and returns its exit code, killing it and
// failing when it takes longer than limit.
func exitWithin(t *testing.T, cmd *exec.Cmd, limit time.Duration, shown fmt.Stringer) int {
	t.Helper()
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(limit):
		_ = cmd.Process.Kill()
		<-ended
		t.Fatalf("still running after %s; the screen shows:\n%s", limit, shown)
	}
	return cmd.ProcessState.ExitCode()
}

// writePeople indexes one person into a new data directory and returns it.
func writePeople(t *testing.T, env ...string) string {
	t.Helper()
	dir := t.TempDir()
	csv := filepath.Join(dir, "people.csv")
	if err := os.WriteFile(csv, []byte("name,email,topics\nAnn Vale,ann@x.com,retries\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := whotoask(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", csv)
	cmd.Env = append(cmd.Env, env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	return dir
}

// TestCtrlCEndsEveryWait checks that one Ctrl-C ends every prompt and every read
// of standard input with the exit code of an interrupt, and leaves the terminal
// showing what is typed.
func TestCtrlCEndsEveryWait(t *testing.T) {
	t.Parallel()
	plain := writePeople(t)
	sealed := writePeople(t, "WHOTOASK_INDEX_PASSPHRASE=open sesame")
	tests := []struct {
		Name string
		Args []string
		// Shows is what the screen says once the command waits.
		Shows string
		// Hidden says the wait takes its answer without echo.
		Hidden bool
	}{{ // Test 0: The word a wipe asks for.
		Name: "wipe", Args: []string{"wipe", "--data-dir", plain}, Shows: "to delete these:",
	}, { // Test 1: The question before a purge.
		Name: "forget", Args: []string{"forget", "ann@x.com", "--data-dir", plain}, Shows: "[y/N]",
	}, { // Test 2: The menu of sources.
		Name: "connect", Args: []string{"connect", "--data-dir", plain}, Shows: "q]:",
	}, { // Test 3: A token typed without echo.
		Name: "connect slack", Args: []string{"connect", "slack", "--data-dir", plain},
		Shows: "starts with xoxb-", Hidden: true,
	}, { // Test 4: The passphrase of a sealed index.
		Name: "ask", Args: []string{"ask", "retries", "--data-dir", sealed}, Shows: "passphrase", Hidden: true,
	}, { // Test 5: The passphrase of a sealed index an index run merges into.
		Name: "index merge", Args: []string{"index", "--merge", "--source", "org-csv",
			"--file", filepath.Join(sealed, "people.csv"), "--data-dir", sealed}, Shows: "passphrase", Hidden: true,
	}, { // Test 6: Records typed in.
		Name: "index from stdin",
		Args: []string{"index", "--source", "json", "--file", "-", "--data-dir", t.TempDir()},
	}, { // Test 7: Facts typed in.
		Name: "fact import", Args: []string{"fact", "import", "-", "--data-dir", t.TempDir()},
	}, { // Test 8: The MCP server waiting for a request.
		Name: "mcp", Args: []string{"mcp", "--data-dir", plain}, Shows: "serving on stdio",
	}}
	for testNum, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			ptmx, tty := openTerminal(t)
			cmd := whotoask(t, test.Args...)
			shown := startOn(t, cmd, ptmx, tty)
			waitUntil(t, "the wait", shown, func() bool {
				return strings.Contains(shown.String(), test.Shows) && echoes(t, tty) != test.Hidden
			})
			if test.Shows == "" {
				time.Sleep(500 * time.Millisecond)
			}
			if _, err := ptmx.Write([]byte{3}); err != nil {
				t.Fatal(err)
			}
			if code := exitWithin(t, cmd, 5*time.Second, shown); code != interruptCode {
				t.Errorf("test %d: exit code %d, want %d; the screen shows:\n%s", testNum, code, interruptCode, shown)
			}
			if !echoes(t, tty) {
				t.Errorf("test %d: the terminal no longer shows what is typed", testNum)
			}
		})
	}
}

// TestTerminateEndsMCP checks that the MCP server stops on SIGTERM while its
// client still holds standard input open.
func TestTerminateEndsMCP(t *testing.T) {
	t.Parallel()
	cmd := whotoask(t, "mcp", "--data-dir", writePeople(t))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	var shown screen
	cmd.Stderr = &shown
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the server", &shown, func() bool { return strings.Contains(shown.String(), "serving on stdio") })
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := exitWithin(t, cmd, 5*time.Second, &shown); code != interruptCode {
		t.Errorf("exit code %d, want %d", code, interruptCode)
	}
}

// TestHangupDiscardsTheDemo checks that closing the terminal, which can signal a
// process twice, still removes the directory the demo wrote.
func TestHangupDiscardsTheDemo(t *testing.T) {
	t.Parallel()
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("run under nohup, which has every program it starts ignore a closed terminal")
	}
	cmd := whotoask(t, "demo", "--open=false", "--addr", "127.0.0.1:0")
	tmp := cmd.Dir
	demoDirs := func() []string {
		dirs, _ := filepath.Glob(filepath.Join(tmp, "whotoask-demo-*"))
		return dirs
	}
	var shown screen
	cmd.Stderr = &shown
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the demo", &shown, func() bool { return strings.Contains(shown.String(), "serving on") })
	if len(demoDirs()) == 0 {
		t.Fatal("the demo wrote no directory, so there is nothing to check")
	}
	if err := errors.Join(cmd.Process.Signal(syscall.SIGHUP), cmd.Process.Signal(syscall.SIGHUP)); err != nil {
		t.Fatal(err)
	}
	_ = exitWithin(t, cmd, 10*time.Second, &shown)
	if left := demoDirs(); len(left) > 0 {
		t.Errorf("the demo left %v behind", left)
	}
}

// TestNoColorIsHonored checks that an answer at a terminal is in color, and plain when
// NO_COLOR is set or the terminal is a dumb one.
func TestNoColorIsHonored(t *testing.T) {
	t.Parallel()
	dir := writePeople(t)
	tests := []struct {
		Env  []string
		Want bool
	}{
		{Env: []string{"TERM=xterm"}, Want: true},   // Test 0: An ordinary terminal.
		{Env: []string{"TERM=xterm", "NO_COLOR=1"}}, // Test 1: Color turned off.
		{Env: []string{"TERM=dumb"}},                // Test 2: A terminal with none.
	}
	for testNum, test := range tests {
		ptmx, tty := openTerminal(t)
		cmd := whotoask(t, "ask", "retries", "--data-dir", dir)
		cmd.Env = append(cmd.Env, test.Env...)
		shown := startOn(t, cmd, ptmx, tty)
		waitUntil(t, "the answer", shown, func() bool { return strings.Contains(shown.String(), "Ann Vale") })
		if code := exitWithin(t, cmd, 5*time.Second, shown); code != 0 {
			t.Fatalf("test %d: exit code %d:\n%s", testNum, code, shown)
		}
		if got := strings.Contains(shown.String(), "\x1b["); got != test.Want {
			t.Errorf("test %d: %v: color = %v, want %v", testNum, test.Env, got, test.Want)
		}
	}
}
