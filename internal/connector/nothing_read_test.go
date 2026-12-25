package connector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
)

// TestSlackRefusedChannelIsSkipped verifies a channel Slack refuses for a reason
// other than membership is named as skipped while the rest are read.
func TestSlackRefusedChannelIsSkipped(t *testing.T) {
	t.Parallel()
	client := slackTestServer(t, []string{"C1", "C2", "C3"}, func(channel, _ string) (int, string) {
		switch channel {
		case "C2":
			return http.StatusOK, `{"ok":false,"error":"missing_scope"}`
		case "C3":
			return http.StatusOK, `{"ok":false,"error":"not_in_channel"}`
		}
		return http.StatusOK, slackHistory("9999999990.000100")
	})
	var log bytes.Buffer
	src := NewSlackWithClient(client, SlackOptions{Log: &log})
	if _, err := src.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if diff := cmp.Diff([]string{"c2"}, src.Skipped()); diff != "" {
		t.Errorf("skipped (-want +got):\n%s", diff)
	}
	if !strings.Contains(log.String(), "skipped 1 channels the bot is not in") {
		t.Errorf("log = %q, want it to count only the channel the bot is not in", log.String())
	}
}

// teamsStatus answers every request whose path ends in suffix with status and
// sends the rest on.
type teamsStatus struct {
	// next sends the other requests.
	next http.RoundTripper
	// suffix is the end of the paths answered here.
	suffix string
	// status is the code they are answered with.
	status int
}

// RoundTrip answers one request.
func (s teamsStatus) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(req.URL.Path, s.suffix) {
		return s.next.RoundTrip(req)
	}
	return &http.Response{StatusCode: s.status, Header: http.Header{}, Request: req,
		Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

// TestTeamsNothingReadFails verifies a run that read no channel fails with the
// status it met, no access included, and that one with no channel to read does not.
func TestTeamsNothingReadFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Suffix   string
		Status   int
		NoTeams  bool
		WantCode int
	}{{ // Test 0: No access to any channel's messages.
		Suffix: "/messages", Status: 403, WantCode: 403,
	}, { // Test 1: No access to any team's channels.
		Suffix: "/channels", Status: 403, WantCode: 403,
	}, { // Test 2: A rejected token.
		Suffix: "/messages", Status: 401, WantCode: 401,
	}, { // Test 3: An outage.
		Suffix: "/messages", Status: 503, WantCode: 503,
	}, { // Test 4: The person is in no team.
		Suffix: "/none", NoTeams: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsCompany()
			if test.NoTeams {
				fake.Teams = []fakeapi.GraphTeam{}
			}
			c := newTestTeams(t, fake, TeamsOptions{}, graph.WithHTTPClient(&http.Client{
				Transport: teamsStatus{next: http.DefaultTransport, suffix: test.Suffix, status: test.Status}}))
			_, err := c.Fetch(context.Background())
			var status *httputil.StatusError
			got := 0
			if errors.As(err, &status) {
				got = status.Code
			}
			if got != test.WantCode || (err != nil) != (test.WantCode != 0) {
				t.Errorf("Fetch err = %v, want status %d", err, test.WantCode)
			}
		})
	}
}

// TestSlackExportNothingReadFails verifies an export whose channels are all
// unreadable fails, and one with a readable channel names the others.
func TestSlackExportNothingReadFails(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Files       map[string]string
		WantSkipped []string
		WantErr     bool
	}{{ // Test 0: No channel has a folder.
		WantErr: true, WantSkipped: []string{"ledger", "ops"},
	}, { // Test 1: No day file can be read.
		Files:   map[string]string{"ledger/2026-12-01.json": "{", "ops/2026-12-01.json": "{"},
		WantErr: true, WantSkipped: []string{"ledger", "ops"},
	}, { // Test 2: One channel was read, with nothing recent in it.
		Files: map[string]string{"ledger/2026-12-01.json": "[]"}, WantSkipped: []string{"ops"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeExport(t, dir, map[string]string{
				"users.json":    `[{"id":"U1","profile":{"real_name":"Ada Park","email":"ada@x.com"}}]`,
				"channels.json": `[{"id":"C1","name":"ledger"},{"id":"C2","name":"ops"}]`,
			})
			writeExport(t, dir, test.Files)
			src := NewSlackExport(dir, SlackExportOptions{})
			if _, err := src.Fetch(context.Background()); (err != nil) != test.WantErr {
				t.Errorf("Fetch err = %v, want one %v", err, test.WantErr)
			}
			if diff := cmp.Diff(test.WantSkipped, src.Skipped()); diff != "" {
				t.Errorf("skipped (-want +got):\n%s", diff)
			}
		})
	}
}

// writeExport writes files, keyed by their path in the export, under dir.
func writeExport(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestTablesWithNoUsableRowFail verifies a table holding rows that all name
// nobody fails, while one with no rows, or only blank ones, is empty.
func TestTablesWithNoUsableRowFail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Org     string
		Matters string
		Want    error
	}{{ // Test 0: Every row lacks a person.
		Org: "name,email,title\n,,Engineer\n", Matters: "timekeeper,matter\n,Ledger\n", Want: ErrNoRows,
	}, { // Test 1: A header alone.
		Org: "name,email,title\n", Matters: "timekeeper,matter\n",
	}, { // Test 2: Blank rows alone.
		Org: "name,email,title\n,,\n", Matters: "timekeeper,matter\n,\n",
	}, { // Test 3: One row of two names a person.
		Org: "name,email,title\n,,Engineer\nAda Park,,\n", Matters: "timekeeper,matter\n,Ledger\nAda Park,Ledger\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if _, err := (&OrgCSV{}).parse(context.Background(), strings.NewReader(test.Org)); !errors.Is(err, test.Want) {
				t.Errorf("org csv err = %v, want %v", err, test.Want)
			}
			if _, err := (&Matters{}).parse(context.Background(), strings.NewReader(test.Matters)); !errors.Is(err, test.Want) {
				t.Errorf("matters err = %v, want %v", err, test.Want)
			}
		})
	}
}
