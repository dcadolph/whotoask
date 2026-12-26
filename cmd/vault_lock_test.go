package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// copyStores copies the files called names from one data directory to another.
func copyStores(t *testing.T, from, to string, names ...string) {
	t.Helper()
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(from, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(to, name), raw, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

// sealedOnDisk reports whether the store called name in dir is sealed.
func sealedOnDisk(t *testing.T, dir, name string) bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return vault.IsEncrypted(raw)
}

// TestRewritesKeepWhatAnotherRunWrote verifies vault encrypt, vault decrypt, and
// archive prune wait for a run that holds the index lock and then rewrite what that
// run saved, not what was there when they started. It sets the key in the
// environment, so it cannot run in parallel.
func TestRewritesKeepWhatAnotherRunWrote(t *testing.T) {
	jira := startJiraWith(t, "jane.roe@x.com")
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	stores := []string{"index.json", "index.sources.json", "episodes.json"}
	tests := []struct {
		Args   []string
		Sealed bool
	}{{ // Test 0: Encrypt.
		Args: []string{"vault", "encrypt"},
	}, { // Test 1: Decrypt.
		Args: []string{"vault", "decrypt"}, Sealed: true,
	}, { // Test 2: Prune.
		Args: []string{"archive", "prune", "--older-than-days", "36500"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Setenv(keyring.EnvPassphrase, "")
			t.Setenv(keyring.EnvKey, "")
			if test.Sealed {
				t.Setenv(keyring.EnvKey, key)
			}
			before, after := t.TempDir(), t.TempDir()
			bob := tempFile(t, "bob.csv", "name,email,topics\nBob Marsh,bob.marsh@x.com,kafka\n")
			for _, dir := range []string{before, after} {
				runOK(t, "index", "--data-dir", dir, "--file", bob)
			}
			runOK(t, "index", "--data-dir", after, "--merge", "--episodes",
				"--source", "jira", "--jira-url", jira, "--jira-project", "K")
			t.Setenv(keyring.EnvKey, key)

			// The other run: it holds the lock, saves its work, and lets go.
			unlock, err := util.LockFile(engine.Dir(before).Index() + util.LockSuffix)
			if err != nil {
				t.Fatalf("lock: %v", err)
			}
			done := make(chan error)
			go func() {
				_, errOut, err := runCmd(t, append(test.Args, "--data-dir", before)...)
				if err != nil {
					err = fmt.Errorf("%w\n%s", err, errOut)
				}
				done <- err
			}()
			select {
			case err := <-done:
				t.Fatalf("%v finished while another run held the index lock: %v", test.Args, err)
			case <-time.After(150 * time.Millisecond):
			}
			copyStores(t, after, before, stores...)
			unlock()
			if err := <-done; err != nil {
				t.Fatalf("%v: %v", test.Args, err)
			}

			if test.Args[0] == "vault" {
				for _, name := range stores {
					if got := sealedOnDisk(t, before, name); got == test.Sealed {
						t.Errorf("%s sealed = %t after %v", name, got, test.Args)
					}
				}
			}
			out, errOut, err := runCmd(t, "ask", "--data-dir", before, "--json", "billing")
			if err != nil || !strings.Contains(string(out), "jane.roe@x.com") {
				t.Errorf("the other run's person is gone: %v\n%s%s", err, out, errOut)
			}
			out, errOut, err = runCmd(t, "archive", "status", "--data-dir", before)
			if err != nil || !strings.Contains(string(out), `"conversations":1`) {
				t.Errorf("the other run's conversation is gone: %v\n%s%s", err, out, errOut)
			}
		})
	}
}

// TestVaultFinishesAStoppedRun verifies an encrypt or decrypt stopped after the index
// and before its sources sidecar is finished by the next one, that status shows the
// half that was left, and that the temporary file the stop left goes. It sets the key
// in the environment, so it cannot run in parallel.
func TestVaultFinishesAStoppedRun(t *testing.T) {
	t.Setenv(keyring.EnvPassphrase, "")
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	org := tempFile(t, "org.csv", "name,email,topics\nJane Roe,jane.roe@x.com,billing\n")
	tests := []struct {
		Verb       string
		WantSealed bool
	}{{ // Test 0: Encrypt.
		Verb: "encrypt", WantSealed: true,
	}, { // Test 1: Decrypt.
		Verb: "decrypt",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			dir, old := t.TempDir(), t.TempDir()
			t.Setenv(keyring.EnvKey, "")
			if !test.WantSealed {
				t.Setenv(keyring.EnvKey, key)
			}
			runOK(t, "index", "--data-dir", dir, "--file", org)
			copyStores(t, dir, old, "index.sources.json")
			t.Setenv(keyring.EnvKey, key)
			runOK(t, "vault", test.Verb, "--data-dir", dir)
			copyStores(t, old, dir, "index.sources.json")
			left := filepath.Join(dir, "index.sources.json.tmp-1")
			if err := os.WriteFile(left, []byte("jane.roe@x.com"), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}

			states := func() (index, sources string) {
				t.Helper()
				out, _, err := runCmd(t, "vault", "status", "--data-dir", dir, "--human")
				if err != nil {
					t.Fatalf("status: %v", err)
				}
				for l := range strings.Lines(string(out)) {
					if rest, ok := strings.CutPrefix(l, "index:"); ok {
						index = strings.Fields(rest)[0]
					}
					if rest, ok := strings.CutPrefix(l, "sources:"); ok {
						sources = strings.Fields(rest)[0]
					}
				}
				return index, sources
			}
			if index, sources := states(); index == sources || sources == "" {
				t.Errorf("status before = index %q, sources %q; want it to show the two differ", index, sources)
			}
			said := runOK(t, "vault", test.Verb, "--data-dir", dir)
			for _, name := range []string{"index.json", "index.sources.json"} {
				if got := sealedOnDisk(t, dir, name); got != test.WantSealed {
					t.Errorf("%s sealed = %t after:\n%s", name, got, said)
				}
			}
			if _, err := os.Stat(left); !os.IsNotExist(err) {
				t.Errorf("the temporary file is still there: %v", err)
			}
			if index, sources := states(); index != sources {
				t.Errorf("status after = index %q, sources %q; want the same", index, sources)
			}
		})
	}
}

// TestVaultStatusListsEveryStore verifies status reports each file that vault encrypt
// can seal, which is every file whotoask keeps but the signing key and the marker of
// a loaded sample.
func TestVaultStatusListsEveryStore(t *testing.T) {
	t.Parallel()
	opts := &options{dataDir: "d"}
	listed := map[string]bool{opts.dir().AttestKey(): true, opts.dir().Sample(): true}
	for _, s := range vaultStores(opts) {
		listed[s.path] = true
	}
	for _, path := range opts.dir().Files() {
		if !listed[path] {
			t.Errorf("vault status has no line for %s", path)
		}
	}
}

// TestVaultWithNoIndexCreatesNothing verifies encrypt and decrypt refuse a directory
// with no index before they make a lock in it.
func TestVaultWithNoIndexCreatesNothing(t *testing.T) {
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	t.Setenv(keyring.EnvKey, key)
	for _, verb := range []string{"encrypt", "decrypt"} {
		dir := filepath.Join(t.TempDir(), "absent")
		if _, _, err := runCmd(t, "vault", verb, "--data-dir", dir); err == nil {
			t.Errorf("vault %s with no index succeeded", verb)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("vault %s created the data directory: %v", verb, err)
		}
	}
}
