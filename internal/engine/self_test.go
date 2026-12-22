package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/vault"
)

// selfAt is the clock every self test reads.
var selfAt = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Not modified, simplifies testing.

// newSelfIndex returns an index of Jane, joined to her GitHub handle, Ann, and a
// CODEOWNERS team.
func newSelfIndex() *index.Index {
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "git", Name: "Jane Roe", Email: "jane@x.com", Topics: []string{"billing"}},
		{Kind: connector.KindPerson, Source: "github", PersonID: "github:jroe", Name: "Jane Roe",
			Email: "jane@x.com", Topics: []string{"billing"}},
		{Kind: connector.KindPerson, Source: "git", Name: "Ann Lee", Email: "ann@x.com", Topics: []string{"ledger"}},
		{Kind: connector.KindPerson, Source: "codeowners", Weight: 1, Name: "@acme/pay",
			PersonID: "codeowners:acme/pay", Topics: []string{"billing"}},
	})
	ix.AutoJoin()
	ix.Canonicalize()
	return ix
}

// TestSelfTie verifies who the user is, read from every answer against the index.
func TestSelfTie(t *testing.T) {
	t.Parallel()
	early, late := selfAt, selfAt.Add(time.Hour)
	tests := []struct {
		Record  *SelfRecord
		WantTie SelfTie
	}{{  // Test 0: No record ties nothing.
	}, { // Test 1: One sign-in ties its person, read through the joins.
		Record:  &SelfRecord{Sources: map[string]SelfEntry{"github": {Person: "github:jroe", At: early}}},
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"github"}, At: early},
	}, { // Test 2: Two sign-ins naming one person both show, with the newer time.
		Record: &SelfRecord{Sources: map[string]SelfEntry{
			"jira": {Person: "jane@x.com", At: late}, "github": {Person: "github:jroe", At: early},
		}},
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"github", "jira"}, At: late},
	}, { // Test 3: Two sign-ins naming two people tie nothing and say which.
		Record: &SelfRecord{Sources: map[string]SelfEntry{
			"jira": {Person: "ann@x.com", At: late}, "github": {Person: "jane@x.com", At: early},
		}},
		WantTie: SelfTie{Conflict: []string{"github", "jira"}},
	}, { // Test 4: A hand pick ties the record when no sign-in names anyone.
		Record:  &SelfRecord{Picked: &SelfEntry{Person: "ann@x.com", At: early}},
		WantTie: SelfTie{Person: "ann@x.com", Via: []string{SelfPicked}, At: early},
	}, { // Test 5: A sign-in wins over a pick made before it.
		Record: &SelfRecord{
			Sources: map[string]SelfEntry{"jira": {Person: "jane@x.com", At: late}},
			Picked:  &SelfEntry{Person: "ann@x.com", At: early},
		},
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"jira"}, At: late},
	}, { // Test 6: Answers naming someone gone from the index, or a team, count for nothing.
		Record: &SelfRecord{
			Sources: map[string]SelfEntry{"jira": {Person: "gone@x.com", At: late}},
			Picked:  &SelfEntry{Person: "codeowners:acme/pay", At: early},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := test.Record.Tie(newSelfIndex())
			if diff := cmp.Diff(test.WantTie, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("tie mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestClaimSelf verifies a hand pick is taken once, only while no sign-in names
// anyone, only for a person in the index, and never on sample data.
func TestClaimSelf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Want    error
		Before  *SelfRecord
		Sample  bool
		Pick    string
		WantTie SelfTie
	}{{ // Test 0: A first pick with no sign-in ties the record.
		Pick: "ann@x.com", WantTie: SelfTie{Person: "ann@x.com", Via: []string{SelfPicked}, At: selfAt},
	}, { // Test 1: A pick is refused once a sign-in ties a record, which stays.
		Before: &SelfRecord{Sources: map[string]SelfEntry{"github": {Person: "github:jroe", At: selfAt}}},
		Pick:   "ann@x.com", Want: ErrSelfTied,
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{"github"}, At: selfAt},
	}, { // Test 2: A pick is refused while sign-ins disagree.
		Before: &SelfRecord{Sources: map[string]SelfEntry{
			"github": {Person: "github:jroe", At: selfAt}, "jira": {Person: "ann@x.com", At: selfAt},
		}},
		Pick: "ann@x.com", Want: ErrSelfTied, WantTie: SelfTie{Conflict: []string{"github", "jira"}},
	}, { // Test 3: A second pick is refused and the first stays.
		Before: &SelfRecord{Picked: &SelfEntry{Person: "jane@x.com", At: selfAt}},
		Pick:   "ann@x.com", Want: ErrSelfPicked,
		WantTie: SelfTie{Person: "jane@x.com", Via: []string{SelfPicked}, At: selfAt},
	}, { // Test 4: A team of record is not a person to pick.
		Pick: "codeowners:acme/pay", Want: ErrBadArgs,
	}, { // Test 5: Somebody not in the index is not a person to pick.
		Pick: "nobody@x.com", Want: ErrBadArgs,
	}, { // Test 6: Sample data refuses the pick.
		Sample: true, Pick: "ann@x.com", Want: ErrSample,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			st := NewStore(Dir(t.TempDir()), nil)
			if test.Sample {
				if err := st.SaveSample(selfAt); err != nil {
					t.Fatalf("SaveSample: %v", err)
				}
			}
			if test.Before != nil {
				if err := st.SaveSelf(test.Before); err != nil {
					t.Fatalf("SaveSelf: %v", err)
				}
			}
			ix := newSelfIndex()
			if err := st.ClaimSelf(ix, test.Pick, selfAt); !errors.Is(err, test.Want) {
				t.Fatalf("ClaimSelf error = %v, want %v", err, test.Want)
			}
			r, err := st.LoadSelf()
			if err != nil {
				t.Fatalf("LoadSelf: %v", err)
			}
			if diff := cmp.Diff(test.WantTie, r.Tie(ix), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("tie mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestOwnRecord verifies the one identity recall and near answer for: a sign-in or a pick
// ties it, and with nothing tied, or sign-ins in conflict, the error says how to tie one.
func TestOwnRecord(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Rec         *SelfRecord
		WantPerson  model.ID
		Want        error
		WantErrText string
	}{{ // Test 0: A sign-in ties the record.
		Rec:        &SelfRecord{Sources: map[string]SelfEntry{"github": {Person: "jane@x.com", At: selfAt}}},
		WantPerson: newSelfIndex().Canonical("jane@x.com"),
	}, { // Test 1: A pick ties it when no sign-in names anyone.
		Rec:        &SelfRecord{Picked: &SelfEntry{Person: "ann@x.com", At: selfAt}},
		WantPerson: newSelfIndex().Canonical("ann@x.com"),
	}, { // Test 2: Nothing tied says how to tie one.
		Rec: &SelfRecord{}, Want: ErrNoIdentity, WantErrText: "index GitHub, Jira, or Confluence",
	}, { // Test 3: Sign-ins naming two people tie nothing.
		Rec: &SelfRecord{Sources: map[string]SelfEntry{
			"github": {Person: "jane@x.com", At: selfAt}, "jira": {Person: "ann@x.com", At: selfAt},
		}},
		Want: ErrNoIdentity, WantErrText: "your sign-ins to github and jira name different people",
	}, { // Test 4: A sign-in naming someone no longer indexed ties nothing.
		Rec:  &SelfRecord{Sources: map[string]SelfEntry{"github": {Person: "gone@x.com", At: selfAt}}},
		Want: ErrNoIdentity,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			st := NewStore(Dir(t.TempDir()), nil)
			if err := st.SaveSelf(test.Rec); err != nil {
				t.Fatalf("SaveSelf: %v", err)
			}
			got, err := st.OwnRecord(newSelfIndex())
			if !errors.Is(err, test.Want) {
				t.Fatalf("OwnRecord error = %v, want %v", err, test.Want)
			}
			if err != nil && !strings.Contains(err.Error(), test.WantErrText) {
				t.Errorf("OwnRecord error = %q, want it to say %q", err, test.WantErrText)
			}
			if diff := cmp.Diff(test.WantPerson, got); diff != "" {
				t.Errorf("person mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSelfFile verifies the record round-trips plain and sealed, holds nobody in
// the clear when sealed, refuses a sealed file without the key, re-seals on a key
// change, and is among the files a wipe takes.
func TestSelfFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Codec   vault.Codec
		Rewrite vault.Codec
		Rekey   bool
	}{{  // Test 0: Plain round trip.
	}, { // Test 1: Sealed round trip.
		Codec: testKeyCipher(t),
	}, { // Test 2: A key change seals a plain record.
		Rekey: true, Rewrite: testKeyCipher(t),
	}, { // Test 3: A key change opens a sealed record.
		Codec: testKeyCipher(t), Rekey: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			st := NewStore(dir, test.Codec)
			want := &SelfRecord{
				Sources: map[string]SelfEntry{"jira": {Person: "jane@x.com", At: selfAt}},
				Picked:  &SelfEntry{Person: "ann@x.com", At: selfAt},
			}
			if err := st.SaveSelf(want); err != nil {
				t.Fatalf("SaveSelf: %v", err)
			}
			final := st
			if test.Rekey {
				if err := st.RewriteSelf(test.Rewrite); err != nil {
					t.Fatalf("RewriteSelf: %v", err)
				}
				final = NewStore(dir, test.Rewrite)
			}
			raw, err := os.ReadFile(dir.Self())
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if sealed := final.Codec() != nil; sealed == bytes.Contains(raw, []byte("jane")) {
				t.Errorf("sealed = %v, but the file holds the person in the clear = %v", sealed, !sealed)
			}
			if final.Codec() != nil {
				if _, err := NewStore(dir, nil).LoadSelf(); !errors.Is(err, vault.ErrEncrypted) {
					t.Errorf("a sealed record opened with no key: %v", err)
				}
			}
			got, err := final.LoadSelf()
			if err != nil {
				t.Fatalf("LoadSelf: %v", err)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("record mismatch (-want +got):\n%s", diff)
			}
			files, err := PlanWipe(dir)
			if err != nil {
				t.Fatalf("PlanWipe: %v", err)
			}
			if err := Wipe(dir, files); err != nil {
				t.Fatalf("Wipe: %v", err)
			}
			if _, err := os.Stat(dir.Self()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a wipe left the own record behind: %v", err)
			}
		})
	}
}

// TestForgetSelf verifies a purge drops every answer naming the purged person
// and leaves the rest.
func TestForgetSelf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Before   *SelfRecord
		IDs      []model.ID
		WantSelf bool
		WantFile bool
		WantRec  *SelfRecord
	}{{ // Test 0: Answers naming the person go, under any of their identities.
		Before: &SelfRecord{
			Sources: map[string]SelfEntry{
				"github": {Person: "jane@x.com", At: selfAt}, "jira": {Person: "ann@x.com", At: selfAt},
			},
			Picked: &SelfEntry{Person: "Jane@X.com", At: selfAt},
		},
		IDs: []model.ID{"github:jroe", "jane@x.com"}, WantSelf: true, WantFile: true,
		WantRec: &SelfRecord{Sources: map[string]SelfEntry{"jira": {Person: "ann@x.com", At: selfAt}}},
	}, { // Test 1: A purge of somebody else changes nothing.
		Before: &SelfRecord{Picked: &SelfEntry{Person: "ann@x.com", At: selfAt}},
		IDs:    []model.ID{"jane@x.com"}, WantFile: true,
		WantRec: &SelfRecord{Picked: &SelfEntry{Person: "ann@x.com", At: selfAt}},
	}, { // Test 2: With no record, none is created.
		IDs: []model.ID{"jane@x.com"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := Dir(t.TempDir())
			st := NewStore(dir, nil)
			if test.Before != nil {
				if err := st.SaveSelf(test.Before); err != nil {
					t.Fatalf("SaveSelf: %v", err)
				}
			}
			got, err := st.ForgetSelf(test.IDs)
			if err != nil {
				t.Fatalf("ForgetSelf: %v", err)
			}
			if got != test.WantSelf {
				t.Errorf("ForgetSelf = %v, want %v", got, test.WantSelf)
			}
			if _, err := os.Stat(dir.Self()); (err == nil) != test.WantFile {
				t.Fatalf("file exists = %v, want %v", err == nil, test.WantFile)
			}
			if !test.WantFile {
				return
			}
			rec, err := st.LoadSelf()
			if err != nil {
				t.Fatalf("LoadSelf: %v", err)
			}
			if diff := cmp.Diff(test.WantRec, rec, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("record mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// selfJira serves a fake Jira Server site holding one issue assigned to
// assignee and reported by Ann, whose current user is me@x.com, and that
// answers only the bearer
// token good. With failMe set the current-user call alone fails.
func selfJira(t *testing.T, assignee string, failMe bool) string {
	t.Helper()
	fake := &fakeapi.Jira{ServerMode: true, Issues: []fakeapi.JiraIssue{{
		Key: "PAY-1", Summary: "ledger retries", AssigneeEmail: assignee, ReporterEmail: "ann@x.com", ProjectKey: "PAY",
		ProjectName: "Payments", Updated: "2026-06-20T09:30:00.000+0000",
	}}, Me: "me@x.com"}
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
		if failMe && strings.HasSuffix(r.URL.Path, "/myself") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestIndexTiesSelf verifies an index run asks the source whose sign-in it is
// and ties the record that names, against fake servers only. A holder not in
// the index ties nothing, two sources naming two people tie nothing and say so,
// a failed call keeps the earlier answer, and sample data is never tied.
func TestIndexTiesSelf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Before   *SelfRecord
		Assignee string
		FailMe   bool
		Sample   bool
		WantTie  SelfTie
		WantLog  string
	}{{ // Test 0: The sign-in's holder is in the index, so their record is tied.
		Assignee: "me@x.com",
		WantTie:  SelfTie{Person: "jira:me", Via: []string{"jira"}, At: selfAt},
		WantLog:  "your jira sign-in names your own record in the index",
	}, { // Test 1: A holder who is not in the index ties nothing.
		Assignee: "bob@x.com",
	}, { // Test 2: A holder no longer in the index clears the source's earlier answer.
		Before:   &SelfRecord{Sources: map[string]SelfEntry{"jira": {Person: "jira:ann", At: selfAt}}},
		Assignee: "bob@x.com", WantLog: "your jira sign-in names nobody in the index",
	}, { // Test 3: Two sources naming two different people tie nothing and say which.
		Before:   &SelfRecord{Sources: map[string]SelfEntry{"github": {Person: "jira:ann", At: selfAt}}},
		Assignee: "me@x.com", WantTie: SelfTie{Conflict: []string{"github", "jira"}},
	}, { // Test 4: A failed call keeps the earlier answer and the index still builds.
		Before:   &SelfRecord{Sources: map[string]SelfEntry{"jira": {Person: "jira:me", At: selfAt.Add(-time.Hour)}}},
		Assignee: "me@x.com", FailMe: true,
		WantTie: SelfTie{Person: "jira:me", Via: []string{"jira"}, At: selfAt.Add(-time.Hour)},
		WantLog: "warning: jira did not say whose sign-in this is",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			site := selfJira(t, test.Assignee, test.FailMe)
			dir := Dir(t.TempDir())
			st := NewStore(dir, nil)
			if test.Before != nil {
				if err := st.SaveSelf(test.Before); err != nil {
					t.Fatalf("SaveSelf: %v", err)
				}
			}
			var log bytes.Buffer
			x := &Indexer{
				Dir: dir, Log: &log, Now: func() time.Time { return selfAt },
				Creds: func(env string) string {
					if env == JiraTokenEnv {
						return "good"
					}
					return ""
				},
			}
			run, err := IndexFromFlags("jira", []string{"--jira-server", "--jira-url=" + site, "--jira-project", "PAY"})
			if err != nil {
				t.Fatalf("IndexFromFlags: %v", err)
			}
			run.Request.Merge = true
			if err := x.Index(context.Background(), run.Request); err != nil {
				t.Fatalf("Index: %v\n%s", err, log.String())
			}
			ix, err := st.LoadIndex()
			if err != nil {
				t.Fatalf("LoadIndex: %v", err)
			}
			rec, err := st.LoadSelf()
			if err != nil {
				t.Fatalf("LoadSelf: %v", err)
			}
			got := rec.Tie(ix)
			if diff := cmp.Diff(test.WantTie, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("tie mismatch (-want +got):\n%s", diff)
			}
			if !strings.Contains(log.String(), test.WantLog) {
				t.Errorf("log does not say %q:\n%s", test.WantLog, log.String())
			}
			if strings.Contains(log.String(), "me@x.com") || strings.Contains(log.String(), "acct-me") {
				t.Errorf("log names the holder:\n%s", log.String())
			}
		})
	}
}
