package connector_test

import (
	"context"
	"testing"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// TestSlackExportReplyAnswers builds an index from the export fixture and asks
// a word only Dee wrote, in a thread reply, after she left. She answers it from
// the departed list. It lives outside package connector because the index
// imports the connectors.
func TestSlackExportReplyAnswers(t *testing.T) {
	t.Parallel()
	recs, err := connector.NewSlackExport("testdata/slack_export.zip", connector.SlackExportOptions{SinceDays: 36500}).
		Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	ix := index.New()
	ix.Build(recs)
	ans, err := resolve.NewKeyword(ix).Resolve(context.Background(), "handler", 5)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(ans.Departed) == 0 || ans.Departed[0].Person.Email != "dee@corp.com" {
		t.Errorf("departed for handler = %v, want Dee first", ans.Departed)
	}
	for _, m := range ans.People {
		if m.Person.Email == "alice@corp.com" {
			t.Errorf("Alice answers for words Dee wrote: %v", m.Reasons)
		}
	}
}
