package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/secret"
	"github.com/dcadolph/whotoask/internal/vault"
)

func TestDiagnose(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	healthy := doctorFacts{
		IndexPath: "/d/index.json", IndexLoaded: true, People: 100,
		BuiltAt: now.Add(-time.Hour), Now: now, Embeddings: true,
		IndexSources: []string{"slack"}, Configured: map[string]bool{"slack": true, "github": false},
	}
	tests := []struct {
		Facts     doctorFacts
		WantName  string
		WantLevel checkLevel
		WantFails int
	}{{ // Test 0: No index is a hard failure with a build fix.
		Facts: doctorFacts{
			IndexPath: "/d/index.json", IndexLoaded: false, IndexErr: fs.ErrNotExist, Now: now,
			Configured: map[string]bool{"slack": false},
		},
		WantName: "index", WantLevel: levelFail, WantFails: 1,
	}, { // Test 1: A healthy index passes with no failures.
		Facts: healthy, WantName: "freshness", WantLevel: levelOK, WantFails: 0,
	}, { // Test 2: A stale index warns for a refresh.
		Facts:    func() doctorFacts { f := healthy; f.BuiltAt = now.Add(-60 * 24 * time.Hour); return f }(),
		WantName: "freshness", WantLevel: levelWarn, WantFails: 0,
	}, { // Test 3: A file written an hour ago is stale when the last read that worked is old.
		Facts:    func() doctorFacts { f := healthy; f.ReadAt = now.Add(-60 * 24 * time.Hour); return f }(),
		WantName: "freshness", WantLevel: levelWarn, WantFails: 0,
	}, { // Test 4: An empty index warns.
		Facts:    func() doctorFacts { f := healthy; f.People = 0; return f }(),
		WantName: "content", WantLevel: levelWarn, WantFails: 0,
	}, { // Test 5: A source in the index whose credentials went missing warns.
		Facts: func() doctorFacts {
			f := healthy
			f.IndexSources = []string{"github"}
			f.Configured = map[string]bool{"github": false}
			return f
		}(),
		WantName: "source:github", WantLevel: levelWarn, WantFails: 0,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			findings := diagnose(test.Facts)
			fails := 0
			var found *finding
			for i := range findings {
				if findings[i].Level == levelFail {
					fails++
				}
				if findings[i].Name == test.WantName {
					found = &findings[i]
				}
			}
			if fails != test.WantFails {
				t.Errorf("fails = %d, want %d", fails, test.WantFails)
			}
			if found == nil {
				t.Fatalf("no finding named %q in %+v", test.WantName, findings)
				return
			}
			if found.Level != test.WantLevel {
				t.Errorf("%q level = %d, want %d", test.WantName, found.Level, test.WantLevel)
			}
		})
	}
}

// TestDiagnoseTellsMissingFromBroken checks the two ways an index fails to load
// read differently. A first run has no index yet, which is expected and needs a
// build; an index that exists but cannot be parsed is a real fault, and telling
// somebody to build one would be the wrong advice.
func TestDiagnoseTellsMissingFromBroken(t *testing.T) {
	t.Parallel()
	base := doctorFacts{
		IndexPath: "/d/index.json", IndexLoaded: false, Now: time.Now(),
		Configured: map[string]bool{"slack": false},
	}
	find := func(f doctorFacts) string {
		for _, got := range diagnose(f) {
			if got.Name == "index" {
				return got.Detail
			}
		}
		t.Fatal("no index finding")
		return ""
	}

	missing := base
	missing.IndexErr = fmt.Errorf("index: open: %w", fs.ErrNotExist)
	if got := find(missing); !strings.Contains(got, "no index at /d/index.json yet") {
		t.Errorf("missing index detail = %q, want it to say there is not one yet", got)
	}

	broken := base
	broken.IndexErr = fmt.Errorf("index: open: %w", errors.New("unexpected end of JSON input"))
	got := find(broken)
	if !strings.Contains(got, "unexpected end of JSON input") {
		t.Errorf("broken index detail = %q, want the actual cause", got)
	}
	// The wrapping the error collected on its way here is noise to the reader.
	if strings.Contains(got, "index: open:") {
		t.Errorf("broken index detail = %q, want the cause without its wrapping", got)
	}
}

// TestEncryptionFinding checks doctor reports the file's own state, never key
// configuration. A key set after the last write leaves the file plaintext, and
// the old check called that "encrypted at rest": the exact false assurance a
// stolen-laptop threat model cannot afford.
func TestEncryptionFinding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantDetail    string
		WantFix       string
		WantLevel     checkLevel
		KeyConfigured bool
		OnDisk        bool
	}{{ // Test 0: No key, plain file: nothing to fix, stated plainly.
		WantDetail: "index file is not encrypted at rest", WantLevel: levelOK,
	}, { // Test 1: Sealed file reports encrypted whatever the key state.
		KeyConfigured: true, OnDisk: true,
		WantDetail: "index file is encrypted at rest", WantLevel: levelOK,
	}, { // Test 2: Key configured over a plaintext file warns with the fix,
		// because the operator believes the disk is protected and it is not.
		KeyConfigured: true, OnDisk: false,
		WantDetail: "an encryption key is configured but the index file on disk is still plaintext",
		WantLevel:  levelWarn, WantFix: "whotoask vault encrypt",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := encryptionFinding(doctorFacts{
				KeyConfigured: test.KeyConfigured, EncryptedOnDisk: test.OnDisk,
			})
			if got.Detail != test.WantDetail {
				t.Errorf("detail = %q, want %q", got.Detail, test.WantDetail)
			}
			if got.Level != test.WantLevel {
				t.Errorf("level = %v, want %v", got.Level, test.WantLevel)
			}
			if got.Fix != test.WantFix {
				t.Errorf("fix = %q, want %q", got.Fix, test.WantFix)
			}
		})
	}
}

