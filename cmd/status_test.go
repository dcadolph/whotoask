package cmd

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/keyring"
)

// TestStatusHostsAndPolicy verifies status carries the hosts each source contacted, how many
// people the exclusion list keeps out, and the policy in force, as JSON keys and as text lines.
func TestStatusHostsAndPolicy(t *testing.T) {
	t.Setenv(keyring.EnvKey, "")
	t.Setenv(keyring.EnvPassphrase, "")
	dir := t.TempDir()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmd(t, "index", "--data-dir", dir, "--source", "org-csv", "--file", people); err != nil {
		t.Fatalf("index: %v", err)
	}
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	if err := engine.NewStore(engine.Dir(dir), nil).RecordHosts(engine.HostRun{
		Source: "jira", At: at, Hosts: []engine.HostContact{{Host: "intranet.example.invalid", Failed: true}},
	}); err != nil {
		t.Fatal(err)
	}

	out, _, err := runCmd(t, "status", "--json", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	var got struct {
		Hosts    []engine.ContactedHost `json:"hosts"`
		Excluded *int                   `json:"excluded"`
		Policy   *engine.PolicyInForce  `json:"policy"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("status is not JSON: %v\n%s", err, out)
	}
	wantHosts := []engine.ContactedHost{{Host: "intranet.example.invalid", Source: "jira", LastAt: at, Failed: true}}
	if diff := cmp.Diff(wantHosts, got.Hosts); diff != "" {
		t.Errorf("hosts mismatch (-want +got):\n%s", diff)
	}
	if got.Excluded == nil || *got.Excluded != 0 {
		t.Errorf("excluded = %v, want 0\n%s", got.Excluded, out)
	}
	if got.Policy == nil || *got.Policy != (engine.PolicyInForce{Mode: "strict"}) {
		t.Errorf("policy = %v, want strict and unlocked\n%s", got.Policy, out)
	}

	text, _, err := runCmd(t, "status", "--human", "--data-dir", dir)
	if err != nil {
		t.Fatalf("status --human: %v", err)
	}
	for _, re := range []string{
		`(?m)^\s+Hosts\s+intranet\.example\.invalid · jira · .* · failed$`,
		`(?m)^\s+Kept out\s+nobody$`,
		`(?m)^\s+Policy\s+strict$`,
	} {
		if !regexp.MustCompile(re).Match(text) {
			t.Errorf("text output does not match %s:\n%s", re, text)
		}
	}
}
