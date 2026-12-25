package resolve_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/resolve"
	"github.com/dcadolph/whotoask/internal/simorg"
)

// promptRecorder is a model that keeps the last prompt it was sent.
type promptRecorder struct{ prompt string }

// Chat records the prompt and ranks nothing.
func (r *promptRecorder) Chat(_ context.Context, _, user string) (string, error) {
	r.prompt = user
	return `{}`, nil
}

// matchedTerm is one entry of a prompt's matched list: words, then their field.
var matchedTerm = regexp.MustCompile(`^(.+) \((topic|title|team|name|mention)\)$`)

// TestRedactedPromptOverTheSampleCompanies asks both bundled companies about
// every subject they list, typed right and typed wrong, and checks that beyond
// the question itself a prompt holds no colleague's name or email, no channel's
// name, and no matched word the question did not hold.
func TestRedactedPromptOverTheSampleCompanies(t *testing.T) {
	t.Parallel()
	builds := map[string]func(string) (*index.Index, error){
		"small": simorg.BuildIndex, "big": simorg.BuildBigIndex,
	}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ix, err := build(t.TempDir())
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			var secrets []string
			for id, p := range ix.Graph.People {
				if !id.IsTeam() {
					secrets = append(secrets, strings.ToLower(p.Name), strings.ToLower(p.Email))
				}
			}
			for _, ch := range ix.Graph.Channels {
				secrets = append(secrets, "#"+strings.ToLower(ch.Name))
			}
			var questions []string
			for _, row := range resolve.BuildDirectory(ix).Topics {
				subject := strings.ReplaceAll(row.Name, "-", " ")
				// The last two letters swapped, the way a hurried hand types it.
				n := len(subject)
				typo := subject[:n-2] + subject[n-1:] + subject[n-2:n-1]
				questions = append(questions, "who do I ask about "+subject, typo)
			}
			for _, question := range questions {
				model := &promptRecorder{}
				if _, err := resolve.NewRedactedLLM(ix, model, nil).Resolve(context.Background(), question, 25); err != nil {
					t.Fatalf("Resolve: %v", err)
				}
				typed := strings.Fields(question)
				_, sent, _ := strings.Cut(model.prompt, "\n")
				low := strings.ToLower(sent)
				for _, secret := range secrets {
					if len(secret) > 1 && strings.Contains(low, secret) {
						t.Errorf("%q sent %q:\n%s", question, secret, sent)
					}
				}
				for line := range strings.Lines(sent) {
					_, matched, ok := strings.Cut(strings.TrimSpace(line), "matched ")
					if !ok || matched == "(no detail)" {
						continue
					}
					for _, entry := range strings.Split(matched, ", ") {
						m := matchedTerm.FindStringSubmatch(entry)
						if m == nil {
							t.Errorf("%q sent the entry %q, want words and a field", question, entry)
							continue
						}
						for _, word := range strings.Fields(m[1]) {
							if !slices.Contains(typed, word) {
								t.Errorf("%q sent %q, which nobody typed", question, word)
							}
						}
					}
				}
			}
		})
	}
}
