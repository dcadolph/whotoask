package index

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/model"
)

// TestTopicsHoldNoCredentials checks a topic that holds a credential is dropped
// from every list it is in, with its date and its ties, and the topics beside
// it stay.
func TestTopicsHoldNoCredentials(t *testing.T) {
	t.Parallel()
	const key, lower = "rotate AKIAIOSFODNN7EXAMPLE", "akiaiosfodnn7example"
	at := time.Now()
	topics := []string{"ledger", key, "ledger", lower}
	given := slices.Clone(topics)
	ix := New()
	ix.Build([]connector.Record{{
		Source: "git", Email: "ann@corp.com", Name: "Ann Lee", Title: "Engineer password=correcthorse",
		Topics: topics, WeakTopics: []string{key, "billing"}, RecentTopics: []string{lower, "ledger"},
		DirectTopics: []string{key, "ledger"}, TopicTimes: connector.TopicTimes{key: at, "ledger": at},
	}, {
		Source: "git", Kind: connector.KindTopic, Name: "ledger",
		Links: []connector.TopicLink{{To: lower, Weight: 1}, {To: "billing", Weight: 1}},
	}, {
		Source: "git", Kind: connector.KindTopic, Name: lower, Folders: []string{"internal/ledger"},
	}})

	recs := ix.SourceRecords("git")
	want := connector.Record{
		Source: "git", Email: "ann@corp.com", Name: "Ann Lee", Title: "Engineer password=[redacted]",
		Topics: []string{"ledger", "ledger"}, WeakTopics: []string{"billing"}, RecentTopics: []string{"ledger"},
		DirectTopics: []string{"ledger"}, TopicTimes: connector.TopicTimes{"ledger": at},
	}
	if diff := cmp.Diff(want, recs[0]); diff != "" {
		t.Errorf("person mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]connector.TopicLink{{To: "billing", Weight: 1}}, recs[1].Links); diff != "" {
		t.Errorf("ties mismatch (-want +got):\n%s", diff)
	}
	if ix.Graph.Topics[topicID(lower)] != nil || len(ix.Search(lower, 5)) != 0 {
		t.Error("the credential became a subject")
	}
	if !slices.Equal(topics, given) {
		t.Error("the caller's topics were written to")
	}
}

// TestRebuildDropsVectorsOfGoneSubjects checks a subject no source holds any
// more takes its vector with it, since the vector is stored under its name.
func TestRebuildDropsVectorsOfGoneSubjects(t *testing.T) {
	t.Parallel()
	ix := New()
	person := connector.Record{Source: "jira", Email: "ann@corp.com", Name: "Ann Lee", Topics: []string{"ledger", "retries"}}
	ix.Build([]connector.Record{person})
	ix.topicVecs = map[model.ID][]float32{topicID("ledger"): {1}, topicID("retries"): {1}}
	person.Topics = []string{"ledger"}
	ix.Add([]connector.Record{person})
	if len(ix.topicVecs) != 1 || ix.topicVecs[topicID("ledger")] == nil {
		t.Errorf("vectors = %v, want only the ledger's", ix.topicVecs)
	}
}
