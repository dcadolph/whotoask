package resolve

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
)

// fakeEmbedder maps text to a small vector over a fixed vocabulary.
type fakeEmbedder struct{}

// Embed sets a dimension for each vocabulary word present in text.
func (fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	vocab := []string{"retries", "kafka"}
	t := strings.ToLower(text)
	vec := make([]float32, len(vocab))
	for i, w := range vocab {
		if strings.Contains(t, w) {
			vec[i] = 1
		}
	}
	return vec, nil
}

// embeddedIndex builds an index with embeddings over two people.
func embeddedIndex(t *testing.T) *index.Index {
	t.Helper()
	ix := index.New()
	ix.Build([]connector.Record{
		{Name: "Jane Roe", Email: "jane@x.com", Topics: []string{"retries"}},
		{Name: "Bob Lee", Email: "bob@x.com", Topics: []string{"kafka"}},
	})
	if err := ix.Embed(context.Background(), fakeEmbedder{}); err != nil {
		t.Fatalf("embed: %v", err)
	}
	return ix
}

// TestSemanticResolve verifies the semantic resolver ranks by similarity.
func TestSemanticResolve(t *testing.T) {
	t.Parallel()
	ans, err := NewSemantic(embeddedIndex(t), fakeEmbedder{}).Resolve(context.Background(), "retries", 5)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(ans.People) == 0 || ans.People[0].Person.Email != "jane@x.com" {
		t.Fatalf("top person = %v, want jane@x.com", ans.People)
	}
}

// TestLLMUsesEmbedder verifies the LLM resolver retrieves semantically when an
// embedder and embeddings are present.
func TestLLMUsesEmbedder(t *testing.T) {
	t.Parallel()
	chat := &fakeChat{reply: `{"summary":"x","people":["jane@x.com"],"channels":[]}`}
	ans, err := NewLLM(embeddedIndex(t), chat, fakeEmbedder{}).Resolve(context.Background(), "retries", 5)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(ans.People) == 0 || ans.People[0].Person.Email != "jane@x.com" {
		t.Fatalf("top person = %v, want jane@x.com", ans.People)
	}
	if !strings.Contains(chat.gotUser, "jane@x.com") {
		t.Errorf("prompt missing semantically retrieved candidate:\n%s", chat.gotUser)
	}
}

// TestNewSemanticNil verifies the constructor guards nil dependencies.
func TestNewSemanticNil(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("expected panic")
		}
	}()
	NewSemantic(nil, fakeEmbedder{})
}

// moneyEmbedder puts a question about money beside the subject ledger, though
// the two share no word, and everything else somewhere of its own.
type moneyEmbedder struct{}

// Embed returns one of three directions for text.
func (moneyEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	t := strings.ToLower(text)
	switch {
	case strings.HasPrefix(t, "ledger"), strings.Contains(t, "money"):
		return []float32{1, 0, 0}, nil
	case strings.Contains(t, "kafka"):
		return []float32{0.1, 1, 0}, nil
	default:
		return []float32{0.1, 0, 1}, nil
	}
}

// TestSemanticKeepsTheActiveExpert checks the one person still active on a
// subject is named however many people who held more of it have left.
func TestSemanticKeepsTheActiveExpert(t *testing.T) {
	t.Parallel()
	for _, gone := range []int{1, topicSubjectExperts, topicSubjectExperts + 2} {
		t.Run(fmt.Sprintf("%d gone", gone), func(t *testing.T) {
			t.Parallel()
			recs := []connector.Record{{Source: "slack", Name: "Dana Fox", Email: "dana@x.com",
				Topics: []string{"ledger"}, Account: model.AccountActive}}
			for i := range gone {
				recs = append(recs, connector.Record{Source: "slack", Name: fmt.Sprintf("Gone %d", i),
					Email: fmt.Sprintf("gone%d@x.com", i), Topics: slices.Repeat([]string{"ledger"}, 3),
					Account: model.AccountDeactivated})
			}
			for i := range 4 {
				recs = append(recs, connector.Record{Source: "slack", Name: fmt.Sprintf("Other %d", i),
					Email: fmt.Sprintf("other%d@x.com", i), Topics: []string{"kafka", fmt.Sprintf("topic%d", i)},
					Account: model.AccountActive})
			}
			ix := index.New()
			ix.Build(recs)
			ix.Canonicalize()
			if err := ix.Embed(context.Background(), moneyEmbedder{}); err != nil {
				t.Fatalf("Embed: %v", err)
			}
			ans, err := NewSemantic(ix, moneyEmbedder{}).Resolve(context.Background(), "where does the money go", 5)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if len(ans.People) == 0 || ans.People[0].Person.Name != "Dana Fox" {
				t.Errorf("people = %+v, want Dana Fox first", ans.People)
			}
			if len(ans.Departed) == 0 {
				t.Error("nobody who left is named, want them kept apart")
			}
		})
	}
}
