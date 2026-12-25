package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	zkeyring "github.com/zalando/go-keyring"

	"github.com/dcadolph/whotoask/internal/secret"
)

// errLocked is what a keychain that refuses says.
var errLocked = errors.New("exit status 36: User interaction is not allowed")

// deleteOnlyKeychain answers each delete with a fixed error by name, and an absent
// entry for any other name.
type deleteOnlyKeychain map[string]error

// Get reports every entry absent.
func (deleteOnlyKeychain) Get(string) (string, error) { return "", zkeyring.ErrNotFound }

// Set stores nothing.
func (deleteOnlyKeychain) Set(string, string) error { return nil }

// Delete returns the error set for name.
func (k deleteOnlyKeychain) Delete(name string) error {
	if err, ok := k[name]; ok {
		return err
	}
	return zkeyring.ErrNotFound
}

// TestConnectForgetSaysWhatIsGone checks that connect --forget reports a credential
// gone only when the keychain removed it or holds none, and otherwise fails and
// names it.
func TestConnectForgetSaysWhatIsGone(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Keychain deleteOnlyKeychain
		Want     string
		WantErr  string
	}{{ // Test 0: Nothing is stored.
		Keychain: deleteOnlyKeychain{}, Want: "No stored credentials for Jira",
	}, { // Test 1: All three are removed.
		Keychain: deleteOnlyKeychain{jiraURLEnv: nil, jiraEmailEnv: nil, jiraTokenEnv: nil},
		Want:     "Removed 3 stored credential(s) for Jira",
	}, { // Test 2: The keychain is locked.
		Keychain: deleteOnlyKeychain{jiraURLEnv: errLocked, jiraEmailEnv: errLocked, jiraTokenEnv: errLocked},
		WantErr:  jiraTokenEnv,
	}, { // Test 3: One is removed and the keychain refuses the token.
		Keychain: deleteOnlyKeychain{jiraURLEnv: nil, jiraTokenEnv: errLocked},
		Want:     "Removed 1 stored credential(s)", WantErr: jiraTokenEnv,
	}, { // Test 4: The machine has no keychain, so nothing can be in one.
		Keychain: deleteOnlyKeychain{
			jiraURLEnv: secret.ErrNoKeychain, jiraEmailEnv: secret.ErrNoKeychain, jiraTokenEnv: secret.ErrNoKeychain,
		},
		Want: "No stored credentials for Jira",
	}}
	for testNum, test := range tests {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		err := runForget(cmd, secret.NewWith(test.Keychain), jiraSpec())
		if !strings.Contains(out.String(), test.Want) {
			t.Errorf("test %d: said %q, want %q", testNum, out.String(), test.Want)
		}
		if test.WantErr == "" && err != nil {
			t.Errorf("test %d: err = %v, want nil", testNum, err)
		}
		if test.WantErr != "" {
			if !errors.Is(err, errLocked) || !strings.Contains(err.Error(), test.WantErr) {
				t.Errorf("test %d: err = %v, want the keychain's error naming %s", testNum, err, test.WantErr)
			}
			if strings.Contains(out.String(), "No stored credentials") {
				t.Errorf("test %d: said nothing is stored while the keychain refused to answer", testNum)
			}
		}
	}
}
