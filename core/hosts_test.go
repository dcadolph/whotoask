package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
)

// statusOf returns the status of h at nowUnix, decoded.
func statusOf(t *testing.T, h *Handle, nowUnix int64) statusView {
	t.Helper()
	raw, err := h.Status(nowUnix)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var v statusView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return v
}

// TestStatusHosts verifies Status lists the host each run of a source contacted and whether it
// failed, following the newest run: a wrong token fails it, the right one clears it, and a
// refresh with the wrong token fails it again.
func TestStatusHosts(t *testing.T) {
	t.Parallel()
	site := authJira(t)
	dir := filepath.Join(t.TempDir(), "data")
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	flags := "--jira-server\n--jira-url=" + site + "\n--jira-project\nKAFKA"
	start := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	tests := []struct {
		Token      string
		Refresh    bool
		WantIndex  bool
		WantFailed bool
	}{{ // Test 0: A first index with the wrong token fails, leaves no index, and fails the host.
		Token: "wrong", WantFailed: true,
	}, { // Test 1: An index with the right token makes the host not failed, at the new time.
		Token: "good", WantIndex: true,
	}, { // Test 2: A refresh with the wrong token fails the host again.
		Token: "wrong", Refresh: true, WantIndex: true, WantFailed: true,
	}}
	// The steps share one handle and run in order.
	for testNum, test := range tests {
		now := start.Add(time.Duration(testNum) * time.Hour)
		h.SetSecrets(mapSecrets{engine.JiraTokenEnv: test.Token})
		if test.Refresh {
			if _, err := h.Refresh("jira", now.Unix(), false, false); err != nil {
				t.Fatalf("test %d: Refresh: %v", testNum, err)
			}
		} else if _, err := h.Index("jira", flags, now.Unix(), false); (err == nil) != test.WantIndex {
			t.Fatalf("test %d: Index error = %v, want success %t", testNum, err, test.WantIndex)
		}
		if _, err := os.Stat(engine.Dir(dir).Index()); (err == nil) != test.WantIndex {
			t.Errorf("test %d: index exists = %t, want %t", testNum, err == nil, test.WantIndex)
		}
		want := []engine.ContactedHost{{Host: "127.0.0.1", Source: "jira", LastAt: now, Failed: test.WantFailed}}
		if diff := cmp.Diff(want, statusOf(t, h, now.Unix()).Hosts); diff != "" {
			t.Errorf("test %d: hosts mismatch (-want +got):\n%s", testNum, diff)
		}
	}
}

// TestStatusExcludedAndPolicy verifies Status counts the people the exclusion list keeps out
// and names the strict, unlocked policy the core runs under.
func TestStatusExcludedAndPolicy(t *testing.T) {
	t.Parallel()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC).Unix()
	if _, err := h.Index("org-csv", "--file="+people, now, false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	got := statusOf(t, h, now)
	if got.Excluded != 0 || got.Policy != (engine.PolicyInForce{Mode: "strict"}) {
		t.Errorf("fresh index: excluded %d, policy %+v, want 0 and strict unlocked", got.Excluded, got.Policy)
	}
	if _, err := h.ForgetPerson("angela.malone@example.com"); err != nil {
		t.Fatalf("ForgetPerson: %v", err)
	}
	if got := statusOf(t, h, now); got.Excluded != 1 {
		t.Errorf("after a forget: excluded %d, want 1", got.Excluded)
	}
}

// TestImportSampleContactsNoHost verifies loading the sample company writes no host log and
// leaves the status's host list empty rather than absent.
func TestImportSampleContactsNoHost(t *testing.T) {
	t.Parallel()
	bundled := t.TempDir()
	copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
	dir := filepath.Join(t.TempDir(), "data")
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC).Unix()
	if _, err := h.ImportSample(bundled, now); err != nil {
		t.Fatalf("ImportSample: %v", err)
	}
	if _, err := os.Stat(engine.Dir(dir).Hosts()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("loading the sample left a host log: %v", err)
	}
	raw, err := h.Status(now)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if got := string(keys["hosts"]); got != "[]" {
		t.Errorf("hosts = %s, want []", got)
	}
}
