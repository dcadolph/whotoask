package connector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/model"
)

// authorsOf returns the person records in recs, leaving out the subject
// records a walk also returns.
func authorsOf(recs []Record) []Record {
	var out []Record
	for _, r := range recs {
		if r.Kind == KindPerson {
			out = append(out, r)
		}
	}
	return out
}

// topicFolders returns the folders each subject record in recs carries, by
// subject, leaving out subjects that carry none.
func topicFolders(recs []Record) map[string][]string {
	out := make(map[string][]string)
	for _, r := range recs {
		if r.Kind == KindTopic && len(r.Folders) > 0 {
			out[r.Name] = r.Folders
		}
	}
	return out
}

// TestGitRecordsSubjectFolders checks the git walk records, per subject, the
// folders whose own whole name stated it.
func TestGitRecordsSubjectFolders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult map[string][]string
		Paths      []string
	}{{ // Test 0: A nested path records every folder along it under its own name.
		Paths: []string{"services/payments/refunds/api.go"},
		WantResult: map[string][]string{
			"services": {"services"},
			"payments": {"services/payments"},
			"refunds":  {"services/payments/refunds"},
		},
	}, { // Test 1: A compound folder records its whole name only, not the words in it.
		Paths: []string{"integrations/data_grand_lyon/sensor.py"},
		WantResult: map[string][]string{
			"integrations": {"integrations"}, "data_grand_lyon": {"integrations/data_grand_lyon"},
		},
	}, { // Test 2: A hidden folder records nothing, and the folder beneath it keeps its path.
		Paths:      []string{".github/workflows/ci.yml"},
		WantResult: map[string][]string{"workflows": {".github/workflows"}},
	}, { // Test 3: A file at the root sits in no folder.
		Paths:      []string{"Makefile"},
		WantResult: map[string][]string{},
	}, { // Test 4: One subject stated by two folders records both.
		Paths: []string{"services/ledger/post.go", "legacy/ledger/post.go"},
		WantResult: map[string][]string{
			"services": {"services"}, "legacy": {"legacy"},
			"ledger": {"legacy/ledger", "services/ledger"},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			runGit(t, dir, nil, "init", "-q", "-b", "main")
			for i, p := range test.Paths {
				writeRepoFile(t, dir, p, "package "+p+"\n")
				runGit(t, dir, nil, "add", p)
				date := fmt.Sprintf("2026-01-%02dT10:00:00Z", i+2)
				runGit(t, dir, authorEnv("Alice Doe", "alice@corp.com", date), "commit", "-q", "-m", "work")
			}
			g := NewGitHistory(GitOptions{Paths: []string{dir}, SinceDays: 36500})
			recs, err := g.Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, topicFolders(recs), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("folders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCodeOwnersRecordsSubjectFolders checks the folders a CODEOWNERS file
// owns are recorded under the subjects they state, beside the owner records.
func TestCodeOwnersRecordsSubjectFolders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult map[string][]string
		WantOwners int
		In         string
	}{{ // Test 0: A directory, a file in a folder, a glob, and a hidden folder.
		In: "/services/payments/   @jane\n" +
			"/services/ledger/README.md @kim\n" +
			"*.tf @kim\n" +
			"/.github/workflows/ @ops\n" +
			"web/**/api @jane\n",
		WantOwners: 3,
		WantResult: map[string][]string{
			"services":  {"services"},
			"payments":  {"services/payments"},
			"ledger":    {"services/ledger"},
			"workflows": {".github/workflows"},
			"web":       {"web"},
		},
	}, { // Test 1: A pattern with no owner records nothing.
		In:         "/services/payments/\n/billing/ @jane\n",
		WantOwners: 1,
		WantResult: map[string][]string{"billing": {"billing"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "CODEOWNERS")
			if err := os.WriteFile(path, []byte(test.In), 0o600); err != nil {
				t.Fatal(err)
			}
			recs, err := NewCodeOwners(path).Fetch(context.Background())
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			owners := 0
			for _, r := range recs {
				if r.Kind == KindPerson {
					owners++
				}
				if r.Kind == KindTopic && r.Source != "codeowners" {
					t.Errorf("subject record %q has source %q, want codeowners", r.Name, r.Source)
				}
			}
			if owners != test.WantOwners {
				t.Errorf("owner records = %d, want %d", owners, test.WantOwners)
			}
			if diff := cmp.Diff(test.WantResult, topicFolders(recs), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("folders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSubjectFoldersCapKeepsShallowest checks a subject stated by more folders
// than the cap keeps the shallowest, and that the workers of a walk combine
// what each of them recorded.
func TestSubjectFoldersCapKeepsShallowest(t *testing.T) {
	t.Parallel()
	a, b := newTogether(), newTogether()
	var shallow, deep []string
	for i := range 200 {
		shallow = append(shallow, fmt.Sprintf("svc%03d/handlers", i))
		a.noteFolders(shallow[i])
	}
	for i := range 100 {
		deep = append(deep, fmt.Sprintf("apps/svc%03d/handlers", i))
		b.noteFolders(deep[i])
	}
	a.absorb(b)
	got := topicFolders(a.records("git"))["handlers"]
	want := append(slices.Clone(shallow), deep[:model.MaxFolders-len(shallow)]...)
	slices.Sort(want)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("folders mismatch (-want +got):\n%s", diff)
	}
}
