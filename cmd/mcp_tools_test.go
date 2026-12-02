package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// mcpReply is one tools/call response line.
type mcpReply struct {
	// ID is the request id the reply answers.
	ID int `json:"id"`
	// Result is the tool's payload.
	Result struct {
		// Content holds the text the tool returned.
		Content []struct {
			// Text is the tool's text output or error message.
			Text string `json:"text"`
		} `json:"content"`
		// IsError is set when the tool returned an error.
		IsError bool `json:"isError"`
	} `json:"result"`
}

// TestMCPTools drives every MCP tool over stdio against the saved demo and
// checks each answer and each refusal.
func TestMCPTools(t *testing.T) {
	t.Parallel()
	dir := savedDemo(t)
	tests := []struct {
		Tool      string
		Args      string
		WantError bool
		WantText  string
		// NoText must not appear in the reply.
		NoText string
	}{{ // Test 0: Keyword ask finds people.
		Tool: "whotoask_ask", Args: `{"question":"billing retries"}`, WantText: "people",
	}, { // Test 1: No llm mode over MCP.
		Tool: "whotoask_ask", Args: `{"question":"billing retries","mode":"llm"}`, WantError: true,
		WantText: "no llm mode",
	}, { // Test 2: An ask with no question is refused.
		Tool: "whotoask_ask", Args: `{}`, WantError: true, WantText: "needs a question",
	}, { // Test 3: A known person returns a profile.
		Tool: "whotoask_person", Args: fmt.Sprintf(`{"id":%q}`, demoPerson), WantText: demoPerson,
	}, { // Test 4: An unknown person is an error.
		Tool: "whotoask_person", Args: `{"id":"nobody@nowhere.test"}`, WantError: true,
		WantText: "unknown person",
	}, { // Test 5: A person call with no id is refused.
		Tool: "whotoask_person", Args: `{}`, WantError: true, WantText: "needs an id",
	}, { // Test 6: The people directory lists the demo person.
		Tool: "whotoask_directory", Args: `{"kind":"people"}`, WantText: demoPerson,
		NoText: `"topics"`,
	}, { // Test 7: Channels list.
		Tool: "whotoask_directory", Args: `{"kind":"channels"}`, WantText: "[",
	}, { // Test 8: Teams list.
		Tool: "whotoask_directory", Args: `{"kind":"teams"}`, WantText: "[",
	}, { // Test 9: Topics list.
		Tool: "whotoask_directory", Args: `{"kind":"topics"}`, WantText: "[",
	}, { // Test 10: An unknown kind is an error.
		Tool: "whotoask_directory", Args: `{"kind":"pets"}`, WantError: true, WantText: "unknown kind",
	}, { // Test 11: Recall answers over the demo person's conversations.
		Tool: "whotoask_recall", Args: fmt.Sprintf(`{"question":"payment webhook retries","person":%q}`,
			demoPerson), WantText: "{",
	}, { // Test 12: Recall needs a person.
		Tool: "whotoask_recall", Args: `{"question":"payment webhook retries"}`, WantError: true,
		WantText: "needs a person",
	}, { // Test 13: Recall needs a question.
		Tool: "whotoask_recall", Args: `{}`, WantError: true, WantText: "needs a question",
	}}
	var in strings.Builder
	for testNum, test := range tests {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call",`+
			`"params":{"name":%q,"arguments":%s}}`+"\n", testNum, test.Tool, test.Args)
	}
	got := runMCP(t, dir, in.String())
	for testNum, test := range tests {
		r, ok := got[testNum]
		if !ok || len(r.Result.Content) == 0 {
			t.Errorf("test %d: no reply for %s", testNum, test.Tool)
			continue
		}
		if r.Result.IsError != test.WantError {
			t.Errorf("test %d: %s isError = %t, want %t: %s", testNum, test.Tool, r.Result.IsError,
				test.WantError, r.Result.Content[0].Text)
		}
		if !strings.Contains(r.Result.Content[0].Text, test.WantText) {
			t.Errorf("test %d: %s text lacks %q: %.200s", testNum, test.Tool, test.WantText,
				r.Result.Content[0].Text)
		}
		if test.NoText != "" && strings.Contains(r.Result.Content[0].Text, test.NoText) {
			t.Errorf("test %d: %s text holds %q: %.200s", testNum, test.Tool, test.NoText,
				r.Result.Content[0].Text)
		}
	}
}

