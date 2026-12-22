package siteaddr

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestClean verifies what is dropped from a pasted address and what is kept.
func TestClean(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult Address
	}{{ // Test 0: A cloud site is kept.
		In: "https://acme.atlassian.net", WantResult: Address{URL: "https://acme.atlassian.net", Cloud: true},
	}, { // Test 1: A cloud address with no scheme gets one.
		In: "acme.atlassian.net", WantResult: Address{URL: "https://acme.atlassian.net", Cloud: true},
	}, { // Test 2: A pasted Jira page is cut back to the site.
		In:         "https://acme.atlassian.net/jira/software/projects/PAY/boards/1?view=list#top",
		WantResult: Address{URL: "https://acme.atlassian.net", Cloud: true},
	}, { // Test 3: So is a pasted Confluence page, whose /wiki the client adds.
		In:         "https://acme.atlassian.net/wiki/spaces/ENG/pages/1",
		WantResult: Address{URL: "https://acme.atlassian.net", Cloud: true},
	}, { // Test 4: The host counts in any letter case.
		In: "https://Acme.Atlassian.NET/wiki", WantResult: Address{URL: "https://Acme.Atlassian.NET", Cloud: true},
	}, { // Test 5: A host that only ends in the same letters is not cloud.
		In: "https://notatlassian.net/jira", WantResult: Address{URL: "https://notatlassian.net/jira"},
	}, { // Test 6: Nor is a host with the cloud's name inside it.
		In:         "https://acme.atlassian.net.example.com/jira",
		WantResult: Address{URL: "https://acme.atlassian.net.example.com/jira"},
	}, { // Test 7: A company's own site keeps its path and loses the slash.
		In: " https://company.com/jira/ \n", WantResult: Address{URL: "https://company.com/jira"},
	}, { // Test 8: It loses a query and a fragment.
		In: "https://company.com/jira/?a=b#c", WantResult: Address{URL: "https://company.com/jira"},
	}, { // Test 9: A pasted page on it is left alone, since where the site ends is a guess.
		In:         "https://jira.company.com/browse/ABC-1",
		WantResult: Address{URL: "https://jira.company.com/browse/ABC-1"},
	}, { // Test 10: Plain http and a port are kept.
		In: "http://jira.local:8080/", WantResult: Address{URL: "http://jira.local:8080"},
	}, { // Test 11: A host and port with no scheme.
		In: "jira.local:8080/jira", WantResult: Address{URL: "https://jira.local:8080/jira"},
	}, { // Test 12: An empty query is dropped too.
		In: "https://jira.company.com/?", WantResult: Address{URL: "https://jira.company.com"},
	}, { // Test 13: Text that is no address comes back trimmed.
		In: " not an address ", WantResult: Address{URL: "not an address"},
	}, { // Test 14: Nothing.
		In: "  ", WantResult: Address{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Clean(test.In)
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
			if again := Clean(got.URL); again != got {
				t.Errorf("cleaning %+v again gave %+v", got, again)
			}
		})
	}
}