// TestOwnershipFinding checks the gap between declared owners and recorded work
// is reported as something to fix rather than left to look like turnover. Those
// owners look inactive everywhere they appear, so every area they own reads as
// drifted, and the usual cause is identities that were never joined.
func TestOwnershipFinding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name      string
		Declared  int
		Unlinked  int
		WantFound bool
		WantLevel checkLevel
	}{{ // Test 0: No declared ownership at all, so there is nothing to say.
		Name: "nothing declared", Declared: 0, Unlinked: 0, WantFound: false,
	}, { // Test 1: Every owner accounted for.
		Name: "all linked", Declared: 40, Unlinked: 0, WantFound: false,
	}, { // Test 2: A few unlinked is ordinary turnover, worth stating, not fixing.
		Name: "a few unlinked", Declared: 40, Unlinked: 4,
		WantFound: true, WantLevel: levelOK,
	}, { // Test 3: Most of them unlinked is a join that did not happen.
		Name: "most unlinked", Declared: 746, Unlinked: 457,
		WantFound: true, WantLevel: levelWarn,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			got, ok := ownershipFinding(doctorFacts{
				DeclaredOwners: test.Declared, UnlinkedOwners: test.Unlinked,
			})
			if ok != test.WantFound {
				t.Fatalf("reported = %v, want %v", ok, test.WantFound)
			}
			if !ok {
				return
			}
			if got.Level != test.WantLevel {
				t.Errorf("level = %v, want %v (%s)", got.Level, test.WantLevel, got.Detail)
			}
			if test.WantLevel == levelWarn && got.Fix == "" {
				t.Error("a warning with no fix leaves the reader nothing to do")
			}
		})
	}
}

// TestCheckLevelMarshalsAsAWord checks that JSON names each level as a word.
func TestCheckLevelMarshalsAsAWord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantText string
		Level    checkLevel
	}{{ // Test 0: A passing check.
		Level: levelOK, WantText: `"level":"ok"`,
	}, { // Test 1: A warning.
		Level: levelWarn, WantText: `"level":"warn"`,
	}, { // Test 2: A failure.
		Level: levelFail, WantText: `"level":"fail"`,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := json.Marshal(finding{Name: "index", Level: test.Level})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if !strings.Contains(string(raw), test.WantText) {
				t.Errorf("json = %s, want %s", raw, test.WantText)
			}
		})
	}
}

