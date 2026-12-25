package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/fact"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/resolve"
	"github.com/dcadolph/whotoask/internal/simorg"
	"github.com/dcadolph/whotoask/internal/vault"
)

// testKey is a fixed 32-byte raw key for sealing test data directories.
var testKey = []byte("0123456789abcdef0123456789abcdef") //nolint:gochecknoglobals // Not modified, simplifies testing.

// testKeyB64 is testKey in the form whotoask vault keygen prints.
var testKeyB64 = base64.StdEncoding.EncodeToString(testKey) //nolint:gochecknoglobals // Not modified, simplifies testing.

// newTestDataDir writes the simulated company and its conversations to a temp
// data directory sealed with c, or plain when c is nil.
func newTestDataDir(t *testing.T, c vault.Codec) string {
	t.Helper()
	ix, err := simorg.BuildIndex(t.TempDir())
	if err != nil {
		t.Fatalf("simorg.BuildIndex: %v", err)
	}
	eps, err := simorg.BuildEpisodes(ix)
	if err != nil {
		t.Fatalf("simorg.BuildEpisodes: %v", err)
	}
	dir := t.TempDir()
	st := engine.NewStore(engine.Dir(dir), c)
	if err := st.SaveIndex(ix); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	if err := st.SaveEpisodes(eps); err != nil {
		t.Fatalf("SaveEpisodes: %v", err)
	}
	return dir
}

// testKeyCipher returns the raw-key codec over testKey.
func testKeyCipher(t *testing.T) vault.Codec {
	t.Helper()
	c, err := vault.NewKeyCipher(testKey)
	if err != nil {
		t.Fatalf("vault.NewKeyCipher: %v", err)
	}
	return c
}

// TestOpen verifies plain and sealed directories open with the right key, that
// every failure an app can fix names the key instead of crashing, and that a
// directory with no index yet opens unbuilt.
func TestOpen(t *testing.T) {
	t.Parallel()
	plain := newTestDataDir(t, nil)
	keyed := newTestDataDir(t, testKeyCipher(t))
	passed := newTestDataDir(t, vault.NewPassphraseCipher([]byte("correct horse")))
	otherKey := base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210"))
	tests := []struct {
		Want        error
		Dir         string
		Key         string
		WantMessage string
	}{{ // Test 0: Plain directory, no key.
		Dir: plain,
	}, { // Test 1: Sealed directory, right key.
		Dir: keyed, Key: testKeyB64,
	}, { // Test 2: Sealed directory, right key with surrounding whitespace.
		Dir: keyed, Key: " " + testKeyB64 + "\n",
	}, { // Test 3: Sealed directory, no key.
		Dir: keyed, Want: vault.ErrEncrypted, WantMessage: "index key",
	}, { // Test 4: Sealed directory, wrong key.
		Dir: keyed, Key: otherKey, Want: vault.ErrCorrupt, WantMessage: "index key does not open",
	}, { // Test 5: Key that is not base64.
		Dir: keyed, Key: "not base64!", WantMessage: "must be base64",
	}, { // Test 6: Key of the wrong length.
		Dir: keyed, Key: base64.StdEncoding.EncodeToString([]byte("short")), WantMessage: "index key",
	}, { // Test 7: Passphrase-sealed directory, no key.
		Dir: passed, Want: vault.ErrEncrypted, WantMessage: "sealed with a passphrase",
	}, { // Test 8: Empty directory argument.
		Dir: "  ", WantMessage: "data directory is empty",
	}, { // Test 9: Directory with no index opens unbuilt.
		Dir: t.TempDir(),
	}, { // Test 10: Directory that does not exist yet opens unbuilt.
		Dir: filepath.Join(t.TempDir(), "Application Support", "data"),
	}, { // Test 11: An index that is not a file still fails.
		Dir: newIndexDirTrap(t), WantMessage: "open",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h, err := Open(test.Dir, test.Key)
			if test.WantMessage == "" {
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				if h == nil {
					t.Fatal("Open returned a nil handle and no error")
				}
				return
			}
			if err == nil {
				t.Fatalf("Open succeeded, want an error containing %q", test.WantMessage)
			}
			if h != nil {
				t.Error("Open returned a handle alongside an error")
			}
			if test.Want != nil && !errors.Is(err, test.Want) {
				t.Errorf("Open error = %v, want %v", err, test.Want)
			}
			if !strings.Contains(err.Error(), test.WantMessage) {
				t.Errorf("Open error %q does not contain %q", err, test.WantMessage)
			}
		})
	}
}

// TestHandleAskMatchesEngine verifies the core answer is the same JSON the
// engine's keyword answer encodes to, so an app and the command line agree.
func TestHandleAskMatchesEngine(t *testing.T) {
	t.Parallel()
	dir := newTestDataDir(t, testKeyCipher(t))
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	st := engine.NewStore(engine.Dir(dir), testKeyCipher(t))
	ix, err := st.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	ans, err := engine.New(ix, policy.Default()).Ask(context.Background(), "billing retries", 5,
		engine.ResolverConfig{})
	if err != nil {
		t.Fatalf("engine Ask: %v", err)
	}
	want, err := json.Marshal(ans.View("billing retries"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got, err := h.Ask("  billing retries ", 0)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if diff := cmp.Diff(string(want), got); diff != "" {
		t.Errorf("ask mismatch (-want +got):\n%s", diff)
	}
	if !strings.Contains(got, `"angela@example.com"`) {
		t.Errorf("ask answer does not name the billing owner: %s", got)
	}
}

// TestHandleCalls verifies each call's success and failure shapes.
func TestHandleCalls(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h.ClaimSelf("angela@example.com", time.Now().Unix()); err != nil {
		t.Fatalf("ClaimSelf: %v", err)
	}
	untied, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open untied: %v", err)
	}
	tests := []struct {
		Call         func() (string, error)
		WantContains string
		WantErr      string
	}{{ // Test 0: Empty question.
		Call: func() (string, error) { return h.Ask(" ", 5) }, WantErr: "needs a question",
	}, { // Test 1: Search by name.
		Call: func() (string, error) { return h.Search("angela", 3) }, WantContains: `"angela@example.com"`,
	}, { // Test 2: Empty search.
		Call: func() (string, error) { return h.Search("", 3) }, WantErr: "needs a query",
	}, { // Test 3: Known person.
		Call: func() (string, error) { return h.Person("angela@example.com") }, WantContains: `"Angela Malone"`,
	}, { // Test 4: Unknown person.
		Call: func() (string, error) { return h.Person("nobody@nowhere.example") }, WantErr: "unknown person",
	}, { // Test 5: Recall for your own record.
		Call:         func() (string, error) { return h.Recall("billing retries", 5) },
		WantContains: `"episodes":[{`,
	}, { // Test 6: Recall with no record tied.
		Call: func() (string, error) { return untied.Recall("billing", 5) }, WantErr: "no record is tied to you",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := test.Call()
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if !strings.Contains(got, test.WantContains) {
				t.Errorf("result %s does not contain %s", got, test.WantContains)
			}
		})
	}
}

