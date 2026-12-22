package tokenhelp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestAll verifies every source that takes a typed token has help a person can
// follow: a lead, steps that are sentences, and a link with a label or neither.
func TestAll(t *testing.T) {
	t.Parallel()
	var sources []string
	for _, h := range All() {
		sources = append(sources, h.Source)
		variants := []Help{h}
		if h.Server != nil {
			variants = append(variants, *h.Server)
		}
		for i, v := range variants {
			name := fmt.Sprintf("%s variant %d", h.Source, i)
			if v.Source != h.Source || v.Lead == "" || len(v.Steps) == 0 {
				t.Errorf("%s is incomplete: %+v", name, v)
			}
			if (v.Link == "") != (v.LinkLabel == "") {
				t.Errorf("%s has a link or a label without the other", name)
			}
			if v.Link != "" && !strings.HasPrefix(v.Link, "https://") {
				t.Errorf("%s links to %q", name, v.Link)
			}
			for _, s := range v.Steps {
				if !strings.HasSuffix(s.Text, ".") {
					t.Errorf("%s step is not a sentence: %q", name, s.Text)
				}
				for _, scope := range s.Scopes {
					if !strings.Contains(s.Text, scope) {
						t.Errorf("%s step does not name %s", name, scope)
					}
				}
			}
		}
	}
	want := []string{"slack", "github", "jira", "confluence", "pagerduty"}
	if diff := cmp.Diff(want, sources); diff != "" {
		t.Errorf("sources mismatch (-want +got):\n%s", diff)
	}
}

// TestFor verifies lookup by source, and which sources differ on a Server site.
func TestFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Source     string
		WantOK     bool
		WantServer bool
	}{{ // Test 0: Slack has one kind of site.
		Source: "slack", WantOK: true,
	}, { // Test 1: Jira can be run by the company.
		Source: "jira", WantOK: true, WantServer: true,
	}, { // Test 2: So can Confluence.
		Source: "confluence", WantOK: true, WantServer: true,
	}, { // Test 3: Teams signs in, so it has no typed token.
		Source: "teams",
	}, { // Test 4: No source.
		Source: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			h, ok := For(test.Source)
			if ok != test.WantOK || (h.Server != nil) != test.WantServer {
				t.Errorf("For(%q) = %+v, %v", test.Source, h, ok)
			}
		})
	}
}

// TestSlackSteps verifies the Slack steps end with inviting the app to public
// channels, the only kind its scopes cover, and carry the scopes to copy.
func TestSlackSteps(t *testing.T) {
	t.Parallel()
	h, _ := For("slack")
	last := h.Steps[len(h.Steps)-1].Text
	if !strings.Contains(last, "public channel") || !strings.Contains(last, "/invite") {
		t.Errorf("the last step is %q", last)
	}
	if diff := cmp.Diff(SlackScopes, h.Steps[1].Scopes); diff != "" {
		t.Errorf("scopes mismatch (-want +got):\n%s", diff)
	}
}