// TestDoctorHonorsTheOutputFlags checks that doctor writes JSON when asked or
// piped and text only when a person asks for it, and still exits nonzero when a
// check fails.
func TestDoctorHonorsTheOutputFlags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Flag     string
		WantJSON bool
	}{{ // Test 0: --json forces JSON.
		Flag: "--json", WantJSON: true,
	}, { // Test 1: Piped output is JSON by default.
		Flag: "", WantJSON: true,
	}, { // Test 2: --human forces text.
		Flag: "--human", WantJSON: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			args := []string{"doctor", "--data-dir", t.TempDir()}
			if test.Flag != "" {
				args = append(args, test.Flag)
			}
			out, _, err := runCmd(t, args...)
			if err == nil {
				t.Error("doctor with no index: want a nonzero exit")
			}
			if !test.WantJSON {
				if !strings.HasPrefix(string(out), "[FAIL] index: ") {
					t.Errorf("text output = %q, want the index failure first", out)
				}
				return
			}
			var got struct {
				Findings []struct {
					Name, Level, Detail, Fix string
				} `json:"findings"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("output is not JSON: %v\n%s", err, out)
			}
			if len(got.Findings) == 0 || got.Findings[0].Name != "index" ||
				got.Findings[0].Level != "fail" || got.Findings[0].Fix == "" {
				t.Errorf("findings = %+v, want the index failure with its fix first", got.Findings)
			}
		})
	}
}

// TestConfiguredConnectorsTeams verifies doctor counts Microsoft Teams as set
// only when the tenant, the client id, and the sign-in all resolve.
func TestConfiguredConnectorsTeams(t *testing.T) {
	for _, e := range []string{teamsTenantEnv, teamsClientIDEnv, teamsRefreshEnv} {
		t.Setenv(e, "")
	}
	all := map[string]string{teamsTenantEnv: "tenant-1", teamsClientIDEnv: "client-1", teamsRefreshEnv: "r"}
	tests := []struct {
		Stored     map[string]string
		WantTeams  bool
		WantListed bool
	}{{ // Test 0: Nothing stored.
		Stored: map[string]string{}, WantListed: true,
	}, { // Test 1: The ids with no sign-in.
		Stored:     map[string]string{teamsTenantEnv: "tenant-1", teamsClientIDEnv: "client-1"},
		WantListed: true,
	}, { // Test 2: All three.
		Stored: all, WantTeams: true, WantListed: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			store := secret.NewWith(&testKeychain{data: test.Stored})
			got, listed := configuredConnectors(store.Resolve)["teams"]
			if diff := cmp.Diff([]bool{test.WantTeams, test.WantListed}, []bool{got, listed}); diff != "" {
				t.Errorf("teams mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDoctorFixes checks the fix doctor prints for each state of the index: the
// recorded run where one is needed, the key for a sealed index, and words when no
// run was recorded.
func TestDoctorFixes(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	one := []string{"whotoask index --source org-csv --file=/a.csv"}
	two := append(one, "whotoask index --source git --repo-path /b")
	old := now.Add(-2 * staleAfter)
	tests := []struct {
		Name  string
		Facts doctorFacts
		Want  string
	}{{ // Test 0: A stale index is refreshed.
		Name: "freshness", Facts: doctorFacts{IndexLoaded: true, BuiltAt: old, Now: now, Reruns: one},
		Want: "whotoask refresh",
	}, { // Test 1: So is one with no build time.
		Name: "freshness", Facts: doctorFacts{IndexLoaded: true, Now: now, Reruns: one}, Want: "whotoask refresh",
	}, { // Test 2: With no recorded run a refresh has nothing to replay.
		Name: "freshness", Facts: doctorFacts{IndexLoaded: true, BuiltAt: old, Now: now},
		Want: "whotoask index --source SOURCE, with the flags that source takes and --merge",
	}, { // Test 3: Vectors come from one recorded run.
		Name: "embeddings", Facts: doctorFacts{IndexLoaded: true, Now: now, Reruns: two},
		Want: one[0] + " --merge --embed",
	}, { // Test 4: A damaged index is built again, then the other sources join it.
		Name: "index", Facts: doctorFacts{IndexErr: index.ErrDamaged, Now: now, Reruns: two},
		Want: one[0] + " && whotoask refresh",
	}, { // Test 5: An encrypted index needs its key and never a new index.
		Name: "index", Facts: doctorFacts{IndexErr: vault.ErrEncrypted, Now: now},
		Want: "set WHOTOASK_INDEX_KEY or WHOTOASK_INDEX_PASSPHRASE to what the index was encrypted with",
	}, { // Test 6: One sealed under a raw key opens with nothing else.
		Name: "index", Facts: doctorFacts{IndexErr: vault.ErrEncrypted, NeedsKey: true, Now: now},
		Want: "set WHOTOASK_INDEX_KEY to the key the index was encrypted with",
	}}
	for testNum, test := range tests {
		got := "no such finding"
		for _, f := range diagnose(test.Facts) {
			if f.Name == test.Name {
				got = f.Fix
			}
		}
		if got != test.Want {
			t.Errorf("test %d: %s fix = %q, want %q", testNum, test.Name, got, test.Want)
		}
	}
}

// TestIndexCommands checks that a recorded run reads back as the command that ran it,
// with a path that holds a space quoted for a shell.
func TestIndexCommands(t *testing.T) {
	t.Parallel()
	inv := engine.Invocations{
		"org-csv": {"file:/a b.csv": {Flags: []string{"--file=/our people's.csv"}}},
		"git":     {"repo:/x": {Flags: []string{"--repo-path", "/x"}}},
	}
	want := []string{
		"whotoask index --source git --repo-path /x",
		`whotoask index --source org-csv '--file=/our people'\''s.csv'`,
	}
	if diff := cmp.Diff(want, indexCommands(inv)); diff != "" {
		t.Errorf("commands mismatch (-want +got):\n%s", diff)
	}
}

// TestDoctorFixesRun checks that the fixes doctor prints for a stale index and for one
// with no vectors run as printed, up to the model the second one needs.
func TestDoctorFixesRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	csv := writeOrgCSV(t, dir)
	at := []string{"--data-dir", dir}
	if _, _, err := runCmd(t, append(at, "index", "--source", "org-csv", "--file", csv)...); err != nil {
		t.Fatal(err)
	}
	out, _, err := runCmd(t, append(at, "doctor", "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Findings []struct{ Name, Fix string }
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatal(err)
	}
	fixes := map[string]string{"freshness": "whotoask refresh"}
	for _, f := range report.Findings {
		if f.Name == "embeddings" {
			fixes[f.Name] = strings.TrimSuffix(f.Fix, " --embed")
		}
	}
	if len(fixes) != 2 {
		t.Fatalf("no embeddings finding in %s", out)
	}
	for name, fix := range fixes {
		if _, _, err := runCmd(t, append(at, strings.Fields(fix)[1:]...)...); err != nil {
			t.Errorf("%s: %q failed: %v", name, fix, err)
		}
	}
}
