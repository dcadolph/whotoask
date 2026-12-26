package resolve

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/index"
)

// TestEmptyListsAreArraysInJSON checks every list a view returns is written as
// [] when it holds nothing, so a script can walk it without a special case.
func TestEmptyListsAreArraysInJSON(t *testing.T) {
	t.Parallel()
	ix := index.New()
	views := map[string]any{
		"search":        Search(ix, "billing", 5),
		"search empty":  Search(ix, "", 5),
		"related":       Related(ix, "billing", 5),
		"ownership":     Ownership(ix),
		"risk":          Risk(ix, 0),
		"regions":       Regions(ix, 0),
		"spans":         SoleSpans(ix, 0),
		"departure":     Departure(ix, "nobody"),
		"area":          Coverage(Risk(ix, 0), nil, []string{"billing"}),
		"directory":     BuildDirectory(ix),
		"capped topics": Cap(Risk(ix, 0), 20),
	}
	for name, view := range views {
		raw, err := json.Marshal(view)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(string(raw), "null") {
			t.Errorf("%s = %s, want [] where a list is empty", name, raw)
		}
	}
}
