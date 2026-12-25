package cmd

import (
	"errors"
	"strings"
	"testing"
)

// TestExtraArgumentsRefused checks that a command that takes no arguments refuses
// them rather than dropping them, and says how to pass several repositories when
// a shell expanded a * after a path flag.
func TestExtraArgumentsRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Args string
		Want string
	}{{ // Test 0: The rest of a * after --repo-path.
		Args: "index --source git --repo-path a b c", Want: `got "b", "c". --repo-path takes one path`,
	}, { // Test 1: A second file.
		Args: "index --source org-csv --file a.csv b.csv", Want: `got "b.csv"`,
	}, { // Test 2: A repository named without its flag.
		Args: "demo .", Want: `got "."`,
	}, { // Test 3: The rest of a * after --repo.
		Args: "demo --repo a b c d e f", Want: `got "b", "c", "d", and 2 more. --repo takes one path`,
	}, { // Test 4: The other commands that take none.
		Args: "serve x", Want: "whotoask serve takes no arguments",
	}, { // Test 5: The MCP server.
		Args: "mcp x", Want: "whotoask mcp takes no arguments",
	}, { // Test 6: The bot.
		Args: "bot x", Want: "whotoask bot takes no arguments",
	}, { // Test 7: The version.
		Args: "version x", Want: "whotoask version takes no arguments",
	}, { // Test 8: The list of votes.
		Args: "feedback list x", Want: "whotoask feedback list takes no arguments",
	}, { // Test 9: Clearing votes.
		Args: "feedback clear x --all", Want: "whotoask feedback clear takes no arguments",
	}}
	for testNum, test := range tests {
		_, _, err := runCmd(t, append(strings.Fields(test.Args), "--data-dir", t.TempDir())...)
		if !errors.Is(err, ErrBadArgs) || !strings.Contains(err.Error(), test.Want) {
			t.Errorf("test %d: whotoask %s: err = %v, want it to say %q", testNum, test.Args, err, test.Want)
		}
	}
}

// TestUnknownSubcommandRefused checks that a mistyped command of a group fails and
// names the close one, and that the group alone still prints its help.
func TestUnknownSubcommandRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Args string
		Want string
	}{{ // Test 0: Two letters swapped.
		Args: "vault encyrpt", Want: `whotoask vault has no command "encyrpt". Did you mean encrypt?`,
	}, { // Test 1: Nothing close.
		Args: "archive empty", Want: `whotoask archive has no command "empty"`,
	}, { // Test 2: The votes.
		Args: "feedback vote", Want: `whotoask feedback has no command "vote"`,
	}, { // Test 3: The facts.
		Args: "fact remove", Want: `whotoask fact has no command "remove"`,
	}}
	for testNum, test := range tests {
		_, _, err := runCmd(t, append(strings.Fields(test.Args), "--data-dir", t.TempDir())...)
		if !errors.Is(err, ErrBadArgs) || !strings.Contains(err.Error(), test.Want) {
			t.Errorf("test %d: whotoask %s: err = %v, want it to say %q", testNum, test.Args, err, test.Want)
		}
	}
	if out, _, err := runCmd(t, "vault"); err != nil || !strings.Contains(string(out), "keygen") {
		t.Errorf("whotoask vault = %v, want its help", err)
	}
}
