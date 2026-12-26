package cmd

import (
	"bytes"
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/secret"
)

func TestLaunchdPlist(t *testing.T) {
	t.Parallel()
	p := launchdPlist("app.whotoask.refresh", "/usr/local/bin/whotoask", "/data", "/logs/r.log")
	wants := []string{
		"app.whotoask.refresh", "/usr/local/bin/whotoask", "<string>refresh</string>",
		"<string>/data</string>", "/logs/r.log", "StartCalendarInterval",
	}
	for _, want := range wants {
		if !strings.Contains(p, want) {
			t.Errorf("plist missing %q", want)
		}
	}
}

// TestLaunchdPlistEscapesXML checks a path holding XML-special characters
// still renders a well-formed plist. Unescaped, an '&' produced an invalid
// file whose only symptom was a cryptic launchctl failure while --status kept
// reporting the agent installed.
func TestLaunchdPlistEscapesXML(t *testing.T) {
	t.Parallel()
	dir := "/Users/d/Library/Mobile Documents/R&D <beta>/whotoask"
	p := launchdPlist("app.whotoask.refresh", "/usr/local/bin/whotoask", dir, "/logs/r.log")

	if !strings.Contains(p, "R&amp;D &lt;beta&gt;") {
		t.Errorf("plist does not escape the path: %s", p)
	}
	// The whole document must stay parseable XML, not merely escape one value.
	dec := xml.NewDecoder(strings.NewReader(p))
	var value string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if cd, ok := tok.(xml.CharData); ok && strings.Contains(string(cd), "R&D") {
			value = string(cd)
		}
	}
	if value != dir {
		t.Errorf("decoded value = %q, want the original path %q", value, dir)
	}
}

func TestCountTrue(t *testing.T) {
	t.Parallel()
	if got := countTrue(true, false, true); got != 2 {
		t.Errorf("countTrue = %d, want 2", got)
	}
	if got := countTrue(false, false); got != 0 {
		t.Errorf("countTrue = %d, want 0", got)
	}
}

// TestScheduleInstallWarns checks that installing the weekly refresh names the key and
// the credentials it will not have, and says nothing when it has all it needs.
func TestScheduleInstallWarns(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "launchctl"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	for _, name := range append(credentialNames(), keyring.EnvKey, keyring.EnvPassphrase) {
		t.Setenv(name, "")
	}
	install := func(dir string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetContext(context.Background())
		cmd.SetErr(&out)
		opts := &options{dataDir: dir, keychain: secret.NewWith(&testKeychain{data: map[string]string{
			githubTokenEnv: "saved",
		}})}
		if err := scheduleInstall(cmd, opts, filepath.Join(t.TempDir(), "agent.plist")); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	// A token the keychain holds as well needs no word.
	t.Setenv(githubTokenEnv, "saved")
	if out := install(t.TempDir()); strings.Contains(out, "warning") {
		t.Errorf("warned with nothing missing: %s", out)
	}
	t.Setenv(slackTokenEnv, "xoxb-1")
	out := install(t.TempDir())
	if !strings.Contains(out, slackTokenEnv) || strings.Contains(out, githubTokenEnv) {
		t.Errorf("warning = %q, want it to name %s alone", out, slackTokenEnv)
	}

	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyring.EnvKey, key)
	dir := t.TempDir()
	if out := install(dir); !strings.Contains(out, "cannot open an encrypted index") {
		t.Errorf("no word about the key: %s", out)
	}
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", writeOrgCSV(t, dir)); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyring.EnvKey, "")
	if out := install(dir); !strings.Contains(out, "cannot open an encrypted index") {
		t.Errorf("no word about an index already encrypted: %s", out)
	}
}