// TestRecallFollowsYourOwnRecord verifies Recall answers for whichever record My record ties to
// the user, not for a fixed person.
func TestRecallFollowsYourOwnRecord(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	l, err := h.built()
	if err != nil {
		t.Fatalf("built: %v", err)
	}
	var pick model.ID
	for _, id := range slices.Sorted(maps.Keys(l.eng.Index().Graph.People)) {
		if id != "angela@example.com" && !id.IsTeam() {
			pick = id
			break
		}
	}
	if pick == "" {
		t.Fatal("the sample holds nobody but angela")
	}
	if _, err := h.ClaimSelf(string(pick), time.Now().Unix()); err != nil {
		t.Fatalf("ClaimSelf: %v", err)
	}
	raw, err := h.Recall("", 5)
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	var got struct {
		// Person is whose conversations recall read.
		Person string `json:"person"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
	if diff := cmp.Diff(string(pick), got.Person); diff != "" {
		t.Errorf("person mismatch (-want +got):\n%s", diff)
	}
}

// TestHandleDeparture verifies Departure answers what risk PERSON prints, with everyone else on
// record for each subject the person leads, by name and with no score, and refuses what the
// command line refuses.
func TestHandleDeparture(t *testing.T) {
	t.Parallel()
	h, err := Open(newRiskDataDir(t), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rosa := departureView{
		DepartureImpact: resolve.DepartureImpact{
			Person: "rosa@example.com", Name: "Rosa Lead",
			Sole: []string{"zebra-ledger", "alpha-queue"},
			Top:  []string{"vault-rotation", "audit-trail"},
		},
		AlsoOnRecord: []resolve.SubjectCover{{
			Subject: "vault-rotation", RestsOn: "Rosa Lead", RestsOnID: "rosa@example.com",
			AlsoOnRecord: []resolve.CoverPerson{
				{ID: "abe@example.com", Name: "abe Other"}, {ID: "mia@example.com", Name: "Mia Other"},
			},
		}, {
			Subject: "audit-trail", RestsOn: "Rosa Lead", RestsOnID: "rosa@example.com",
			AlsoOnRecord: []resolve.CoverPerson{
				{ID: "lena@example.com", Name: "Lena Gone", Deactivated: true},
				{ID: "mia@example.com", Name: "Mia Other"},
			},
		}},
	}
	tests := []struct {
		WantResult departureView
		WantErr    string
		In         string
	}{{ // Test 0: By id, both lists with the others named under each subject led.
		In: "rosa@example.com", WantResult: rosa,
	}, { // Test 1: By full name, the same answer.
		In: "  Rosa Lead ", WantResult: rosa,
	}, { // Test 2: A team of record is refused.
		In: "codeowners:acme/vault-squad", WantErr: "@acme/vault-squad is a team of record, not a person",
	}, { // Test 3: A query matching several people is refused, naming each.
		In: "other", WantErr: `"other" matches 2 people, name one by email or id: abe Other (abe@example.com), ` +
			"Mia Other (mia@example.com)",
	}, { // Test 4: Nobody matches.
		In: "nobody@nowhere.example", WantErr: "unknown person",
	}, { // Test 5: No person.
		In: " ", WantErr: "needs a person",
	}, { // Test 6: Someone who leads nothing gets empty lists, and every subject they hold under also.
		In: "mia@example.com", WantResult: departureView{
			DepartureImpact: resolve.DepartureImpact{Person: "mia@example.com", Name: "Mia Other"},
			Also: []resolve.HeldSubject{{
				Subject: "audit-trail",
				AlsoOnRecord: []resolve.CoverPerson{
					{ID: "lena@example.com", Name: "Lena Gone", Deactivated: true},
					{ID: "rosa@example.com", Name: "Rosa Lead"},
				},
			}, {
				Subject: "vault-rotation",
				AlsoOnRecord: []resolve.CoverPerson{
					{ID: "abe@example.com", Name: "abe Other"}, {ID: "rosa@example.com", Name: "Rosa Lead"},
				},
			}},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.Departure(test.In)
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Departure: %v", err)
			}
			if strings.Contains(raw, "%") {
				t.Errorf("answer holds a percent: %s", raw)
			}
			if !strings.Contains(raw, `"also":[`) {
				t.Errorf("answer has no also list: %s", raw)
			}
			// Unknown fields fail the decode, so a share, weight, or level beside a name does too.
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			var got departureView
			if err := dec.Decode(&got); err != nil {
				t.Fatalf("decode %s: %v", raw, err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHandleStatus verifies age comes from the host clock and the counts and
// seal flag reflect what was opened.
func TestHandleStatus(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, testKeyCipher(t)), testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	built := h.current().eng.Index().BuiltAt()
	raw, err := h.Status(built.Unix() + 3600)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var got statusView
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if got.AgeSeconds < 3599 || got.AgeSeconds > 3600 {
		t.Errorf("age_seconds = %d, want 3600 from the supplied clock", got.AgeSeconds)
	}
	if !got.Sealed {
		t.Error("status reports a keyed index as not sealed")
	}
	if got.People == 0 || got.Conversations == 0 || got.BuiltAt == "" {
		t.Errorf("status missing counts or build time: %s", raw)
	}
}

// TestUnopenedHandle verifies a handle not made by Open fails every call with
// an error instead of a crash, since gomobile lets Swift construct one.
func TestUnopenedHandle(t *testing.T) {
	t.Parallel()
	var nilHandle *Handle
	for _, h := range []*Handle{{}, nilHandle} {
		calls := []func() (string, error){
			func() (string, error) { return h.Ask("billing", 5) },
			func() (string, error) { return h.Search("billing", 5) },
			func() (string, error) { return h.Person("angela@example.com") },
			func() (string, error) { return h.Recall("billing", 5) },
			func() (string, error) { return h.Departure("angela@example.com") },
			func() (string, error) { return h.Status(0) },
			func() (string, error) { return h.ChangesSince(0) },
			func() (string, error) { return h.Index("org-csv", "--file=people.csv", 0, false) },
			func() (string, error) { return h.Refresh("", 0, false, false) },
			func() (string, error) { return h.Subjects() },
			func() (string, error) { return h.Subject("billing") },
			func() (string, error) { return h.Channels() },
			func() (string, error) { return h.Channel("payments") },
			func() (string, error) { return h.Teams() },
			func() (string, error) { return h.Team("payments") },
			func() (string, error) { return h.Coverage(`["billing"]`) },
			func() (string, error) { return h.AreaChoices() },
		}
		for i, call := range calls {
			if _, err := call(); !errors.Is(err, errNotOpen) {
				t.Errorf("call %d on an unopened handle = %v, want %v", i, err, errNotOpen)
			}
		}
	}
}

// TestClampLimit verifies limits map onto the accepted range.
func TestClampLimit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   int
		Want int
	}{
		{In: -1, Want: defaultLimit},   // Test 0: Negative.
		{In: 0, Want: defaultLimit},    // Test 1: Zero.
		{In: 7, Want: 7},               // Test 2: In range.
		{In: maxLimit, Want: maxLimit}, // Test 3: At the cap.
		{In: 1 << 20, Want: maxLimit},  // Test 4: Beyond the cap.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, clampLimit(test.In)); diff != "" {
				t.Errorf("clampLimit mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// mapSecrets is a Secrets backed by a map, standing in for the host Keychain.
type mapSecrets map[string]string

// Get returns the value stored under name.
func (m mapSecrets) Get(name string) string { return m[name] }

// Set stores value under name.
func (m mapSecrets) Set(name, value string) error {
	m[name] = value
	return nil
}

// TestHandleSecrets verifies the handle reads credentials only from the
// Secrets the host set, and reads every name as empty without one.
func TestHandleSecrets(t *testing.T) {
	t.Parallel()
	var nilHandle *Handle
	tests := []struct {
		Handle    *Handle
		Secrets   Secrets
		Name      string
		WantValue string
	}{{ // Test 0: Name the host stored.
		Handle: &Handle{}, Secrets: mapSecrets{engine.JiraTokenEnv: "tok-1"},
		Name: engine.JiraTokenEnv, WantValue: "tok-1",
	}, { // Test 1: Name the host does not hold.
		Handle: &Handle{}, Secrets: mapSecrets{engine.JiraTokenEnv: "tok-1"}, Name: "WHOTOASK_SLACK_TOKEN",
	}, { // Test 2: No Secrets set.
		Handle: &Handle{}, Name: engine.JiraTokenEnv,
	}, { // Test 3: Secrets cleared with nil.
		Handle: &Handle{secrets: mapSecrets{engine.JiraTokenEnv: "tok-1"}}, Name: engine.JiraTokenEnv,
	}, { // Test 4: Nil handle.
		Handle: nilHandle, Secrets: mapSecrets{engine.JiraTokenEnv: "tok-1"}, Name: engine.JiraTokenEnv,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			test.Handle.SetSecrets(test.Secrets)
			if diff := cmp.Diff(test.WantValue, test.Handle.secret(test.Name)); diff != "" {
				t.Errorf("secret mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// foldRosters indexes each org chart roster into dir under c in turn, the
// indexer clock one hour later each time from start.
func foldRosters(t *testing.T, dir string, c vault.Codec, start time.Time, rosters ...string) {
	t.Helper()
	for i, roster := range rosters {
		csv := filepath.Join(t.TempDir(), "people.csv")
		if err := os.WriteFile(csv, []byte("name,email,title,team,topics\n"+roster), 0o600); err != nil {
			t.Fatalf("write csv: %v", err)
		}
		at := start.Add(time.Duration(i) * time.Hour)
		x := &engine.Indexer{
			Dir: engine.Dir(dir), Codec: func() (vault.Codec, error) { return c, nil },
			Now: func() time.Time { return at },
		}
		req := engine.IndexRequest{Source: "org-csv", IndexArgs: engine.IndexArgs{File: csv}}
		if err := x.Index(context.Background(), req); err != nil {
			t.Fatalf("index roster %d: %v", i, err)
		}
	}
}

// TestHandleChangesSince verifies the change log entries after the host's
// last look merge into one answer, and zero means the whole log.
func TestHandleChangesSince(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	base := "Jane Doe,jane@x.com,Engineer,Billing,retries\n"
	dir := t.TempDir()
	foldRosters(t, dir, testKeyCipher(t), start,
		base,
		base+"Ann Lee,ann@x.com,Engineer,Payments,ledger\n",
		base+"Ann Lee,ann@x.com,Engineer,Billing,ledger\n",
		base+"Ann Lee,ann@x.com,Engineer,Billing,ledger\n")
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	tests := []struct {
		Since      int64
		WantResult changesView
	}{{ // Test 0: Everything the log holds.
		WantResult: changesView{
			AsOf: "2026-11-01T14:00:00Z", Entries: 2,
			Changes: index.Changes{PeopleJoined: []string{"Ann Lee"}, TeamsRemoved: []string{"Payments"}},
		},
	}, { // Test 1: After the first logged fold.
		Since: start.Add(time.Hour).Unix(),
		WantResult: changesView{
			AsOf: "2026-11-01T14:00:00Z", Entries: 1,
			Changes: index.Changes{TeamsRemoved: []string{"Payments"}},
		},
	}, { // Test 2: After the newest fold.
		Since: start.Add(3 * time.Hour).Unix(),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.ChangesSince(test.Since)
			if err != nil {
				t.Fatalf("ChangesSince: %v", err)
			}
			var got changesView
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("unmarshal %s: %v", raw, err)
			}
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("changes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// newIndexDirTrap returns a data directory whose index path is a directory, so
// loading it fails with something other than a missing file.
func newIndexDirTrap(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(engine.Dir(dir).Index(), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestUnbuiltHandle verifies a handle on a directory with no index says so on
// every question, reports empty status, and reads an empty change log.
func TestUnbuiltHandle(t *testing.T) {
	t.Parallel()
	h, err := Open(t.TempDir(), testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for i, call := range []func() (string, error){
		func() (string, error) { return h.Ask("billing", 5) },
		func() (string, error) { return h.Search("billing", 5) },
		func() (string, error) { return h.Person("angela@example.com") },
		func() (string, error) { return h.Recall("billing", 5) },
		func() (string, error) { return h.Departure("angela@example.com") },
		func() (string, error) { return h.Subjects() },
		func() (string, error) { return h.Subject("billing") },
		func() (string, error) { return h.Channels() },
		func() (string, error) { return h.Channel("payments") },
		func() (string, error) { return h.Teams() },
		func() (string, error) { return h.Team("payments") },
		func() (string, error) { return h.Coverage(`["billing"]`) },
		func() (string, error) { return h.AreaChoices() },
	} {
		if _, err := call(); !errors.Is(err, errNoIndex) {
			t.Errorf("call %d = %v, want %v", i, err, errNoIndex)
		}
	}
	raw, err := h.Status(0)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if diff := cmp.Diff(`{"people":0,"channels":0,"teams":0,"subjects":0,"words":0,"sources":{},`+
		`"embeddings":false,"conversations":0,"sealed":true,"age_seconds":0,"scopes":[],"sample":false,`+
		`"hosts":[],"excluded":0,"policy":{"mode":"strict","locked":false}}`, raw); diff != "" {
		t.Errorf("status mismatch (-want +got):\n%s", diff)
	}
	if raw, err := h.ChangesSince(0); err != nil || raw != `{"entries":0,"changes":{}}` {
		t.Errorf("ChangesSince = %s, %v; want an empty answer", raw, err)
	}
}

// newGitRepo makes a small repository with two authors and returns its path.
// The path holds a space, as an app's Application Support path does.
func newGitRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "my repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		cmd.Env = append(cmd.Env, env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(nil, "init", "-q", "-b", "main")
	for i, who := range []string{"Ann Lee <ann@x.com>", "Bob Ray <bob@x.com>", "Ann Lee <ann@x.com>"} {
		name, email, _ := strings.Cut(strings.TrimSuffix(who, ">"), " <")
		file := filepath.Join(repo, "billing", fmt.Sprintf("retry%d.go", i))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("package billing\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		date := fmt.Sprintf("2026-10-%02dT12:00:00Z", 10+i)
		env := []string{
			"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_AUTHOR_DATE=" + date,
			"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email, "GIT_COMMITTER_DATE=" + date,
		}
		run(env, "add", ".")
		run(env, "commit", "-q", "-m", "Add billing retry")
	}
	return repo
}

// TestHandleIndexAndRefresh verifies the first index of a fresh sealed
// directory builds the same index the engine does for the command line,
// records the run the way the command line records it, answers at once, and
// that Refresh replays it.
func TestHandleIndexAndRefresh(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	flags := "--repo-path\n" + repo + "\n\n--git-since-days=10000\n--allow-shrink\n"
	dir := filepath.Join(t.TempDir(), "Application Support", "data")
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.Index("git", flags, now.Unix(), false)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	var iv indexView
	if err := json.Unmarshal([]byte(raw), &iv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if iv.Source != "git" || iv.Scope != "repo:"+repo {
		t.Errorf("index view = %+v, want git under repo:%s", iv, repo)
	}
	if iv.Repos != 1 || iv.People == 0 {
		t.Errorf("index view read %d repositories and holds %d people, want 1 and some", iv.Repos, iv.People)
	}
	if !engine.NeedsKey(engine.Dir(dir).Index()) {
		t.Error("the first index of a keyed handle was not sealed under the key")
	}
	// The command line runs the same request through an engine indexer.
	ref := t.TempDir()
	refStore := engine.NewStore(engine.Dir(ref), nil)
	var refScope string
	x := &engine.Indexer{
		Dir: engine.Dir(ref), Codec: func() (vault.Codec, error) { return testKeyCipher(t), nil },
		Policy: policy.Default(), Log: &strings.Builder{}, Now: func() time.Time { return now },
		Record: func(source, scope string) error {
			refScope = scope
			return refStore.RecordInvocation(source, scope, nil, now)
		},
		Outcome: func(o engine.Outcome) {
			if err := refStore.RecordFound("git", refScope, o); err != nil {
				t.Errorf("RecordFound: %v", err)
			}
		},
	}
	req := engine.IndexRequest{Source: "git", IndexArgs: engine.IndexArgs{RepoPaths: []string{repo}, GitSinceDays: 10000}}
	if err := x.Index(context.Background(), req); err != nil {
		t.Fatalf("engine Index: %v", err)
	}
	refHandle, err := Open(ref, testKeyB64)
	if err != nil {
		t.Fatalf("Open reference: %v", err)
	}
	want, err := refHandle.Status(now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.Status(now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("status mismatch against the engine (-want +got):\n%s", diff)
	}
	if !strings.Contains(got, `"people":2`) {
		t.Errorf("status %s, want two people", got)
	}
	if !strings.Contains(got, `"found":{"repos":1,"people":2,"channels":0,"read":0}`) {
		t.Errorf("status %s, want the git scope to have read 1 repository and found 2 people", got)
	}
	inv, err := h.store.LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	found := &engine.Outcome{Repos: 1, People: 2}
	wantInv := engine.Invocations{"git": {"repo:" + repo: {
		Flags: []string{"--git-since-days=10000", "--repo-path", repo}, RanAt: now, AttemptedAt: now, Found: found,
	}}}
	if diff := cmp.Diff(wantInv, inv); diff != "" {
		t.Errorf("recorded run mismatch (-want +got):\n%s", diff)
	}
	if _, err := h.Search("ann", 3); err != nil {
		t.Errorf("Search after Index: %v", err)
	}
	later := now.Add(time.Hour)
	raw, err = h.Refresh("", later.Unix(), false, false)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	var rv refreshView
	if err := json.Unmarshal([]byte(raw), &rv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	// The refresh reads no new commits, yet the source still holds both people.
	wantResults := []refreshResult{{
		Source: "git", Scope: "repo:" + repo, RanAt: later.Format(time.RFC3339), OK: true, Found: found,
	}}
	if diff := cmp.Diff(wantResults, rv.Results); diff != "" || !rv.OK {
		t.Errorf("refresh ok %v, results mismatch (-want +got):\n%s", rv.OK, diff)
	}
	if !strings.Contains(rv.Log, "refreshing git (repo:"+repo+")...") {
		t.Errorf("refresh log does not name the scope:\n%s", rv.Log)
	}
	st, err := h.Status(later.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, `"built_at":"`+later.Format(time.RFC3339)+`"`) {
		t.Errorf("status after refresh %s, want built_at %s from the reloaded index", st, later.Format(time.RFC3339))
	}
	if !strings.Contains(st, `"found":{"repos":1,"people":2,"channels":0,"read":0}`) {
		t.Errorf("status after refresh %s, want the git scope to keep 1 repository and 2 people", st)
	}
}

// TestHandleIndexRecordsAbsolutePath verifies Index reads a relative path
// against the working directory and records it as an absolute one, so Refresh
// replays the run after the working directory has changed. It changes
// directory, so it does not run in parallel.
func TestHandleIndexRecordsAbsolutePath(t *testing.T) {
	people, err := os.ReadFile("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	dir, work := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "people.csv"), people, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Chdir(work)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(wd, "people.csv")
	scope := "file:" + abs
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	raw, err := h.Index("org-csv", "--file=people.csv\n", now.Unix(), false)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	var iv indexView
	if err := json.Unmarshal([]byte(raw), &iv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if iv.Scope != scope {
		t.Errorf("index scope = %q, want %q", iv.Scope, scope)
	}
	inv, err := h.store.LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	found := &engine.Outcome{People: 7}
	wantInv := engine.Invocations{"org-csv": {scope: {
		Flags: []string{"--file=" + abs}, RanAt: now, AttemptedAt: now, Found: found,
	}}}
	if diff := cmp.Diff(wantInv, inv); diff != "" {
		t.Errorf("recorded run mismatch (-want +got):\n%s", diff)
	}
	t.Chdir(t.TempDir())
	later := now.Add(time.Hour)
	raw, err = h.Refresh("", later.Unix(), false, false)
	if err != nil {
		t.Fatalf("Refresh from another directory: %v", err)
	}
	var rv refreshView
	if err := json.Unmarshal([]byte(raw), &rv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	wantResults := []refreshResult{{
		Source: "org-csv", Scope: scope, RanAt: later.Format(time.RFC3339), OK: true, Found: found,
	}}
	if diff := cmp.Diff(wantResults, rv.Results); diff != "" || !rv.OK {
		t.Errorf("refresh ok %v, results mismatch (-want +got):\n%s", rv.OK, diff)
	}
}

// TestRefreshKeepsRecordedRelativePath verifies a git run recorded with a
// relative path replays with that path, so the refresh resumes from the
// position saved under it and starts no second position under the absolute
// form. It changes directory, so it does not run in parallel.
func TestRefreshKeepsRecordedRelativePath(t *testing.T) {
	repo := newGitRepo(t)
	rel := filepath.Base(repo)
	t.Chdir(filepath.Dir(repo))
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	store := engine.NewStore(engine.Dir(dir), testKeyCipher(t))
	flags := []string{"--git-since-days=10000", "--repo-path", rel}
	x := &engine.Indexer{
		Dir: engine.Dir(dir), Codec: func() (vault.Codec, error) { return testKeyCipher(t), nil },
		Policy: policy.Default(), Log: &strings.Builder{}, Now: func() time.Time { return now },
		Record: func(source, scope string) error {
			return store.RecordInvocation(source, scope, flags, now)
		},
	}
	req := engine.IndexRequest{
		Source:    "git",
		IndexArgs: engine.IndexArgs{RepoPaths: []string{rel}, GitSinceDays: 10000},
	}
	if err := x.Index(context.Background(), req); err != nil {
		t.Fatalf("engine Index: %v", err)
	}
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	later := now.Add(time.Hour)
	raw, err := h.Refresh("", later.Unix(), false, false)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	var rv refreshView
	if err := json.Unmarshal([]byte(raw), &rv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if !rv.OK || len(rv.Results) != 1 || rv.Results[0].Scope != "repo:"+rel {
		t.Fatalf("refresh = %+v, want one good run under repo:%s", rv, rel)
	}
	st, err := h.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if wm, ok := st.Get("git", "repo:"+rel); !ok || wm.Mark == "" || !wm.RanAt.Equal(later) {
		t.Errorf("recorded position = %+v, found %t, want one the refresh wrote", wm, ok)
	}
	if wm, ok := st.Get("git", "repo:"+filepath.Join(wd, rel)); ok {
		t.Errorf("the refresh started a second position under the absolute path: %+v", wm)
	}
}

// TestStatusScopes verifies Status says when each recorded scope last worked and
// how its last try went, in source then scope order, and leaves out a time it
// does not know.
func TestStatusScopes(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h.Index("git", "--repo-path\n"+repo+"\n--git-since-days=10000\n", now.Unix(), false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	failedAt := now.Add(time.Hour)
	if _, err := h.Refresh("", failedAt.Unix(), false, false); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	store := h.store
	inv, err := store.LoadInvocations()
	if err != nil {
		t.Fatal(err)
	}
	inv["slack"] = map[string]engine.Run{"": {}, "public": {Flags: []string{"--episodes=true"}}}
	if err := store.SaveInvocations(inv); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Status(failedAt.Add(time.Hour).Unix())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var got statusView
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	failure := inv["git"]["repo:"+repo].Error
	if failure == "" {
		t.Error("the failed refresh recorded no error")
	}
	want := []scopeView{{
		Source: "git", Scope: "repo:" + repo, RanAt: now.Format(time.RFC3339), AgeSeconds: 7200,
		AttemptedAt: failedAt.Format(time.RFC3339), Error: failure, Found: &engine.Outcome{Repos: 1, People: 2},
	}, {Source: "slack"}, {Source: "slack", Scope: "public", Conversations: true}}
	if diff := cmp.Diff(want, got.Scopes); diff != "" {
		t.Errorf("scopes mismatch (-want +got):\n%s", diff)
	}
	if strings.Contains(raw[strings.Index(raw, `"source":"slack"`):], "ran_at") {
		t.Errorf("a scope with no known time carries ran_at: %s", raw)
	}
	early, err := h.Status(now.Add(-time.Hour).Unix())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !strings.Contains(early, `"scope":"repo:`+repo+`","ran_at":"`+now.Format(time.RFC3339)+`","age_seconds":0`) {
		t.Errorf("a clock set back gave a negative age: %s", early)
	}
}

// TestStatusAgeCountsFromLastRead verifies the age comes from the last read that
// worked, not from a later write that read nothing or a later try that failed.
func TestStatusAgeCountsFromLastRead(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	read := time.Date(2026, 12, 21, 18, 2, 0, 0, time.UTC)
	if _, err := h.Index("git", "--repo-path\n"+repo+"\n--git-since-days=10000\n", read.Unix(), false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	failed := read.Add(2 * time.Hour)
	if _, err := h.Refresh("", failed.Unix(), false, false); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	// Written again with nothing read, as removing a person does.
	if err := h.store.SaveIndex(h.current().eng.Index()); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Status(failed.Unix())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var got statusView
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if want := read.Format(time.RFC3339); got.ReadAt != want || got.AgeSeconds != 7200 {
		t.Errorf("read_at %s age %d, want %s and 7200", got.ReadAt, got.AgeSeconds, want)
	}
}

// TestStatusNoIndexScopes verifies a directory with no index still answers with an
// empty scope list, and a damaged refresh config is an error rather than no scopes.
func TestStatusNoIndexScopes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.Status(0)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !strings.Contains(raw, `"scopes":[]`) {
		t.Errorf("status %s, want an empty scope list", raw)
	}
	if err := os.WriteFile(engine.Dir(dir).Refresh(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Status(0); err == nil {
		t.Error("Status over a damaged refresh config returned nil")
	}
}

// TestRefreshNothingRecorded verifies a refresh with nothing recorded says so in
// words a host can show as they are.
func TestRefreshNothingRecorded(t *testing.T) {
	t.Parallel()
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = h.Refresh("", 100, false, false)
	if !errors.Is(err, engine.ErrNothingRecorded) || err.Error() != engine.ErrNothingRecorded.Error() {
		t.Errorf("Refresh = %v, want only %v", err, engine.ErrNothingRecorded)
	}
}

// TestImportSample verifies the sample company loads sealed under the handle's key,
// reads as sample data, blocks real sources until a wipe, and never replaces real data.
func TestImportSample(t *testing.T) {
	t.Parallel()
	bundled := t.TempDir()
	copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
	if err := os.Chmod(bundled, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(bundled, 0o700) })
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "data")
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.ImportSample(bundled, now.Unix())
	if err != nil {
		t.Fatalf("ImportSample: %v", err)
	}
	var got sampleView
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	want := sampleView{People: 12, Channels: 4, Sources: 8, LoadedAt: now.Format(time.RFC3339)}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("import mismatch (-want +got):\n%s", diff)
	}
	ans, err := h.Ask("terraform", 3)
	if err != nil || !strings.Contains(ans, "Carol Lee") {
		t.Errorf("Ask after import = %s, %v; want Carol Lee", ans, err)
	}
	for _, path := range []string{engine.Dir(dir).Index(), engine.Dir(dir).Episodes(), engine.Dir(dir).Changes()} {
		stored, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(stored), "Carol") {
			t.Errorf("%s holds a name in plain text under a key", path)
		}
	}
	if _, err := os.Stat(engine.Dir(dir).Sources()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("import wrote a sources sidecar: %v", err)
	}

	later := now.Add(3 * time.Minute)
	raw, err = h.Status(later.Unix())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var st statusView
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if !st.Sample || st.LoadedAt != now.Format(time.RFC3339) || st.AgeSeconds != 180 {
		t.Errorf("status sample %v, loaded %q, age %d; want true, %s, 180", st.Sample, st.LoadedAt, st.AgeSeconds, now)
	}
	if len(st.Scopes) != 8 || st.Scopes[0] != (scopeView{
		Source: "codeowners", Scope: "sample", RanAt: now.Format(time.RFC3339), AgeSeconds: 180,
	}) {
		t.Errorf("status scopes = %+v, want eight sample scopes", st.Scopes)
	}

	if _, err := h.Index("org-csv", "--file=x.csv", later.Unix(), false); !errors.Is(err, engine.ErrSample) {
		t.Errorf("Index over sample = %v, want ErrSample", err)
	}
	if _, err := h.Refresh("", later.Unix(), false, false); !errors.Is(err, engine.ErrSample) {
		t.Errorf("Refresh over sample = %v, want ErrSample", err)
	}

	before, err := h.ChangesSince(0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(before, `"entries":1`) {
		t.Errorf("changes after import = %s, want one entry", before)
	}
	if _, err := h.ImportSample(bundled, later.Unix()); err != nil {
		t.Fatalf("second ImportSample: %v", err)
	}
	if after, err := h.ChangesSince(0); err != nil || after != before {
		t.Errorf("a second import logged changes: %s, %v; want %s", after, err, before)
	}

	wiped, err := Wipe(dir)
	if err != nil {
		t.Fatalf("Wipe: %v", err)
	}
	if !strings.Contains(wiped, "sample.json") {
		t.Errorf("wipe %s does not name the marker", wiped)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("wipe left the directory: %v", err)
	}
}

// TestImportSampleReplacesChanges verifies a sample load replaces any change
// record already on disk with the one entry the sample adds, and a reload keeps
// the first load's time.
func TestImportSampleReplacesChanges(t *testing.T) {
	t.Parallel()
	bundled := t.TempDir()
	copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
	first := time.Date(2026, 11, 10, 10, 5, 0, 0, time.UTC)
	later := first.Add(9 * time.Hour)
	stale := engine.ChangeEntry{At: first.Add(time.Hour), Changes: index.Changes{
		PeopleJoined: []string{"@simcorp/legal-squad"},
	}}
	tests := []struct {
		WantAt time.Time
		Reload bool
	}{{ // Test 0: A record left in an empty directory gives way to the sample's entry.
		WantAt: later, Reload: false,
	}, { // Test 1: A record written after a first load gives way on reload, at the first load's time.
		WantAt: first, Reload: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			h, err := Open(dir, testKeyB64)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if test.Reload {
				if _, err := h.ImportSample(bundled, first.Unix()); err != nil {
					t.Fatalf("first ImportSample: %v", err)
				}
			}
			entries, err := h.store.LoadChanges()
			if err != nil {
				t.Fatal(err)
			}
			if err := h.store.SaveChanges(append(entries, stale)); err != nil {
				t.Fatal(err)
			}
			if _, err := h.ImportSample(bundled, later.Unix()); err != nil {
				t.Fatalf("ImportSample: %v", err)
			}
			got, err := h.store.LoadChanges()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("change log holds %d entries, want 1: %+v", len(got), got)
			}
			if diff := cmp.Diff(test.WantAt, got[0].At.UTC()); diff != "" {
				t.Errorf("entry time mismatch (-want +got):\n%s", diff)
			}
			joined := got[0].Changes.PeopleJoined
			if len(joined) != 12 || slices.Contains(joined, "@simcorp/legal-squad") {
				t.Errorf("people joined = %v, want the sample's 12 people and no stale handle", joined)
			}
		})
	}
}

// TestImportSampleRefused verifies a load over real data or from a missing sample
// fails and changes nothing, and a real index reads as no sample.
func TestImportSampleRefused(t *testing.T) {
	t.Parallel()
	bundled := t.TempDir()
	copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		Want     error
		WantText string
		Real     bool
		From     string
	}{{ // Test 0: Real data stays.
		Real: true, From: bundled, Want: engine.ErrRealIndex,
	}, { // Test 1: A sample that is not there leaves no marker behind.
		From: filepath.Join(bundled, "missing"), WantText: "core: load sample: ",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			h, err := Open(dir, "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if test.Real {
				if _, err := h.Index("git", "--repo-path\n"+newGitRepo(t)+"\n--git-since-days=10000\n", now.Unix(), false); err != nil {
					t.Fatalf("Index: %v", err)
				}
			}
			_, err = h.ImportSample(test.From, now.Unix())
			if test.Want != nil && !errors.Is(err, test.Want) {
				t.Errorf("ImportSample = %v, want %v", err, test.Want)
			}
			if err == nil || !strings.Contains(err.Error(), test.WantText) {
				t.Errorf("ImportSample = %v, want text %q", err, test.WantText)
			}
			if _, err := os.Stat(engine.Dir(dir).Sample()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused import left the marker: %v", err)
			}
			st, err := h.Status(now.Unix())
			if err != nil || strings.Contains(st, `"sample":true`) {
				t.Errorf("status %s, %v; want no sample", st, err)
			}
		})
	}
}

// TestImportSampleCutShort verifies an import that stops partway still reads as
// sample data, so it can never pass for a real index, and a second load finishes it.
func TestImportSampleCutShort(t *testing.T) {
	t.Parallel()
	bundled := t.TempDir()
	copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
	dir := filepath.Join(t.TempDir(), "data")
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := os.MkdirAll(engine.Dir(dir).Episodes(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ImportSample(bundled, 100); err == nil {
		t.Fatal("ImportSample with no way to save conversations returned nil")
	}
	st, err := h.Status(100)
	if err != nil || !strings.Contains(st, `"sample":true`) {
		t.Errorf("status %s, %v; want sample", st, err)
	}
	if err := os.Remove(engine.Dir(dir).Episodes()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ImportSample(bundled, 200); err != nil {
		t.Errorf("ImportSample after the fault cleared: %v", err)
	}
}

// TestHandleLostRepo verifies a recorded repository the app can no longer read
// fails its scope instead of passing as an empty refresh, and leaves the index
// it already had untouched.
func TestHandleLostRepo(t *testing.T) {
	t.Parallel()
	repo := newGitRepo(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	h, err := Open(dir, testKeyB64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h.Index("git", "--repo-path\n"+repo+"\n--git-since-days=10000\n", now.Unix(), false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	before, err := os.ReadFile(engine.Dir(dir).Index())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	raw, err := h.Refresh("", later.Unix(), false, false)
	if err != nil {
		t.Fatalf("Refresh = %v, want the failure reported per scope", err)
	}
	var rv refreshView
	if err := json.Unmarshal([]byte(raw), &rv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if rv.OK || len(rv.Results) != 1 || rv.Results[0].OK ||
		!strings.Contains(rv.Results[0].Error, "none of the repository paths could be read") {
		t.Errorf("refresh = %s, want the git scope failed as unreadable", raw)
	}
	_, err = h.Index("git", "--repo-path\n"+repo+"\n--git-since-days=10000\n", later.Unix(), false)
	if !errors.Is(err, connector.ErrNoReadableRepo) {
		t.Errorf("Index error = %v, want ErrNoReadableRepo", err)
	}
	after, err := os.ReadFile(engine.Dir(dir).Index())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a failed scope rewrote the index")
	}
	st, err := h.Status(later.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, `"people":2`) || !strings.Contains(st, `"built_at":"`+now.Format(time.RFC3339)+`"`) {
		t.Errorf("status after the failed refresh %s, want the original two-person index", st)
	}
}

// TestHandleIndexRefuses verifies flag lists the core cannot run are refused
// before anything is read or written.
func TestHandleIndexRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want    error
		Source  string
		Flags   string
		WantMsg string
	}{{ // Test 0: A policy flag, since the core is strict only.
		Source: "org-csv", Flags: "--file=x.csv\n--policy=open", Want: engine.ErrBadArgs, WantMsg: "strict policy",
	}, { // Test 1: A source reading standard input with no file.
		Source: "json", Want: engine.ErrBadArgs, WantMsg: "standard input",
	}, { // Test 2: A source reading standard input from a dash.
		Source: "json", Flags: "--file=-", Want: engine.ErrBadArgs, WantMsg: "standard input",
	}, { // Test 3: A flag the index does not take.
		Source: "org-csv", Flags: "--data-dir=/tmp", Want: engine.ErrBadArgs, WantMsg: "unknown flag",
	}, { // Test 4: A bare argument.
		Source: "org-csv", Flags: "people.csv", Want: engine.ErrBadArgs, WantMsg: "unexpected argument",
	}, { // Test 5: A space-separated list is one argument, not three.
		Source: "org-csv", Flags: "--file x.csv --merge", Want: engine.ErrBadArgs, WantMsg: "flags",
	}, { // Test 6: An unknown source.
		Source: "nosuch", Want: engine.ErrUnknownSource, WantMsg: "nosuch",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			h, err := Open(dir, "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			_, err = h.Index(test.Source, test.Flags, 0, false)
			if !errors.Is(err, test.Want) || !strings.Contains(fmt.Sprint(err), test.WantMsg) {
				t.Errorf("Index error = %v, want %v containing %q", err, test.Want, test.WantMsg)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("a refused index wrote %d files", len(entries))
			}
		})
	}
}

// authJira serves a fake Jira Server site that answers only the bearer token
// good, so a run can be made with a right and a wrong token.
func authJira(t *testing.T) string {
	t.Helper()
	fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{{
		Key: "KAFKA-1", Summary: "consumer group rebalance", Description: "session timeout",
		AssigneeEmail: "amaki@apache.invalid", ProjectKey: "KAFKA", ProjectName: "Kafka",
		Updated: "2026-06-20T09:30:00.000+0000",
	}}}
	inner := fake.Server()
	t.Cleanup(inner.Close)
	target, err := url.Parse(inner.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestHandleSecretsReachFetch verifies a token the host's Secrets holds is the
// one a source fetches with: the right token indexes Jira, a wrong one fails
// the index with the auth error, and a token gone stale between runs fails
// that scope of a refresh by name while the answer still comes back.
func TestHandleSecretsReachFetch(t *testing.T) {
	t.Parallel()
	jira := authJira(t)
	flags := "--jira-server\n--jira-url=" + jira + "\n--jira-project\nKAFKA"
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
	tests := []struct {
		Token        string
		RefreshToken string
		WantIndexErr error
		WantOK       bool
	}{{ // Test 0: The right token indexes and refreshes.
		Token: "good", RefreshToken: "good", WantOK: true,
	}, { // Test 1: A wrong token fails the index with the auth error.
		Token: "wrong", WantIndexErr: engine.ErrAuth,
	}, { // Test 2: A token that went bad fails the refresh scope, not the call.
		Token: "good", RefreshToken: "wrong",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h, err := Open(t.TempDir(), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: test.Token})
			_, err = h.Index("jira", flags, now, false)
			if !errors.Is(err, test.WantIndexErr) {
				t.Fatalf("Index error = %v, want %v", err, test.WantIndexErr)
			}
			if err != nil {
				return
			}
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: test.RefreshToken})
			raw, err := h.Refresh("jira", now+3600, false, false)
			if err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			var rv refreshView
			if err := json.Unmarshal([]byte(raw), &rv); err != nil {
				t.Fatalf("unmarshal %s: %v", raw, err)
			}
			if rv.OK != test.WantOK || len(rv.Results) != 1 || rv.Results[0].OK != test.WantOK {
				t.Fatalf("refresh = %s, want ok %v on one scope", raw, test.WantOK)
			}
			if !test.WantOK && !strings.Contains(rv.Results[0].Error, "401") &&
				!strings.Contains(rv.Results[0].Error, "token") {
				t.Errorf("refresh scope error %q does not name the auth failure", rv.Results[0].Error)
			}
			if !test.WantOK && !strings.Contains(rv.Log, "refresh jira (project:KAFKA) failed: ") {
				t.Errorf("refresh log does not name the failed scope:\n%s", rv.Log)
			}
		})
	}
}

// TestHandleRefreshErrors verifies Refresh fails as a call only when nothing
// could run.
func TestHandleRefreshErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want    error
		Sources string
		WantMsg string
	}{{ // Test 0: Nothing recorded.
		Want: engine.ErrNothingRecorded, WantMsg: "nothing to refresh",
	}, { // Test 1: A source name the registry does not know.
		Sources: "org-csv, nosuch", Want: engine.ErrUnknownSource, WantMsg: "nosuch",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h, err := Open(t.TempDir(), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			_, err = h.Refresh(test.Sources, 0, false, false)
			if !errors.Is(err, test.Want) || !strings.Contains(fmt.Sprint(err), test.WantMsg) {
				t.Errorf("Refresh error = %v, want %v containing %q", err, test.Want, test.WantMsg)
			}
		})
	}
}

// TestHandleAskDuringRefresh verifies questions asked while a refresh runs
// answer without a race, from the index as it was or as it became.
func TestHandleAskDuringRefresh(t *testing.T) {
	t.Parallel()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h.Index("org-csv", "--file="+people, 0, false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 5 {
			if _, err := h.Refresh("", int64(i+1)*3600, false, false); err != nil {
				t.Errorf("Refresh: %v", err)
				return
			}
		}
	}()
	for {
		select {
		case <-done:
			return
		default:
		}
		if _, err := h.Search("a", 3); err != nil {
			t.Fatalf("Search during refresh: %v", err)
		}
		if _, err := h.Status(0); err != nil {
			t.Fatalf("Status during refresh: %v", err)
		}
	}
}

// TestWipe verifies a wipe removes every file an index wrote and the data
// directory with them, needs no key, and refuses a symlink without removing
// anything.
func TestWipe(t *testing.T) {
	t.Parallel()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Symlink     bool
		Jira        bool
		WantMsg     string
		WantRemoved int
		WantHosts   bool
	}{{ // Test 0: Everything an index wrote goes, then the directory.
		WantRemoved: 5,
	}, { // Test 1: A symlink at a kept path stops the wipe.
		Symlink: true, WantMsg: "not a regular file",
	}, { // Test 2: A source that contacted a host leaves a host log, and the wipe takes it too.
		Jira: true, WantRemoved: 10, WantHosts: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			h, err := Open(dir, testKeyB64)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if _, err := h.Index("org-csv", "--file="+people, 0, false); err != nil {
				t.Fatalf("Index: %v", err)
			}
			if test.Jira {
				h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
				flags := "--jira-server\n--jira-url=" + authJira(t) + "\n--jira-project\nKAFKA\n--merge"
				if _, err := h.Index("jira", flags, 0, false); err != nil {
					t.Fatalf("Index jira: %v", err)
				}
			}
			if test.Symlink {
				if err := os.Symlink(people, engine.Dir(dir).Facts()); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadDir(dir)
			raw, err := Wipe(dir)
			if test.WantMsg != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantMsg) {
					t.Fatalf("Wipe error = %v, want one containing %q", err, test.WantMsg)
				}
				if after, _ := os.ReadDir(dir); len(after) != len(before) {
					t.Errorf("a refused wipe removed %d files", len(before)-len(after))
				}
				return
			}
			if err != nil {
				t.Fatalf("Wipe: %v", err)
			}
			var got wipeView
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("unmarshal %s: %v", raw, err)
			}
			if len(got.Removed) != test.WantRemoved || len(got.Removed) != len(before) {
				t.Errorf("removed %v, want %d files (the directory held %d)", got.Removed, test.WantRemoved, len(before))
			}
			removedHosts := slices.ContainsFunc(got.Removed, func(p string) bool {
				return filepath.Base(p) == "hosts.json"
			})
			if removedHosts != test.WantHosts {
				t.Errorf("removed %v, want hosts.json among them %t", got.Removed, test.WantHosts)
			}
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the data directory is still there: %v", err)
			}
		})
	}
	if _, err := Wipe(" "); err == nil {
		t.Error("Wipe of an empty path succeeded")
	}
}

// panicSecrets is a Secrets whose every read panics, standing in for a bug below a call.
type panicSecrets struct{}

// Get panics.
func (panicSecrets) Get(string) string { panic("secret read blew up") }

// Set panics.
func (panicSecrets) Set(string, string) error { panic("secret write blew up") }

// panicCodec is a Codec whose every use panics, standing in for a bug below a read or write.
type panicCodec struct{}

// Encode panics.
func (panicCodec) Encode([]byte) ([]byte, error) { panic("encode blew up") }

// Decode panics.
func (panicCodec) Decode([]byte) ([]byte, error) { panic("decode blew up") }

// TestPanicBecomesError verifies a panic under each exported call comes back as an error
// naming the call, with no answer, and never reaches the host.
func TestPanicBecomesError(t *testing.T) {
	t.Parallel()
	const now = int64(1_800_000_000)
	noEngine := func(t *testing.T) *Handle {
		t.Helper()
		return &Handle{store: engine.NewStore(engine.Dir(t.TempDir()), nil), loaded: &loaded{}}
	}
	badCodec := func(t *testing.T) *Handle {
		t.Helper()
		dir := engine.Dir(t.TempDir())
		if err := os.WriteFile(dir.Changes(), []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		return &Handle{store: engine.NewStore(dir, panicCodec{})}
	}
	tests := []struct {
		Handle  func(*testing.T) *Handle
		Call    func(*testing.T, *Handle) (string, error)
		WantMsg string
	}{{ // Test 0: Ask.
		Handle: noEngine, WantMsg: "ask: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Ask("terraform", 1) },
	}, { // Test 1: Search.
		Handle: noEngine, WantMsg: "search: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Search("terraform", 1) },
	}, { // Test 2: Person.
		Handle: noEngine, WantMsg: "person: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Person("a@example.com") },
	}, { // Test 3: Recall.
		Handle: noEngine, WantMsg: "recall: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Recall("x", 1) },
	}, { // Test 4: Status.
		Handle: noEngine, WantMsg: "status: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Status(now) },
	}, { // Test 5: ChangesSince.
		Handle: badCodec, WantMsg: "changes: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.ChangesSince(0) },
	}, { // Test 6: ImportSample.
		Handle: badCodec, WantMsg: "load sample: ",
		Call: func(t *testing.T, h *Handle) (string, error) {
			t.Helper()
			bundled := t.TempDir()
			copySample(t, engine.Dir(newTestDataDir(t, nil)), bundled)
			return h.ImportSample(bundled, now)
		},
	}, { // Test 7: People.
		Handle: noEngine, WantMsg: "people: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.People(0) },
	}, { // Test 8: Departure.
		Handle: noEngine, WantMsg: "departure: ",
		Call: func(_ *testing.T, h *Handle) (string, error) { return h.Departure("a@example.com") },
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			out, err := test.Call(t, test.Handle(t))
			if !errors.Is(err, errPanic) || !strings.Contains(err.Error(), test.WantMsg) {
				t.Errorf("error = %v, want %v naming %q", err, errPanic, test.WantMsg)
			}
			if out != "" {
				t.Errorf("answer = %q, want none", out)
			}
		})
	}
}

// TestPanicInWriteLeavesHandleUsable verifies a Secrets that panics during Index and
// Refresh fails those calls and holds no lock, so the next write on the handle runs.
func TestPanicInWriteLeavesHandleUsable(t *testing.T) {
	t.Parallel()
	flags := "--jira-server\n--jira-url=" + authJira(t) + "\n--jira-project\nKAFKA"
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	h.SetSecrets(panicSecrets{})
	if _, err := h.Index("jira", flags, now, false); !errors.Is(err, errPanic) || !strings.Contains(err.Error(), "secret read blew up") {
		t.Errorf("Index error = %v, want %v naming the panic", err, errPanic)
	}
	h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
	if _, err := h.Index("jira", flags, now, false); err != nil {
		t.Fatalf("Index after a panic: %v", err)
	}
	h.SetSecrets(panicSecrets{})
	if _, err := h.Refresh("jira", now+60, false, false); !errors.Is(err, errPanic) {
		t.Errorf("Refresh error = %v, want %v", err, errPanic)
	}
	h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
	raw, err := h.Refresh("jira", now+120, false, false)
	if err != nil || !strings.Contains(raw, `"ok":true`) {
		t.Errorf("Refresh after a panic = %s, %v; want ok", raw, err)
	}
	if _, err := h.Ask("rebalance", 1); err != nil {
		t.Errorf("Ask after a panic: %v", err)
	}
}

// TestEveryExportedCallRescues verifies each exported function in every non-test file of the
// package that can return an error opens with defer rescue, so a new call cannot leave a way for
// a panic to reach the host. Open and Wipe have no seam to panic under, so this is what covers
// them. Files are read in name order.
func TestEveryExportedCallRescues(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var decls []ast.Decl
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		decls = append(decls, file.Decls...)
	}
	var got []string
	for _, decl := range decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !fn.Name.IsExported() || fn.Type.Results == nil || !onHandle(fn) {
			continue
		}
		last := fn.Type.Results.List[len(fn.Type.Results.List)-1]
		if id, ok := last.Type.(*ast.Ident); !ok || id.Name != "error" {
			continue
		}
		got = append(got, fn.Name.Name)
		if !opensWithRescue(fn) {
			t.Errorf("%s does not open with defer rescue", fn.Name.Name)
		}
	}
	want := []string{"ClearIndex", "Open", "Ask", "Search", "People", "Person", "Departure", "Subjects", "Subject", "MarkSubject", "UnmarkSubject",
		"Channels", "Channel", "Teams", "Team", "Coverage", "AreaChoices", "MyRecord", "ClaimSelf",
		"ForgetPerson", "Recall", "Status", "ChangesSince", "Index",
		"Refresh", "ForgetScopes", "ImportSample", "TokenHelp", "SiteAddress", "Wipe", "TeamsSignInStart", "TeamsSignInFinish",
		"History", "RecordAsk", "RemoveFromHistory", "ClearHistory",
		"Saved", "Pin", "Unpin", "MovePin", "RenameGroup", "SaveAsk", "UnsaveAsk",
		"Page", "CreatePage", "EditPage", "DeletePage", "AddToPage", "RemoveFromPage"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("exported calls mismatch (-want +got):\n%s", diff)
	}
}

// onHandle reports whether fn crosses to the host: a plain function, or a method on Handle
// and not on a type gomobile never binds.
func onHandle(fn *ast.FuncDecl) bool {
	if fn.Recv == nil {
		return true
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "Handle"
}

// opensWithRescue reports whether fn's first statement is a deferred call to rescue.
func opensWithRescue(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Body.List) == 0 {
		return false
	}
	deferred, ok := fn.Body.List[0].(*ast.DeferStmt)
	if !ok {
		return false
	}
	id, ok := deferred.Call.Fun.(*ast.Ident)
	return ok && id.Name == "rescue"
}

// TestKeyedDataDirHoldsNoPlainScope verifies a planted project and site address appear in
// no file of a keyed data directory, through an index, a refresh that fails and records its
// error, and one that succeeds. The same run with no key finds them, so the scan can fail.
func TestKeyedDataDirHoldsNoPlainScope(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Key       string
		WantPlain bool
	}{{ // Test 0: Under a key nothing shows.
		Key: testKeyB64,
	}, { // Test 1: With no key the scan finds the same strings.
		WantPlain: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			jira := authJira(t)
			dir := filepath.Join(t.TempDir(), "data")
			flags := "--jira-server\n--jira-url=" + jira + "\n--jira-project\nKAFKA"
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
			h, err := Open(dir, test.Key)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
			if _, err := h.Index("jira", flags, now, false); err != nil {
				t.Fatalf("Index: %v", err)
			}
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "wrong"})
			if _, err := h.Refresh("jira", now+60, false, false); err != nil {
				t.Fatalf("failing Refresh: %v", err)
			}
			scanFor(t, dir, test.WantPlain, "KAFKA", strings.TrimPrefix(jira, "http://"), "127.0.0.1")
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
			if _, err := h.Refresh("jira", now+120, false, false); err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			scanFor(t, dir, test.WantPlain, "KAFKA", strings.TrimPrefix(jira, "http://"), "127.0.0.1")
			for _, path := range []string{engine.Dir(dir).Refresh(), engine.Dir(dir).State()} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("the run left no %s to scan: %v", filepath.Base(path), err)
				}
			}
			reopened, err := Open(dir, test.Key)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			raw, err := reopened.Status(now + 180)
			if err != nil || !strings.Contains(raw, `"scope":"project:KAFKA"`) {
				t.Errorf("Status after reopening = %s, %v; want the scope", raw, err)
			}
		})
	}
}

// scanFor reads every file under dir and fails when one of the planted strings shows and
// wantFound is false, or when none shows and wantFound is true.
func scanFor(t *testing.T, dir string, wantFound bool, planted ...string) {
	t.Helper()
	found := false
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range planted {
			if bytes.Contains(raw, []byte(s)) {
				found = true
				if !wantFound {
					t.Errorf("%s holds %q in plain text under a key", filepath.Base(path), s)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if wantFound && !found {
		t.Errorf("no file under %s holds any of %q", dir, planted)
	}
}

// heardLines is a Progress that keeps what it hears.
type heardLines struct {
	// mu guards lines.
	mu sync.Mutex
	// lines are the lines heard, in order.
	lines []string
}

// Line keeps text.
func (l *heardLines) Line(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, text)
}

// got returns the lines heard so far.
func (l *heardLines) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// TestTailLogLines verifies a log tells its Progress each complete line once, in order,
// however the writes split them.
func TestTailLogLines(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", maxLog+1)
	tests := []struct {
		Writes    []string
		WantLines []string
	}{{ // Test 0: One line in one write.
		Writes: []string{"one\n"}, WantLines: []string{"one"},
	}, { // Test 1: A line split across writes is told once, whole.
		Writes: []string{"on", "e\ntw", "o\n"}, WantLines: []string{"one", "two"},
	}, { // Test 2: Many lines in one write keep their order.
		Writes: []string{"one\ntwo\nthree\n"}, WantLines: []string{"one", "two", "three"},
	}, { // Test 3: Blank lines are skipped and space is trimmed.
		Writes: []string{"\n  \n  one  \r\n\n"}, WantLines: []string{"one"},
	}, { // Test 4: A line with no ending yet is not told.
		Writes: []string{"one\ntw"}, WantLines: []string{"one"},
	}, { // Test 5: A line past the cap is dropped and the next one is whole.
		Writes: []string{long, "\nnext\n"}, WantLines: []string{"next"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			heard := &heardLines{}
			log := &tailLog{max: maxLog, progress: heard}
			for _, w := range test.Writes {
				if n, err := log.Write([]byte(w)); n != len(w) || err != nil {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if diff := cmp.Diff(test.WantLines, heard.got(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestProgressHearsIndex verifies Progress hears the lines of a real index in the order
// the answer's log holds them, and a nil Progress is safe.
func TestProgressHearsIndex(t *testing.T) {
	t.Parallel()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	heard := &heardLines{}
	h.SetProgress(heard)
	raw, err := h.Index("org-csv", "--file="+people, 0, false)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	var v indexView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	var want []string
	for line := range strings.Lines(v.Log) {
		if s := strings.TrimSpace(line); s != "" {
			want = append(want, s)
		}
	}
	if len(want) == 0 {
		t.Fatalf("index logged nothing: %s", raw)
	}
	if diff := cmp.Diff(want, heard.got()); diff != "" {
		t.Errorf("lines mismatch (-want +got):\n%s", diff)
	}
	h.SetProgress(nil)
	if _, err := h.Index("org-csv", "--file="+people, 60, false); err != nil {
		t.Errorf("Index with no Progress: %v", err)
	}
}

// stallingJira serves a fake Jira Server site that, once stall is set, holds every request
// until the client goes away, and closes reached when the first one arrives.
func stallingJira(t *testing.T) (site string, stall *atomic.Bool, reached <-chan struct{}) {
	t.Helper()
	target, err := url.Parse(authJira(t))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	stall = &atomic.Bool{}
	arrived := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !stall.Load() {
			proxy.ServeHTTP(w, r)
			return
		}
		once.Do(func() { close(arrived) })
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, stall, arrived
}

// finishes returns the result of run, failing the test if it takes more than a few seconds.
func finishes(t *testing.T, run <-chan error) error {
	t.Helper()
	select {
	case err := <-run:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not stop on Cancel")
		return nil
	}
}

// TestCancelIndex verifies Cancel stops an index stuck on a server: it returns ErrCanceled
// within seconds with no index and no recorded run, and the next run is not canceled. The host
// it stalled on is in the host log, not failed, since the cancel is not the host's fault.
func TestCancelIndex(t *testing.T) {
	t.Parallel()
	site, stall, reached := stallingJira(t)
	dir := t.TempDir()
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
	flags := "--jira-server\n--jira-url=" + site + "\n--jira-project\nKAFKA"
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
	stall.Store(true)
	run := make(chan error, 1)
	go func() {
		_, err := h.Index("jira", flags, now, false)
		run <- err
	}()
	<-reached
	h.Cancel()
	if err := finishes(t, run); !errors.Is(err, engine.ErrCanceled) {
		t.Errorf("Index error = %v, want %v", err, engine.ErrCanceled)
	}
	for _, file := range engine.Dir(dir).Files() {
		if file == engine.Dir(dir).Hosts() {
			continue
		}
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a canceled index left %s: %v", filepath.Base(file), err)
		}
	}
	hosts, err := engine.NewStore(engine.Dir(dir), nil).LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	wantHosts := []engine.HostRun{{
		Source: "jira", At: time.Unix(now, 0).UTC(), Hosts: []engine.HostContact{{Host: "127.0.0.1"}},
	}}
	if diff := cmp.Diff(wantHosts, hosts.Runs); diff != "" {
		t.Errorf("host log after a cancel mismatch (-want +got):\n%s", diff)
	}
	stall.Store(false)
	if _, err := h.Index("jira", flags, now, false); err != nil {
		t.Errorf("Index after a cancel: %v", err)
	}
}

// TestCancelRefresh verifies a cancel records no attempt for the scope it stopped, keeps what
// finished, and says which of the two it was: a run with nothing finished is ErrCanceled.
func TestCancelRefresh(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Unix()
	const later = 3600
	tests := []struct {
		WantLine     string
		Want         error
		WithGit      bool
		WantFinished int
	}{{ // Test 0: The only scope stops, so nothing finished.
		Want: engine.ErrCanceled, WantLine: "refreshing jira (project:KAFKA)...",
	}, { // Test 1: Git sorts first and finishes, then jira stops.
		WithGit: true, WantFinished: 1, WantLine: "refreshing jira (project:KAFKA)...",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			site, stall, reached := stallingJira(t)
			h, err := Open(t.TempDir(), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
			if test.WithGit {
				if _, err := h.Index("git", "--repo-path="+newGitRepo(t), start, false); err != nil {
					t.Fatalf("Index git: %v", err)
				}
			}
			flags := "--jira-server\n--jira-url=" + site + "\n--jira-project\nKAFKA"
			if _, err := h.Index("jira", flags, start, false); err != nil {
				t.Fatalf("Index jira: %v", err)
			}
			heard := &heardLines{}
			h.SetProgress(heard)
			stall.Store(true)
			var raw string
			run := make(chan error, 1)
			go func() {
				var err error
				raw, err = h.Refresh("", start+later, false, false)
				run <- err
			}()
			<-reached
			if !slices.Contains(heard.got(), test.WantLine) {
				t.Errorf("no live line %q before the cancel: %q", test.WantLine, heard.got())
			}
			h.Cancel()
			err = finishes(t, run)
			if !errors.Is(err, test.Want) {
				t.Fatalf("Refresh error = %v, want %v", err, test.Want)
			}
			if test.Want == nil {
				var rv refreshView
				if err := json.Unmarshal([]byte(raw), &rv); err != nil {
					t.Fatalf("unmarshal %s: %v", raw, err)
				}
				if !rv.Canceled || rv.OK || len(rv.Results) != test.WantFinished {
					t.Errorf("refresh = %s, want canceled and %d finished", raw, test.WantFinished)
				}
			}
			inv, err := h.store.LoadInvocations()
			if err != nil {
				t.Fatalf("LoadInvocations: %v", err)
			}
			got := inv["jira"]["project:KAFKA"]
			if got.Error != "" || got.AttemptedAt.Unix() != start || got.RanAt.Unix() != start {
				t.Errorf("stopped scope wrote an attempt: %+v", got)
			}
			if test.WithGit {
				for _, g := range inv["git"] {
					if g.RanAt.Unix() != start+later {
						t.Errorf("finished scope RanAt = %v, want the refresh time", g.RanAt)
					}
				}
			}
		})
	}
}

// TestCancelWithNoRun verifies Cancel with nothing running does nothing and does not reach
// the next run.
func TestCancelWithNoRun(t *testing.T) {
	t.Parallel()
	people, err := filepath.Abs("../examples/people.csv")
	if err != nil {
		t.Fatal(err)
	}
	var none *Handle
	none.Cancel()
	none.SetProgress(nil)
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	h.Cancel()
	if _, err := h.Index("org-csv", "--file="+people, 0, false); err != nil {
		t.Errorf("Index after a stale cancel: %v", err)
	}
	h.Cancel()
	raw, err := h.Refresh("", 60, false, false)
	if err != nil {
		t.Fatalf("Refresh after a stale cancel: %v", err)
	}
	if strings.Contains(raw, `"canceled"`) {
		t.Errorf("a stale cancel reached the refresh: %s", raw)
	}
}

// TestForgetScopes verifies a forgotten scope drops out of Refresh, keep holds on to the one
// named, and the last scope leaving means nothing to refresh, with the index still answering.
func TestForgetScopes(t *testing.T) {
	t.Parallel()
	kept, moved := newGitRepo(t), newGitRepo(t)
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const now = int64(1_800_000_000)
	for _, repo := range []string{kept, moved} {
		if _, err := h.Index("git", "--repo-path\n"+repo+"\n--git-since-days=10000", now, false); err != nil {
			t.Fatalf("Index %s: %v", repo, err)
		}
	}
	if err := os.RemoveAll(moved); err != nil {
		t.Fatal(err)
	}
	raw, err := h.Refresh("git", now+60, false, false)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if !strings.Contains(raw, `"ok":false`) {
		t.Fatalf("refresh with a lost repo = %s, want a failure", raw)
	}
	if err := h.ForgetScopes("git", "repo:"+kept); err != nil {
		t.Fatalf("ForgetScopes keep: %v", err)
	}
	raw, err = h.Refresh("git", now+120, false, false)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	var rv refreshView
	if err := json.Unmarshal([]byte(raw), &rv); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	if !rv.OK || len(rv.Results) != 1 || rv.Results[0].Scope != "repo:"+kept {
		t.Errorf("refresh after forgetting the lost repo = %s, want only the kept one, ok", raw)
	}
	if err := h.ForgetScopes("git", ""); err != nil {
		t.Fatalf("ForgetScopes all: %v", err)
	}
	if _, err := h.Refresh("", now+180, false, false); !errors.Is(err, engine.ErrNothingRecorded) {
		t.Errorf("Refresh with every scope forgotten = %v, want %v", err, engine.ErrNothingRecorded)
	}
	if raw, err := h.Status(now + 180); err != nil || !strings.Contains(raw, `"people":`) || strings.Contains(raw, `"people":0`) {
		t.Errorf("forgetting a scope touched the index: %v: %s", err, raw)
	}
	var none *Handle
	if err := none.ForgetScopes("git", ""); !errors.Is(err, errNotOpen) {
		t.Errorf("ForgetScopes on no handle = %v, want %v", err, errNotOpen)
	}
}

// TestForgetScopesRescues verifies a panic while forgetting comes back as an error.
func TestForgetScopesRescues(t *testing.T) {
	t.Parallel()
	dir := engine.Dir(t.TempDir())
	if err := os.WriteFile(dir.Refresh(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Handle{store: engine.NewStore(dir, panicCodec{})}
	if err := h.ForgetScopes("git", ""); !errors.Is(err, errPanic) || !strings.Contains(err.Error(), "forget scopes: ") {
		t.Errorf("error = %v, want %v naming forget scopes", err, errPanic)
	}
}

// TestHandlePeople verifies People lists everyone sorted by name with the team's
// name, honors a limit, and needs an index.
func TestHandlePeople(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	csv := filepath.Join(t.TempDir(), "people.csv")
	roster := "name,email,title,team,topics\n" +
		"Zoe Park,zoe@x.com,Engineer,,retries\n" +
		"ann lee,ann@x.com,,,ledger\n" +
		"Bob Ray,bob@x.com,Staff Engineer,Billing,billing\n"
	if err := os.WriteFile(csv, []byte(roster), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Open(t.TempDir(), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h.People(0); err == nil {
		t.Error("People with no index returned nil")
	}
	if _, err := h.Index("org-csv", "--file="+csv, now.Unix(), false); err != nil {
		t.Fatalf("Index: %v", err)
	}
	owners := filepath.Join(t.TempDir(), "CODEOWNERS")
	if err := os.WriteFile(owners, []byte("/ledger/ @acme/ledger-squad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Index("codeowners", "--file="+owners, now.Unix(), false); err != nil {
		t.Fatalf("Index codeowners: %v", err)
	}
	status, err := h.Status(now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	var st statusView
	if err := json.Unmarshal([]byte(status), &st); err != nil {
		t.Fatal(err)
	}
	if st.People != 3 {
		t.Errorf("Status counts %d people, want 3 with the CODEOWNERS team left out", st.People)
	}
	tests := []struct {
		WantNames []string
		WantTeams []string
		Limit     int
	}{{ // Test 0: Everyone, sorted by name without regard to case, and no CODEOWNERS team.
		Limit: 0, WantNames: []string{"ann lee", "Bob Ray", "Zoe Park"}, WantTeams: []string{"", "Billing", ""},
	}, { // Test 1: A limit keeps the first by name.
		Limit: 2, WantNames: []string{"ann lee", "Bob Ray"}, WantTeams: []string{"", "Billing"},
	}, { // Test 2: A limit past the count keeps everyone.
		Limit: 10, WantNames: []string{"ann lee", "Bob Ray", "Zoe Park"}, WantTeams: []string{"", "Billing", ""},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.People(test.Limit)
			if err != nil {
				t.Fatalf("People: %v", err)
			}
			var got peopleView
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("unmarshal %s: %v", raw, err)
			}
			var names, teams []string
			for _, p := range got.People {
				names, teams = append(names, p.Name), append(teams, p.Team)
				if p.ID == "" || p.Links == nil {
					t.Errorf("person %+v lacks an id or a links list", p)
				}
			}
			if diff := cmp.Diff(test.WantNames, names); diff != "" {
				t.Errorf("names mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantTeams, teams); diff != "" {
				t.Errorf("teams mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHandlePeopleSample verifies the sample company lists in full, with titles,
// teams, and the links the search opens.
func TestHandlePeopleSample(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.People(0)
	if err != nil {
		t.Fatalf("People: %v", err)
	}
	var got peopleView
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	status, err := h.Status(time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	var st statusView
	if err := json.Unmarshal([]byte(status), &st); err != nil {
		t.Fatal(err)
	}
	if len(got.People) != st.People {
		t.Errorf("People listed %d, Status counts %d", len(got.People), st.People)
	}
	titled, teamed := 0, 0
	for _, p := range got.People {
		if p.Title != "" {
			titled++
		}
		if p.Team != "" {
			teamed++
		}
	}
	if titled == 0 || teamed == 0 {
		t.Errorf("sample lists %d with titles and %d with teams, want some of each", titled, teamed)
	}
}

// selfJira serves a fake Jira Server site holding one issue, assigned to me@x.com and reported by
// ann@x.com, whose current user is me@x.com, answering only the bearer token good.
func selfJira(t *testing.T) string {
	t.Helper()
	fake := &fakeapi.Jira{ServerMode: true, Me: "me@x.com", Issues: []fakeapi.JiraIssue{{
		Key: "PAY-1", Summary: "ledger retries", AssigneeEmail: "me@x.com", ReporterEmail: "ann@x.com",
		ProjectKey: "PAY", ProjectName: "Payments", Updated: "2026-06-20T09:30:00.000+0000",
	}}}
	inner := fake.Server()
	t.Cleanup(inner.Close)
	target, err := url.Parse(inner.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// selfOfHandle decodes what MyRecord returns.
func selfOfHandle(t *testing.T, h *Handle) selfView {
	t.Helper()
	raw, err := h.MyRecord()
	if err != nil {
		t.Fatalf("MyRecord: %v", err)
	}
	var v selfView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return v
}

// TestHandleSelf verifies the record tied to the user through the handle: a Jira sign-in ties
// its holder and refuses a hand pick, a hand pick ties a record once, forget on the tied person
// clears it and takes them out of the index, a team or stranger is refused, and wipe takes the
// record with everything else.
func TestHandleSelf(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	untied := selfView{Via: []string{}, Conflict: []string{}, CanPick: true}
	tests := []struct {
		Jira        bool
		Pick        string
		Forget      string
		WantPickErr error
		WantForget  string
		WantTie     selfView
		WantAfter   selfView
	}{{ // Test 0: A Jira sign-in ties its holder, and a hand pick is then refused.
		Jira: true, Pick: "jira:ann", WantPickErr: engine.ErrSelfTied,
		WantTie:   selfView{Person: "jira:me", Name: "me", Via: []string{"jira"}, At: now.Format(time.RFC3339), Conflict: []string{}},
		WantAfter: selfView{Person: "jira:me", Name: "me", Via: []string{"jira"}, At: now.Format(time.RFC3339), Conflict: []string{}},
	}, { // Test 1: Forgetting the person a sign-in tied clears the tie.
		Jira: true, Forget: "jira:me",
		WantTie:   selfView{Person: "jira:me", Name: "me", Via: []string{"jira"}, At: now.Format(time.RFC3339), Conflict: []string{}},
		WantAfter: untied,
	}, { // Test 2: A first hand pick ties the record, and forget on them clears it.
		Pick: "jane@example.com", Forget: "jane@example.com",
		WantAfter: untied,
	}, { // Test 3: A team of record cannot be picked or forgotten here.
		Pick: "codeowners:acme/pay", WantPickErr: engine.ErrBadArgs,
		Forget: "codeowners:acme/pay", WantForget: "team of record", WantTie: untied, WantAfter: untied,
	}, { // Test 4: Somebody not in the index cannot be forgotten.
		Forget: "nobody@x.com", WantForget: "unknown person", WantTie: untied, WantAfter: untied,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			st := engine.NewStore(engine.Dir(dir), nil)
			ix := index.New()
			ix.Build([]connector.Record{
				{Kind: connector.KindPerson, Source: "git", Name: "Jane Doe", Email: "jane@example.com",
					Topics: []string{"billing"}},
				{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "@acme/pay",
					PersonID: "codeowners:acme/pay", Topics: []string{"billing"}},
			})
			ix.Canonicalize()
			if err := st.SaveIndex(ix); err != nil {
				t.Fatalf("SaveIndex: %v", err)
			}
			h, err := Open(dir, "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if test.Jira {
				h.SetSecrets(mapSecrets{engine.JiraTokenEnv: "good"})
				flags := "--jira-server\n--jira-url=" + selfJira(t) + "\n--jira-project\nPAY"
				if _, err := h.Index("jira", flags, now.Unix(), false); err != nil {
					t.Fatalf("Index: %v", err)
				}
			}
			if test.Pick != "" {
				_, err := h.ClaimSelf(test.Pick, now.Unix())
				if !errors.Is(err, test.WantPickErr) {
					t.Fatalf("ClaimSelf error = %v, want %v", err, test.WantPickErr)
				}
			}
			want := test.WantTie
			if test.Pick != "" && test.WantPickErr == nil {
				want = selfView{Person: test.Pick, Name: "Jane Doe", Via: []string{engine.SelfPicked},
					At: now.Format(time.RFC3339), Conflict: []string{}}
			}
			if diff := cmp.Diff(want, selfOfHandle(t, h)); diff != "" {
				t.Errorf("tie mismatch (-want +got):\n%s", diff)
			}
			if test.Forget != "" {
				_, err := h.ForgetPerson(test.Forget)
				switch {
				case test.WantForget == "" && err != nil:
					t.Fatalf("ForgetPerson: %v", err)
				case test.WantForget != "" && (err == nil || !strings.Contains(err.Error(), test.WantForget)):
					t.Fatalf("ForgetPerson error = %v, want one saying %q", err, test.WantForget)
				}
				if test.WantForget == "" {
					if _, err := h.Person(test.Forget); err == nil {
						t.Errorf("the forgotten person is still in the index")
					}
				}
			}
			if diff := cmp.Diff(test.WantAfter, selfOfHandle(t, h)); diff != "" {
				t.Errorf("tie after mismatch (-want +got):\n%s", diff)
			}
			if _, err := Wipe(dir); err != nil {
				t.Fatalf("Wipe: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "self.json")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("wipe left the own record behind: %v", err)
			}
		})
	}
}

// TestHandleSelfSample verifies the sample company ties nobody, offers no pick, and refuses a
// pick and a forget, as every other write into sample data is refused.
func TestHandleSelfSample(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sample := filepath.Join(t.TempDir(), "sample")
	if err := os.MkdirAll(sample, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	copySample(t, h.store.Dir(), sample)
	sampled, err := Open(filepath.Join(t.TempDir(), "sampled"), "")
	if err != nil {
		t.Fatalf("Open sampled: %v", err)
	}
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC).Unix()
	if _, err := sampled.ImportSample(sample, now); err != nil {
		t.Fatalf("ImportSample: %v", err)
	}
	want := selfView{Via: []string{}, Conflict: []string{}}
	if diff := cmp.Diff(want, selfOfHandle(t, sampled)); diff != "" {
		t.Errorf("sample tie mismatch (-want +got):\n%s", diff)
	}
	if _, err := sampled.ClaimSelf("angela@example.com", now); !errors.Is(err, engine.ErrSample) {
		t.Errorf("ClaimSelf on the sample = %v, want %v", err, engine.ErrSample)
	}
	if _, err := sampled.ForgetPerson("angela@example.com"); !errors.Is(err, engine.ErrSample) {
		t.Errorf("ForgetPerson on the sample = %v, want %v", err, engine.ErrSample)
	}
}

// decodeStrict decodes raw into v and fails on any field v does not name, so a count, score, or
// date added beside a name fails the test that reads it.
func decodeStrict(t *testing.T, raw string, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// keysAnywhere returns every object key anywhere in raw.
func keysAnywhere(t *testing.T, raw string) map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	out := make(map[string]bool)
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				out[k] = true
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// byName reports whether names are in the order a list of names is shown in: ignoring case,
// then exactly.
func byName(names []string) bool {
	return slices.IsSortedFunc(names, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
}

// newTeamOfRecordDataDir saves an index where the team of record Vault has an open and a closed
// member and a CODEOWNERS group whose handle names it, Ledger has a member and no group, and a
// second group names no team.
func newTeamOfRecordDataDir(t *testing.T) string {
	t.Helper()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "git", Name: "Rosa Lead", Email: "rosa@example.com", Team: "Vault",
			Topics: []string{"vault-rotation", "vault-rotation", "audit-trail"}},
		{Kind: connector.KindPerson, Source: "slack", PersonID: "slack:U9", Name: "Lena Gone",
			Email: "lena@example.com", Team: "Vault", Topics: []string{"vault-rotation"},
			Account: model.AccountDeactivated},
		{Kind: connector.KindPerson, Source: "git", Name: "Mia Other", Email: "mia@example.com", Team: "Ledger",
			Topics: []string{"audit-trail"}},
		{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "@acme/vault-squad",
			PersonID: "codeowners:acme/vault-squad", Topics: []string{"vault-rotation", "audit-trail"}},
		{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "@acme/docs-crew",
			PersonID: "codeowners:acme/docs-crew", Topics: []string{"handbook"}},
	})
	ix.Canonicalize()
	dir := t.TempDir()
	if err := engine.NewStore(engine.Dir(dir), nil).SaveIndex(ix); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	return dir
}

// TestHandleSubjects verifies Subjects lists the names `directory topics` lists, in name order,
// each with its heading and nothing else.
func TestHandleSubjects(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.Subjects()
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	var got subjectsView
	decodeStrict(t, raw, &got)
	ix := h.current().eng.Index()
	var want, names []string
	for _, tp := range resolve.BuildDirectory(ix).Topics {
		want = append(want, tp.Name)
	}
	heading := make(map[string]resolve.Heading)
	for _, tr := range resolve.Risk(ix, 0) {
		heading[tr.Topic] = resolve.HeadingOf(tr)
	}
	for _, s := range got.Subjects {
		names = append(names, s.Name)
		if s.Heading != heading[s.Name] {
			t.Errorf("%s heading %q, want %q", s.Name, s.Heading, heading[s.Name])
		}
	}
	if !byName(names) {
		t.Errorf("subjects are not in name order: %v", names)
	}
	if diff := cmp.Diff(want, names, cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
		t.Errorf("names differ from directory topics (-want +got):\n%s", diff)
	}
	if len(names) == 0 {
		t.Error("the demo company lists no subjects")
	}
}

// TestHandleSubject verifies one subject's answer on the demo company, its facts, and its
// refusals.
func TestHandleSubject(t *testing.T) {
	t.Parallel()
	dir := newTestDataDir(t, nil)
	facts, err := engine.NewStore(engine.Dir(dir), nil).LoadFacts()
	if err != nil {
		t.Fatalf("LoadFacts: %v", err)
	}
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	for _, f := range []fact.Fact{
		{Subject: "service:billing", Relation: "owned_by", Object: "person:angela@example.com", Time: at},
		{Subject: "service:billing", Relation: "runs_on", Object: "service:ledger-db", Source: "catalog", Time: at},
		{Subject: "service:billing", Relation: "escalates_to", Object: "angela@example.com", Time: at},
		{Subject: "person:carol@example.com", Relation: "answers_questions_about", Object: "infra", Time: at},
		{Subject: "team:payments", Relation: "runs_on", Object: "service:ledger-db", Time: at},
		{Subject: "service:search", Relation: "runs_on", Object: "service:index-db", Time: at},
	} {
		if err := facts.Add(f); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	tests := []struct {
		WantFacts    []factRow
		WantChannels []string
		WantErr      string
		In           string
	}{{ // Test 0: Facts whose object is a person, by kind or by id, lose their time, and one that
		// names no person keeps it.
		In: " Billing ",
		WantFacts: []factRow{
			{Subject: "service:billing", Relation: "escalates_to", Object: "angela@example.com"},
			{Subject: "service:billing", Relation: "owned_by", Object: "person:angela@example.com"},
			{Subject: "service:billing", Relation: "runs_on", Object: "service:ledger-db", Source: "catalog",
				Time: "2026-10-01T09:00:00Z"},
		},
		WantChannels: []string{"payments"},
	}, { // Test 1: A fact whose subject end is a person loses its time too.
		In: "infra", WantChannels: []string{"infra"},
		WantFacts: []factRow{
			{Subject: "person:carol@example.com", Relation: "answers_questions_about", Object: "infra"},
		},
	}, { // Test 2: Unknown subject.
		In: "nosuchsubject", WantErr: "unknown subject",
	}, { // Test 3: No name.
		In: "  ", WantErr: "needs a name",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.Subject(test.In)
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Subject: %v", err)
			}
			var got subjectView
			decodeStrict(t, raw, &got)
			if diff := cmp.Diff(test.WantFacts, got.Facts, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("facts mismatch (-want +got):\n%s", diff)
			}
			var channels []string
			for _, c := range got.Channels {
				channels = append(channels, c.Name)
				if len(c.Reasons) == 0 {
					t.Errorf("channel %s carries no reason", c.Name)
				}
			}
			if diff := cmp.Diff(test.WantChannels, channels); diff != "" {
				t.Errorf("channels mismatch (-want +got):\n%s", diff)
			}
			if !slices.IsSorted(got.Related) || slices.Contains(got.Related, got.Subject) {
				t.Errorf("related %v is not in name order or holds the subject itself", got.Related)
			}
		})
	}
	raw, err := h.Subject("search")
	if err != nil {
		t.Fatalf("Subject: %v", err)
	}
	var search subjectView
	decodeStrict(t, raw, &search)
	if diff := cmp.Diff([]factRow{{Subject: "service:search", Relation: "runs_on", Object: "service:index-db",
		Time: "2026-10-01T09:00:00Z"}}, search.Facts); diff != "" {
		t.Errorf("search facts mismatch (-want +got):\n%s", diff)
	}
}

// TestSubjectLeavesOutArchivedChannels verifies a subject names no archived channel
// as a place to ask, while the list of every channel keeps it.
func TestSubjectLeavesOutArchivedChannels(t *testing.T) {
	t.Parallel()
	ix := index.New()
	channel := func(id, name string, archived bool) connector.Record {
		return connector.Record{Kind: connector.KindChannel, Source: connector.SourceTeams, ChannelID: id,
			Name: name, Archived: archived}
	}
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "org-csv", Name: "Kim Doe", Email: "kim@corp.com", Topics: []string{"kafka"}},
		channel("19:A", "Growth / kafka", true), channel("19:B", "Payments / kafka", false),
	})
	dir := t.TempDir()
	if err := engine.NewStore(engine.Dir(dir), nil).SaveIndex(ix); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.Subject("kafka")
	if err != nil {
		t.Fatalf("Subject: %v", err)
	}
	var subject subjectView
	decodeStrict(t, raw, &subject)
	var offered []string
	for _, c := range subject.Channels {
		offered = append(offered, c.Name)
	}
	if diff := cmp.Diff([]string{"Payments / kafka"}, offered); diff != "" {
		t.Errorf("offered channels mismatch (-want +got):\n%s", diff)
	}
	raw, err = h.Channels()
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	var all channelsView
	decodeStrict(t, raw, &all)
	if len(all.Channels) != 2 {
		t.Errorf("listed channels = %d, want both", len(all.Channels))
	}
}

// TestHandleMarkSubject verifies a mark shows on its subject's answer by any of its names, keeps
// its first time, comes off with Undo, survives a second handle on the same directory, refuses
// a name the index does not hold, and changes no other answer.
func TestHandleMarkSubject(t *testing.T) {
	t.Parallel()
	dir := newTestDataDir(t, nil)
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var folded resolve.TopicRisk
	for _, tr := range resolve.Risk(h.current().eng.Index(), 0) {
		if len(tr.Includes) > 0 {
			folded = tr
			break
		}
	}
	if folded.Topic == "" {
		t.Fatal("the sample holds no subject with a folded name")
	}
	others := func() []string {
		t.Helper()
		var out []string
		for _, call := range []func() (string, error){
			func() (string, error) { return h.Ask(folded.Topic, 5) },
			func() (string, error) { return h.Search(folded.Topic, 5) },
			h.Subjects,
			func() (string, error) { return h.People(0) },
		} {
			raw, err := call()
			if err != nil {
				t.Fatalf("answer: %v", err)
			}
			out = append(out, raw)
		}
		return out
	}
	marked := func(raw string) string {
		t.Helper()
		var v subjectView
		decodeStrict(t, raw, &v)
		return v.Marked
	}
	before := others()
	first := time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC)
	raw, err := h.MarkSubject(folded.Includes[0], first.Unix())
	if err != nil {
		t.Fatalf("MarkSubject by a folded name: %v", err)
	}
	want := first.Format(time.RFC3339)
	if got := marked(raw); got != want {
		t.Errorf("marked = %q, want %q", got, want)
	}
	if raw, err = h.MarkSubject(folded.Topic, first.Add(time.Hour).Unix()); err != nil {
		t.Fatalf("MarkSubject again: %v", err)
	}
	if got := marked(raw); got != want {
		t.Errorf("marked again = %q, want the first time %q", got, want)
	}
	if diff := cmp.Diff(before, others()); diff != "" {
		t.Errorf("a mark changed another answer (-before +after):\n%s", diff)
	}
	if _, err := os.Stat(engine.Dir(dir).Feedback()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a mark wrote the feedback store: %v", err)
	}
	second, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open again: %v", err)
	}
	if raw, err = second.Subject(folded.Topic); err != nil {
		t.Fatalf("Subject on a second handle: %v", err)
	}
	if got := marked(raw); got != want {
		t.Errorf("second handle marked = %q, want %q", got, want)
	}
	if raw, err = h.UnmarkSubject(folded.Includes[0]); err != nil {
		t.Fatalf("UnmarkSubject: %v", err)
	}
	if got := marked(raw); got != "" {
		t.Errorf("marked after undo = %q, want none", got)
	}
	empty := newTestDataDir(t, nil)
	h2, err := Open(empty, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := h2.MarkSubject("nosuchsubject", first.Unix()); err == nil || !strings.Contains(err.Error(), "unknown subject") {
		t.Errorf("MarkSubject unknown error = %v, want unknown subject", err)
	}
	if _, err := os.Stat(engine.Dir(empty).Stale()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused mark wrote the file: %v", err)
	}
}

// TestSubjectPeopleMatchCoverage verifies, for every scored subject on the demo company and on
// an index with closed accounts and teams, that a subject's people are the people Coverage files
// it under: the same active people where Coverage names them, the same count where it counts them,
// and the same closed count. Each person is in name order with a reason and no team among them.
func TestSubjectPeopleMatchCoverage(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{newTestDataDir(t, nil), newRiskDataDir(t), newTeamOfRecordDataDir(t)} {
		h, err := Open(dir, "")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		ix := h.current().eng.Index()
		all := resolve.Risk(ix, 0)
		if len(all) == 0 {
			t.Fatal("no scored subjects")
		}
		for _, tr := range all {
			raw, err := h.Subject(tr.Topic)
			if err != nil {
				t.Fatalf("Subject %s: %v", tr.Topic, err)
			}
			var got subjectView
			decodeStrict(t, raw, &got)
			area := resolve.Coverage(all, nil, []string{tr.Topic})
			var cov resolve.AreaSubject
			for _, s := range area.Subjects {
				if s.Subject == tr.Topic {
					cov = s
				}
			}
			var active, names []string
			closed := 0
			for _, p := range got.People {
				names = append(names, p.Name)
				if model.ID(p.ID).IsTeam() {
					t.Errorf("%s: team %s is in the people list", tr.Topic, p.ID)
				}
				if len(p.Reasons) == 0 {
					t.Errorf("%s: %s carries no reason", tr.Topic, p.ID)
				}
				if p.Deactivated {
					closed++
					continue
				}
				active = append(active, p.ID)
			}
			if !byName(names) {
				t.Errorf("%s: people are not in name order: %v", tr.Topic, names)
			}
			if got.Heading != cov.Heading || closed != cov.Closed {
				t.Errorf("%s: heading %q closed %d, coverage says %q and %d", tr.Topic, got.Heading, closed,
					cov.Heading, cov.Closed)
			}
			if cov.Heading == resolve.HeadingMore {
				if len(active) < 3 {
					t.Errorf("%s: coverage says three or more, subject lists %d active", tr.Topic, len(active))
				}
				continue
			}
			var want []string
			for _, p := range cov.Active {
				want = append(want, p.ID)
			}
			if diff := cmp.Diff(want, active, cmpopts.EquateEmpty(),
				cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
				t.Errorf("%s: active ids differ from coverage (-want +got):\n%s", tr.Topic, diff)
			}
		}
	}
}

// TestHandleChannels verifies Channels lists the channels `directory channels` lists, in name
// order, with topic, subjects, and link and no members, and Channel finds one by id or name.
func TestHandleChannels(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.Channels()
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if keysAnywhere(t, raw)["members"] {
		t.Errorf("channels answer has a members key: %s", raw)
	}
	var got channelsView
	decodeStrict(t, raw, &got)
	var want, names []string
	for _, c := range resolve.BuildDirectory(h.current().eng.Index()).Channels {
		want = append(want, c.Name)
	}
	byID := make(map[string]channelRow)
	for _, c := range got.Channels {
		names = append(names, c.Name)
		byID[c.ID] = c
		if !slices.IsSorted(c.Subjects) {
			t.Errorf("%s subjects not in name order: %v", c.Name, c.Subjects)
		}
	}
	if diff := cmp.Diff(want, names); diff != "" {
		t.Errorf("names differ from directory channels (-want +got):\n%s", diff)
	}
	payments := byID["payments"]
	if payments.URL == "" || !slices.Contains(payments.Subjects, "billing") {
		t.Errorf("payments row lacks its link or billing: %+v", payments)
	}
	tests := []struct {
		WantResult channelRow
		WantErr    string
		In         string
	}{{ // Test 0: By id.
		In: "payments", WantResult: payments,
	}, { // Test 1: By name with a leading # and another case.
		In: " #Payments", WantResult: payments,
	}, { // Test 2: Unknown.
		In: "nosuch", WantErr: "unknown channel",
	}, { // Test 3: Empty.
		In: "", WantErr: "unknown channel",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.Channel(test.In)
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Channel: %v", err)
			}
			if keysAnywhere(t, raw)["members"] {
				t.Errorf("channel answer has a members key: %s", raw)
			}
			var got channelRow
			decodeStrict(t, raw, &got)
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHandleTeams verifies Teams lists the teams `directory teams` lists by name with no count
// and no subjects, and Team declares members and owned subjects with no subjects key, heading, or
// count, and never as a person.
func TestHandleTeams(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{newTestDataDir(t, nil), newTeamOfRecordDataDir(t)} {
		h, err := Open(dir, "")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		raw, err := h.Teams()
		if err != nil {
			t.Fatalf("Teams: %v", err)
		}
		var got teamsView
		decodeStrict(t, raw, &got)
		var want, names []string
		for _, tm := range resolve.BuildDirectory(h.current().eng.Index()).Teams {
			want = append(want, tm.Name)
		}
		for _, tm := range got.Teams {
			names = append(names, tm.Name)
		}
		if diff := cmp.Diff(want, names, cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
			t.Errorf("names differ from directory teams (-want +got):\n%s", diff)
		}
		if !byName(names) {
			t.Errorf("teams are not in name order: %v", names)
		}
		people, err := h.People(0)
		if err != nil {
			t.Fatalf("People: %v", err)
		}
		var everyone peopleView
		decodeStrict(t, people, &everyone)
		for _, tm := range got.Teams {
			if slices.ContainsFunc(everyone.People, func(p personRow) bool { return p.ID == tm.ID }) {
				t.Errorf("team id %s is in the people list", tm.ID)
			}
			raw, err := h.Team(tm.ID)
			if err != nil {
				t.Fatalf("Team %s: %v", tm.ID, err)
			}
			keys := keysAnywhere(t, raw)
			for _, banned := range []string{"subjects", "heading", "people", "count", "size"} {
				if keys[banned] {
					t.Errorf("team %s answer has a %s key: %s", tm.ID, banned, raw)
				}
			}
		}
	}
	h, err := Open(newTeamOfRecordDataDir(t), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	squad := []teamDeclared{
		{Subject: "audit-trail", By: "@acme/vault-squad", ByID: "codeowners:acme/vault-squad"},
		{Subject: "vault-rotation", By: "@acme/vault-squad", ByID: "codeowners:acme/vault-squad"},
	}
	tests := []struct {
		WantResult teamView
		WantErr    string
		In         string
	}{{ // Test 0: A team of record takes the declarations of the group whose handle names it.
		In: "vault", WantResult: teamView{
			ID: "vault", Name: "Vault",
			Members: []resolve.CoverPerson{
				{ID: "lena@example.com", Name: "Lena Gone", Deactivated: true},
				{ID: "rosa@example.com", Name: "Rosa Lead"},
			},
			Declared: squad,
		},
	}, { // Test 1: A team no group names declares nothing.
		In: "ledger", WantResult: teamView{
			ID: "ledger", Name: "Ledger",
			Members: []resolve.CoverPerson{{ID: "mia@example.com", Name: "Mia Other"}},
		},
	}, { // Test 2: A group has its own declarations and no members on record.
		In: "codeowners:acme/docs-crew", WantResult: teamView{
			ID: "codeowners:acme/docs-crew", Name: "@acme/docs-crew", Group: true,
			Declared: []teamDeclared{
				{Subject: "handbook", By: "@acme/docs-crew", ByID: "codeowners:acme/docs-crew"},
			},
		},
	}, { // Test 3: A person is not a team.
		In: "rosa@example.com", WantErr: "unknown team",
	}, { // Test 4: Empty.
		In: " ", WantErr: "needs an id",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.Team(test.In)
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Team: %v", err)
			}
			var got teamView
			decodeStrict(t, raw, &got)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHandleCoverage verifies Coverage answers what `risk --area` prints for the same areas,
// and refuses what is not a list of areas.
func TestHandleCoverage(t *testing.T) {
	t.Parallel()
	h, err := Open(newTestDataDir(t, nil), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ix := h.current().eng.Index()
	all := resolve.Risk(ix, 0)
	tests := []struct {
		WantErr string
		In      string
		Areas   []string
	}{{ // Test 0: Two subjects and one that matches nothing.
		In: `["billing","infra","nosuch"]`, Areas: []string{"billing", "infra", "nosuch"},
	}, { // Test 1: A folder path names the subject of its last folder.
		In: `["services/billing/"]`, Areas: []string{"services/billing/"},
	}, { // Test 2: Not JSON.
		In: "billing", WantErr: "JSON list",
	}, { // Test 3: No area.
		In: "[]", WantErr: "needs an area",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := h.Coverage(test.In)
			if test.WantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.WantErr) {
					t.Errorf("error = %v, want one containing %q", err, test.WantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Coverage: %v", err)
			}
			want, err := json.Marshal(resolve.Coverage(all, resolve.SubjectFolders(ix, all), test.Areas))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if diff := cmp.Diff(string(want), got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHandleAreaChoices verifies AreaChoices lists every scored subject and no team or person
// that is not also a subject or folder.
func TestHandleAreaChoices(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{newTestDataDir(t, nil), newTeamOfRecordDataDir(t)} {
		h, err := Open(dir, "")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		raw, err := h.AreaChoices()
		if err != nil {
			t.Fatalf("AreaChoices: %v", err)
		}
		var got areaChoicesView
		decodeStrict(t, raw, &got)
		ix := h.current().eng.Index()
		all := resolve.Risk(ix, 0)
		if diff := cmp.Diff(resolve.AreaChoices(all, resolve.SubjectFolders(ix, all)), got.Choices,
			cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
		subjects := make(map[string]bool)
		for _, tr := range all {
			subjects[tr.Topic] = true
		}
		for _, c := range got.Choices {
			if c.Kind == resolve.AreaKindSubject && !subjects[c.Name] {
				t.Errorf("choice %s is not a scored subject", c.Name)
			}
			if c.Kind != resolve.AreaKindSubject {
				continue
			}
			id := model.ID(c.Name)
			if ix.Graph.People[ix.CanonicalID(id)] != nil || id.IsTeam() {
				t.Errorf("choice %s names a person or a group", c.Name)
			}
		}
		if len(got.Choices) < len(all) {
			t.Errorf("%d choices for %d scored subjects", len(got.Choices), len(all))
		}
	}
}

// samplePeople returns a handle on the sample company the app bundles, the large simulated
// company, and every person People lists for it.
func samplePeople(t *testing.T) (*Handle, []personRow) {
	t.Helper()
	ix, err := simorg.BuildBigIndex(t.TempDir())
	if err != nil {
		t.Fatalf("simorg.BuildBigIndex: %v", err)
	}
	dir := t.TempDir()
	if err := engine.NewStore(engine.Dir(dir), nil).SaveIndex(ix); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	raw, err := h.People(0)
	if err != nil {
		t.Fatalf("People: %v", err)
	}
	var v peopleView
	decodeStrict(t, raw, &v)
	return h, v.People
}

// subjectsOnRecord maps each person to the subjects whose Subject answer lists them, in name order.
func subjectsOnRecord(t *testing.T, h *Handle) map[string][]string {
	t.Helper()
	out := make(map[string][]string)
	for _, tr := range resolve.Risk(h.current().eng.Index(), 0) {
		raw, err := h.Subject(tr.Topic)
		if err != nil {
			t.Fatalf("Subject %s: %v", tr.Topic, err)
		}
		var v subjectView
		decodeStrict(t, raw, &v)
		for _, p := range v.People {
			out[p.ID] = append(out[p.ID], v.Subject)
		}
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out
}

// TestHandlePersonReports verifies Person carries the person's team id, which Team opens, and the
// people who report to them by name with no team of record among them, as an empty list for
// someone with no reports.
func TestHandlePersonReports(t *testing.T) {
	t.Parallel()
	h, people := samplePeople(t)
	g := h.current().eng.Index().Graph
	tests := []struct {
		In          string
		WantReports bool
	}{{ // Test 0: The first person by name manages a team and gets their reports.
		In: "andy.bighetti11@example.com", WantReports: true,
	}, { // Test 1: Someone who manages nobody gets an empty list.
		In: "andy.malone75@example.com", WantReports: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			raw, err := h.Person(test.In)
			if err != nil {
				t.Fatalf("Person: %v", err)
			}
			if !strings.Contains(raw, `"reports":[`) {
				t.Errorf("answer has no reports list: %s", raw)
			}
			var got personView
			decodeStrict(t, raw, &got)
			if diff := cmp.Diff(test.WantReports, len(got.Reports) > 0); diff != "" {
				t.Errorf("has reports mismatch (-want +got):\n%s", diff)
			}
		})
	}
	withReports, reports, onRecordWithReports := 0, 0, 0
	for _, row := range people {
		raw, err := h.Person(row.ID)
		if err != nil {
			t.Fatalf("Person %s: %v", row.ID, err)
		}
		var got personView
		decodeStrict(t, raw, &got)
		var want, names []string
		for id, p := range g.People {
			if !id.IsTeam() && string(p.ManagerID) == row.ID {
				want = append(want, string(id))
			}
		}
		var gotIDs []string
		for _, r := range got.Reports {
			gotIDs, names = append(gotIDs, r.ID), append(names, r.Name)
			if model.ID(r.ID).IsTeam() {
				t.Errorf("%s: team %s is among the reports", row.ID, r.ID)
			}
		}
		if diff := cmp.Diff(want, gotIDs, cmpopts.EquateEmpty(),
			cmpopts.SortSlices(func(a, b string) bool { return a < b })); diff != "" {
			t.Errorf("%s: reports differ from the org chart (-want +got):\n%s", row.ID, diff)
		}
		if !byName(names) {
			t.Errorf("%s: reports are not in name order: %v", row.ID, names)
		}
		if len(got.Reports) > 0 {
			withReports++
			reports += len(got.Reports)
			if row.OnRecord {
				onRecordWithReports++
			}
		}
		if got.Team == "" {
			if got.TeamID != "" {
				t.Errorf("%s: team id %s with no team name", row.ID, got.TeamID)
			}
			continue
		}
		teamRaw, err := h.Team(got.TeamID)
		if err != nil {
			t.Fatalf("%s: Team %q: %v", row.ID, got.TeamID, err)
		}
		var team teamView
		decodeStrict(t, teamRaw, &team)
		if team.Name != got.Team {
			t.Errorf("%s: team id opens %q, profile names %q", row.ID, team.Name, got.Team)
		}
	}
	t.Logf("%d of %d sample people have %d reports between them", withReports, len(people), reports)
	if onRecordWithReports > 0 {
		t.Logf("%d of them are on record for a subject", onRecordWithReports)
	}
	if withReports == 0 {
		t.Error("no sample person has reports")
	}
}

// TestDepartureHoldsEverySubject verifies, for every person on the sample company, that the
// subjects Departure names under Sole, Top, and also are exactly the subjects whose Subject
// answer lists the person, each said once.
func TestDepartureHoldsEverySubject(t *testing.T) {
	t.Parallel()
	h, people := samplePeople(t)
	held := subjectsOnRecord(t, h)
	for _, row := range people {
		raw, err := h.Departure(row.ID)
		if err != nil {
			t.Fatalf("Departure %s: %v", row.ID, err)
		}
		var got departureView
		decodeStrict(t, raw, &got)
		said := slices.Concat(got.Sole, got.Top)
		for _, s := range got.Also {
			said = append(said, s.Subject)
			if slices.ContainsFunc(s.AlsoOnRecord, func(p resolve.CoverPerson) bool { return p.ID == row.ID }) {
				t.Errorf("%s: %s lists the person among the others", row.ID, s.Subject)
			}
		}
		slices.Sort(said)
		if dup := len(said) - len(slices.Compact(slices.Clone(said))); dup > 0 {
			t.Errorf("%s: %d subjects said twice: %v", row.ID, dup, said)
		}
		if diff := cmp.Diff(held[row.ID], said, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("%s: subjects differ from the subject answers (-want +got):\n%s", row.ID, diff)
		}
	}
}

// TestPeopleOnRecord verifies People marks exactly the people some subject answer lists, and
// leaves the mark out for everyone else.
func TestPeopleOnRecord(t *testing.T) {
	t.Parallel()
	h, people := samplePeople(t)
	held := subjectsOnRecord(t, h)
	marked := 0
	for _, row := range people {
		if row.OnRecord {
			marked++
		}
		if diff := cmp.Diff(len(held[row.ID]) > 0, row.OnRecord); diff != "" {
			t.Errorf("%s: on record mismatch (-want +got):\n%s", row.ID, diff)
		}
	}
	t.Logf("%d of %d sample people are on record", marked, len(people))
	if diff := cmp.Diff(204, marked); diff != "" {
		t.Errorf("people on record mismatch (-want +got):\n%s", diff)
	}
	raw, err := h.People(0)
	if err != nil {
		t.Fatalf("People: %v", err)
	}
	if strings.Contains(raw, `"onRecord":false`) {
		t.Error("People writes the mark for someone not on record")
	}
}

// lockedSecrets is a Secrets backed by a map behind a lock, standing in for the host Keychain
// where a source may store a renewed sign-in while another read runs.
type lockedSecrets struct {
	// mu guards values and failSet.
	mu sync.Mutex
	// values are the stored secrets by name.
	values map[string]string
	// failSet is the error every Set returns, nil to store.
	failSet error
}

// newLockedSecrets returns a lockedSecrets holding values.
func newLockedSecrets(values map[string]string) *lockedSecrets {
	return &lockedSecrets{values: maps.Clone(values)}
}

// Get returns the value stored under name.
func (s *lockedSecrets) Get(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[name]
}

// Set stores value under name, or returns failSet.
func (s *lockedSecrets) Set(name, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSet != nil {
		return s.failSet
	}
	s.values[name] = value
	return nil
}

// snapshot returns a copy of the stored secrets.
func (s *lockedSecrets) snapshot() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.values)
}

// testTeamsGraph returns a fake Microsoft sign-in and Graph host for tenant-1 and client-1 with
// one team, one channel, and a thread between two people, and starts it.
func testTeamsGraph(t *testing.T) (*fakeapi.Graph, string) {
	t.Helper()
	ago := func(d time.Duration) time.Time { return time.Now().UTC().Add(-d).Truncate(time.Second) }
	fake := &fakeapi.Graph{
		Tenant: "tenant-1", ClientID: "client-1",
		Users: []fakeapi.GraphUser{
			{ID: "u1", DisplayName: "Ada Lane", Mail: "ada@example.com", UserPrincipalName: "ada@example.com"},
			{ID: "u2", DisplayName: "Bo Reyes", Mail: "bo@example.com", UserPrincipalName: "bo@example.com"},
		},
		Teams: []fakeapi.GraphTeam{{ID: "team-pay", DisplayName: "Payments", Channels: []fakeapi.GraphChannel{{
			ID: "c-general", DisplayName: "General", Description: "Card settlement",
			Messages: []fakeapi.GraphMessage{{
				ID: "r1", Created: ago(48 * time.Hour), FromUserID: "u1", Subject: "Ledger cutover",
				HTML: "<p>The <b>ledger</b> cutover is Friday</p>",
				Replies: []fakeapi.GraphMessage{
					{ID: "x1", Created: ago(47 * time.Hour), FromUserID: "u2", HTML: "Reconciliation job is ready"},
				},
			}},
		}}}},
	}
	srv := fake.Server()
	t.Cleanup(srv.Close)
	return fake, srv.URL
}

// signInPage stands in for the browser on Microsoft's sign-in page: it loads authURL, which the
// fake approves at once, and returns the address the page sends the browser back to.
func signInPage(t *testing.T, authURL string) string {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, authURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("load the sign-in page: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("sign-in page status = %d, want %d", resp.StatusCode, http.StatusFound)
	}
	return resp.Header.Get("Location")
}

// TestTeamsSignInFinish verifies a sign-in the app starts and finishes stores the tenant, the
// client id, and a working refresh token through the host's Secrets and nothing else, writes one
// teams run to the host log at the host's clock, and cannot be finished a second time.
func TestTeamsSignInFinish(t *testing.T) {
	t.Parallel()
	fake, authority := testTeamsGraph(t)
	dir := filepath.Join(t.TempDir(), "data")
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	secrets := newLockedSecrets(map[string]string{engine.TeamsAuthorityEnv: authority})
	h.SetSecrets(secrets)
	authURL, err := h.TeamsSignInStart(" tenant-1 ", "client-1")
	if err != nil {
		t.Fatalf("TeamsSignInStart: %v", err)
	}
	q := mustQuery(t, authURL)
	if diff := cmp.Diff(TeamsRedirect, q.Get("redirect_uri")); diff != "" {
		t.Errorf("redirect mismatch (-want +got):\n%s", diff)
	}
	if !strings.HasPrefix(authURL, authority+"/tenant-1/oauth2/v2.0/authorize?") {
		t.Errorf("authorize URL = %s, want the tenant's authorize endpoint at the fake", authURL)
	}
	if got := fake.Calls("/token"); got != 0 {
		t.Errorf("starting the sign-in reached the token endpoint %d times", got)
	}
	back := signInPage(t, authURL)
	now := time.Date(2026, 12, 7, 18, 30, 0, 0, time.UTC)
	if err := h.TeamsSignInFinish(back, now.Unix()); err != nil {
		t.Fatalf("TeamsSignInFinish: %v", err)
	}
	got := secrets.snapshot()
	refresh := got[engine.TeamsRefreshTokenEnv]
	want := map[string]string{
		engine.TeamsAuthorityEnv: authority, engine.TeamsTenantEnv: "tenant-1",
		engine.TeamsClientIDEnv: "client-1", engine.TeamsRefreshTokenEnv: refresh,
	}
	if diff := cmp.Diff(want, got); diff != "" || !strings.HasPrefix(refresh, "refresh-") {
		t.Errorf("stored secrets mismatch (-want +got):\n%s", diff)
	}
	s, err := graph.NewSignIn("tenant-1", "client-1", graph.WithAuthority(authority))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(context.Background(), refresh); err != nil {
		t.Errorf("the stored sign-in does not work: %v", err)
	}
	log, err := h.store.LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	wantRuns := []engine.HostRun{{Source: "teams", At: now, Hosts: []engine.HostContact{{Host: "127.0.0.1"}}}}
	if diff := cmp.Diff(wantRuns, log.Runs); diff != "" {
		t.Errorf("host log mismatch (-want +got):\n%s", diff)
	}
	if err := h.TeamsSignInFinish(back, now.Unix()); !errors.Is(err, graph.ErrSignIn) {
		t.Errorf("a second finish = %v, want %v", err, graph.ErrSignIn)
	}
	if got := fake.Calls("/token"); got != 2 {
		t.Errorf("token calls = %d, want the exchange and the check's refresh only", got)
	}
}

// mustQuery returns the query of raw.
func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return u.Query()
}

// TestTeamsSignInFinishRejectsState verifies an answer the app did not ask for is refused before
// any code exchange: another state, no state, an address that is not the app's, a finish with no
// start, and an answer with no code. Microsoft's own refusal comes back with its code. Nothing is
// stored and the host log stays empty.
func TestTeamsSignInFinishRejectsState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Start    bool
		Answer   func(back url.Values) string
		WantText string
		Want     error
	}{{ // Test 0: Another state.
		Start: true, WantText: "The Teams sign-in did not finish: the answer did not carry this sign-in's state",
		Answer: func(back url.Values) string {
			back.Set("state", "forged")
			return TeamsRedirect + "?" + back.Encode()
		},
		Want: graph.ErrSignIn,
	}, { // Test 1: No state.
		Start: true, WantText: "The Teams sign-in did not finish: the answer did not carry this sign-in's state",
		Answer: func(back url.Values) string {
			back.Del("state")
			return TeamsRedirect + "?" + back.Encode()
		},
		Want: graph.ErrSignIn,
	}, { // Test 2: Microsoft's refusal under the right state.
		Start: true, WantText: "Microsoft refused the Teams sign-in (access_denied AADSTS65004)",
		Answer: func(back url.Values) string {
			back.Del("code")
			back.Set("error", "access_denied")
			back.Set("error_description", "AADSTS65004: User declined to consent. Trace ID: 1")
			return TeamsRedirect + "?" + back.Encode()
		},
		Want: graph.ErrSignIn,
	}, { // Test 3: A refusal under another state is a wrong state.
		Start: true, WantText: "The Teams sign-in did not finish: the answer did not carry this sign-in's state",
		Answer: func(back url.Values) string {
			return TeamsRedirect + "?" + url.Values{"state": {"forged"}, "error": {"access_denied"}}.Encode()
		},
		Want: graph.ErrSignIn,
	}, { // Test 4: The right answer at another address.
		Start: true, WantText: "The Teams sign-in did not finish: the answer did not come back to WhoToAsk",
		Answer: func(back url.Values) string { return "https://evil.example/auth?" + back.Encode() },
		Want:   graph.ErrSignIn,
	}, { // Test 5: The right state and no code.
		Start: true, WantText: "The Teams sign-in did not finish: the answer carried no code",
		Answer: func(back url.Values) string {
			back.Del("code")
			return TeamsRedirect + "?" + back.Encode()
		},
		Want: graph.ErrSignIn,
	}, { // Test 6: No sign-in was started.
		WantText: "The Teams sign-in did not finish: no sign-in was waiting, so sign in again",
		Answer:   func(url.Values) string { return TeamsRedirect + "?code=c&state=s" },
		Want:     graph.ErrSignIn,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake, authority := testTeamsGraph(t)
			h, err := Open(filepath.Join(t.TempDir(), "data"), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			secrets := newLockedSecrets(map[string]string{engine.TeamsAuthorityEnv: authority})
			h.SetSecrets(secrets)
			back := url.Values{}
			if test.Start {
				authURL, err := h.TeamsSignInStart("tenant-1", "client-1")
				if err != nil {
					t.Fatalf("TeamsSignInStart: %v", err)
				}
				back = mustQuery(t, signInPage(t, authURL))
			}
			err = h.TeamsSignInFinish(test.Answer(back), time.Now().Unix())
			if !errors.Is(err, test.Want) {
				t.Fatalf("TeamsSignInFinish = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantText, sentence(err)); diff != "" {
				t.Errorf("sentence mismatch (-want +got):\n%s", diff)
			}
			if got := fake.Calls("/token"); got != 0 {
				t.Errorf("a refused answer reached the token endpoint %d times", got)
			}
			want := map[string]string{engine.TeamsAuthorityEnv: authority}
			if diff := cmp.Diff(want, secrets.snapshot()); diff != "" {
				t.Errorf("stored secrets mismatch (-want +got):\n%s", diff)
			}
			if _, err := os.Stat(h.store.Dir().Hosts()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused answer wrote a host log: %v", err)
			}
		})
	}
}

// sentence returns err as the app shows it: without the core: lead, capitalized.
func sentence(err error) string {
	text := strings.TrimPrefix(err.Error(), "core: ")
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// TestTeamsSignInExchangeRefused verifies a code Microsoft will not trade, here for want of an
// admin's consent, names Microsoft's code, stores nothing, and still writes the teams run to the
// host log, since the request was sent.
func TestTeamsSignInExchangeRefused(t *testing.T) {
	t.Parallel()
	fake, authority := testTeamsGraph(t)
	fake.NoAdminConsent = true
	h, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	secrets := newLockedSecrets(map[string]string{engine.TeamsAuthorityEnv: authority})
	h.SetSecrets(secrets)
	authURL, err := h.TeamsSignInStart("tenant-1", "client-1")
	if err != nil {
		t.Fatalf("TeamsSignInStart: %v", err)
	}
	now := time.Date(2026, 12, 7, 18, 30, 0, 0, time.UTC)
	err = h.TeamsSignInFinish(signInPage(t, authURL), now.Unix())
	if !errors.Is(err, graph.ErrSignIn) {
		t.Fatalf("TeamsSignInFinish = %v, want %v", err, graph.ErrSignIn)
	}
	if diff := cmp.Diff("Microsoft refused the Teams sign-in (invalid_grant AADSTS65001)", sentence(err)); diff != "" {
		t.Errorf("sentence mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{engine.TeamsAuthorityEnv: authority}, secrets.snapshot()); diff != "" {
		t.Errorf("stored secrets mismatch (-want +got):\n%s", diff)
	}
	log, err := h.store.LoadHosts()
	if err != nil {
		t.Fatalf("LoadHosts: %v", err)
	}
	wantRuns := []engine.HostRun{{Source: "teams", At: now, Hosts: []engine.HostContact{{Host: "127.0.0.1", Failed: true}}}}
	if diff := cmp.Diff(wantRuns, log.Runs); diff != "" {
		t.Errorf("host log mismatch (-want +got):\n%s", diff)
	}
}

// TestTeamsSignInStartRefuses verifies a tenant or client id that could rewrite the sign-in
// address, and a handle not opened, are refused with nothing waiting to finish.
func TestTeamsSignInStartRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Open     bool
		Tenant   string
		ClientID string
		Want     error
	}{{ // Test 0: A tenant carrying a path.
		Open: true, Tenant: "tenant-1/../evil", ClientID: "client-1", Want: graph.ErrSignIn,
	}, { // Test 1: No client id.
		Open: true, Tenant: "tenant-1", ClientID: " ", Want: graph.ErrSignIn,
	}, { // Test 2: A handle Swift built directly.
		Tenant: "tenant-1", ClientID: "client-1", Want: errNotOpen,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h := &Handle{}
			if test.Open {
				var err error
				if h, err = Open(filepath.Join(t.TempDir(), "data"), ""); err != nil {
					t.Fatalf("Open: %v", err)
				}
			}
			out, err := h.TeamsSignInStart(test.Tenant, test.ClientID)
			if !errors.Is(err, test.Want) || out != "" {
				t.Errorf("TeamsSignInStart = %q, %v; want no address and %v", out, err, test.Want)
			}
			if h.signIn != nil {
				t.Error("a refused start left a sign-in waiting")
			}
		})
	}
}

// TestTeamsIndexStoresRenewedSignIn verifies an app index of Microsoft Teams stores the refresh
// token Microsoft renewed through the host's Secrets, so the next run starts from the new one,
// and that a Secrets refusing the write does not fail the index.
func TestTeamsIndexStoresRenewedSignIn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		FailSet   error
		WantSaved bool
	}{{ // Test 0: The renewed token is stored.
		WantSaved: true,
	}, { // Test 1: A refused write leaves the old token and the index still runs.
		FailSet: errors.New("keychain says no"),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			_, authority := testTeamsGraph(t)
			h, err := Open(filepath.Join(t.TempDir(), "data"), "")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			secrets := newLockedSecrets(map[string]string{
				engine.TeamsAuthorityEnv: authority, engine.GraphURLEnv: authority,
			})
			h.SetSecrets(secrets)
			authURL, err := h.TeamsSignInStart("tenant-1", "client-1")
			if err != nil {
				t.Fatalf("TeamsSignInStart: %v", err)
			}
			now := time.Now()
			if err := h.TeamsSignInFinish(signInPage(t, authURL), now.Unix()); err != nil {
				t.Fatalf("TeamsSignInFinish: %v", err)
			}
			first := secrets.Get(engine.TeamsRefreshTokenEnv)
			secrets.mu.Lock()
			secrets.failSet = test.FailSet
			secrets.mu.Unlock()
			raw, err := h.Index("teams", "", now.Unix(), false)
			if err != nil {
				t.Fatalf("Index: %v", err)
			}
			if !strings.Contains(raw, `"source":"teams"`) {
				t.Errorf("Index = %s, want a teams answer", raw)
			}
			renewed := secrets.Get(engine.TeamsRefreshTokenEnv)
			if (renewed != first) != test.WantSaved {
				t.Errorf("refresh token went from %q to %q, want stored %t", first, renewed, test.WantSaved)
			}
		})
	}
}

func TestTeamsRedirected(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult bool
	}{{ // Test 0: The address as registered.
		In: TeamsRedirect + "?code=c&state=s", WantResult: true,
	}, { // Test 1: The address as Microsoft sends it, with a slash.
		In: TeamsRedirect + "/?code=c&state=s", WantResult: true,
	}, { // Test 2: The scheme and host in capitals.
		In: "MSAUTH.com.dcadolph.whotoask://AUTH/?code=c", WantResult: true,
	}, { // Test 3: Another path.
		In: TeamsRedirect + "/other?code=c", WantResult: false,
	}, { // Test 4: Another host.
		In: "msauth.com.dcadolph.whotoask://evil?code=c", WantResult: false,
	}, { // Test 5: Another scheme.
		In: "https://auth/?code=c", WantResult: false,
	}, { // Test 6: A port.
		In: "msauth.com.dcadolph.whotoask://auth:80/?code=c", WantResult: false,
	}, { // Test 7: A user.
		In: "msauth.com.dcadolph.whotoask://x@auth/?code=c", WantResult: false,
	}, { // Test 8: Two slashes.
		In: TeamsRedirect + "//?code=c", WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			back, err := url.Parse(test.In)
			if err != nil {
				t.Fatalf("url.Parse: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, teamsRedirected(back)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
