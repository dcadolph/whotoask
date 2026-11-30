package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/resolve"
)

// TestRenderCoverage checks the coverage view names people alphabetically
// under each heading, lists three or more by subject only, and gives no share
// of anything.
func TestRenderCoverage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         resolve.Area
	}{{ // Test 0: Every heading, a closed account, and a miss read from a folder.
		In: resolve.Area{
			Names:     []string{"payments", "services/nosuch"},
			Unmatched: []string{"services/nosuch"},
			Counts:    resolve.AreaCounts{None: 1, One: 1, Two: 1, More: 2},
			Subjects: []resolve.AreaSubject{
				{Subject: "refunds", Heading: resolve.HeadingNone, Closed: 2},
				{Subject: "ledger", Heading: resolve.HeadingOne, Closed: 1, Active: []resolve.AreaPerson{{Name: "Bo"}}},
				{Subject: "payments", Heading: resolve.HeadingTwo, Active: []resolve.AreaPerson{
					{Name: "Ann"}, {Name: "Bo"},
				}},
				{Subject: "billing", Heading: resolve.HeadingMore},
				{Subject: "search", Heading: resolve.HeadingMore},
			},
		},
		WantResult: `No scored subject named "nosuch", read from "services/nosuch".
Coverage  payments, services/nosuch: 5 subjects. 1 with nobody active on record, 1 with one, 1 with two, 2 with three or more.

Nobody active on record
  refunds   2 on record with a closed account

One active person on record
  ledger    Bo  also 1 on record with a closed account

Two active people on record
  payments  Ann, Bo

Three or more active on record
  billing, search
`,
	}, { // Test 1: Nothing in the area.
		In:         resolve.Area{Names: []string{"nosuch"}, Unmatched: []string{"nosuch"}},
		WantResult: "No scored subject named \"nosuch\".\nCoverage  nosuch: no scored subject in this area.\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			RenderCoverage(&b, test.In, Style{})
			if diff := cmp.Diff(test.WantResult, b.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if strings.Contains(b.String(), "%") {
				t.Errorf("coverage gives a share:\n%s", b.String())
			}
		})
	}
}
