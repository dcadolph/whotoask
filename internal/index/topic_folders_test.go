package index

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
)

// folderRecord returns a subject record from source carrying folders.
func folderRecord(source, name string, folders ...string) connector.Record {
	return connector.Record{Kind: connector.KindTopic, Source: source, Name: name, Folders: folders}
}

// TestTopicFolders checks the graph records which folders state each subject,
// from every source and across an incremental fold.
func TestTopicFolders(t *testing.T) {
	t.Parallel()
	deep := make([]string, 0, model.MaxFolders+4)
	for i := range model.MaxFolders {
		deep = append(deep, fmt.Sprintf("apps/svc%03d/handlers", i))
	}
	deep = append(deep, "handlers", "web/handlers", "api/handlers", "zz/handlers")
	tests := []struct {
		WantResult []string
		WantTopic  bool
		Subject    string
		In         []connector.Record
		Delta      []connector.Record
	}{{ // Test 0: A subject with folders and no ties still gets its folders, sorted.
		In: []connector.Record{
			folderRecord("git", "refunds", "services/payments/refunds", "legacy/refunds"),
		},
		Subject:    "refunds",
		WantTopic:  true,
		WantResult: []string{"legacy/refunds", "services/payments/refunds"},
	}, { // Test 1: Git and CODEOWNERS folders for one subject are joined without repeats.
		In: []connector.Record{
			folderRecord("git", "payments", "services/payments"),
			folderRecord("codeowners", "payments", "services/payments", "billing/payments"),
		},
		Subject:    "payments",
		WantTopic:  true,
		WantResult: []string{"billing/payments", "services/payments"},
	}, { // Test 2: An incremental read adds the folders of new work to those held.
		In:         []connector.Record{folderRecord("git", "ledger", "services/ledger")},
		Delta:      []connector.Record{folderRecord("git", "ledger", "core/ledger")},
		Subject:    "ledger",
		WantTopic:  true,
		WantResult: []string{"core/ledger", "services/ledger"},
	}, { // Test 3: Past the cap, the shallowest folders are kept.
		In:        []connector.Record{folderRecord("git", "handlers", deep...)},
		Subject:   "handlers",
		WantTopic: true,
		WantResult: append([]string{"api/handlers"}, append(deep[:model.MaxFolders-4],
			"handlers", "web/handlers", "zz/handlers")...),
	}, { // Test 4: A subject record with neither ties nor folders adds no subject.
		In:      []connector.Record{folderRecord("git", "nothing")},
		Subject: "nothing",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			ix := New()
			ix.Build(test.In)
			if len(test.Delta) > 0 {
				ix.MergeIncremental(test.Delta)
			}
			topic := ix.Graph.Topics[model.ID(test.Subject)]
			if (topic != nil) != test.WantTopic {
				t.Fatalf("subject %q in graph = %v, want %v", test.Subject, topic != nil, test.WantTopic)
			}
			if topic == nil {
				return
			}
			if diff := cmp.Diff(test.WantResult, topic.Folders, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("folders mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTopicFoldersSurviveSaveLoad checks the folder record is in the saved
// index a query loads, not only in the source records beside it.
func TestTopicFoldersSurviveSaveLoad(t *testing.T) {
	t.Parallel()
	ix := New()
	ix.Build([]connector.Record{folderRecord("git", "refunds", "services/payments/refunds")})
	path := filepath.Join(t.TempDir(), "index.json")
	if err := ix.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	topic := loaded.Graph.Topics["refunds"]
	if topic == nil {
		t.Fatal("refunds is missing after load")
	}
	if diff := cmp.Diff([]string{"services/payments/refunds"}, topic.Folders); diff != "" {
		t.Errorf("folders mismatch (-want +got):\n%s", diff)
	}
}