// TestMCPDirectoryPeopleRowKeys verifies every people row the MCP directory
// tool returns holds only who the person is and where they sit. In the sample
// Heidi is the only holder of one subject and has stopped working on another,
// and neither reaches her row.
func TestMCPDirectoryPeopleRowKeys(t *testing.T) {
	t.Parallel()
	got := runMCP(t, savedDemo(t), `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
		`"params":{"name":"whotoask_directory","arguments":{"kind":"people"}}}`+"\n")
	r, ok := got[1]
	if !ok || len(r.Result.Content) == 0 || r.Result.IsError {
		t.Fatalf("whotoask_directory people: no answer: %+v", r)
	}
	var people []map[string]any
	if err := json.Unmarshal([]byte(r.Result.Content[0].Text), &people); err != nil {
		t.Fatalf("decode people: %v", err)
	}
	allowed := []string{"deactivated", "email", "id", "managerId", "name", "org", "team", "title"}
	var heidi []string
	for _, row := range people {
		keys := slices.Sorted(maps.Keys(row))
		for _, k := range keys {
			if !slices.Contains(allowed, k) {
				t.Errorf("people row %v carries %q", row["id"], k)
			}
		}
		if row["id"] == "heidi@example.com" {
			heidi = keys
		}
	}
	want := []string{"email", "id", "managerId", "name", "team", "title"}
	if diff := cmp.Diff(want, heidi); diff != "" {
		t.Errorf("heidi row keys mismatch (-want +got):\n%s", diff)
	}
}

// TestMCPDirectoryTeamRowKeys verifies every team row the MCP directory tool
// returns names the team, its org, and its size, and never what the team works
// on, since a team is a list of people and never an area.
func TestMCPDirectoryTeamRowKeys(t *testing.T) {
	t.Parallel()
	got := runMCP(t, savedDemo(t), `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
		`"params":{"name":"whotoask_directory","arguments":{"kind":"teams"}}}`+"\n")
	r, ok := got[1]
	if !ok || len(r.Result.Content) == 0 || r.Result.IsError {
		t.Fatalf("whotoask_directory teams: no answer: %+v", r)
	}
	var teams []map[string]any
	if err := json.Unmarshal([]byte(r.Result.Content[0].Text), &teams); err != nil {
		t.Fatalf("decode teams: %v", err)
	}
	if len(teams) == 0 {
		t.Fatal("whotoask_directory teams: no rows")
	}
	allowed := []string{"group", "name", "org", "people"}
	for _, row := range teams {
		for _, k := range slices.Sorted(maps.Keys(row)) {
			if !slices.Contains(allowed, k) {
				t.Errorf("team row %v carries %q", row["name"], k)
			}
		}
	}
}

// runMCP feeds the request lines to the MCP server over stdio against the data
// directory and returns each reply by its request id.
func runMCP(t *testing.T, dir, requests string) map[int]mcpReply {
	t.Helper()
	var out, errBuf bytes.Buffer
	root := newRootCmd()
	root.SetIn(strings.NewReader(requests))
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"mcp", "--data-dir", dir})
	if err := root.Execute(); err != nil {
		t.Fatalf("mcp: %v\n%s", err, errBuf.String())
	}
	got := make(map[int]mcpReply)
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		var r mcpReply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("decode reply: %v\n%s", err, sc.Bytes())
		}
		got[r.ID] = r
	}
	return got
}
