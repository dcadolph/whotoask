package text

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestLanguageNames checks the languages written with marks keep a name of
// their own in tokens and slugs, however they are written, and that the same
// marks anywhere else are still only punctuation.
func TestLanguageNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		Tokens   []string
		WantSlug string
	}{ // Test 0: Each language alone.
		{In: "C++", Tokens: []string{"cpp"}, WantSlug: "cpp"},
		{In: "c#", Tokens: []string{"csharp"}, WantSlug: "csharp"},
		{In: "F#", Tokens: []string{"fsharp"}, WantSlug: "fsharp"},
		// Test 3: In a sentence, beside punctuation, and with a version.
		{In: "C++, or C#?", Tokens: []string{"cpp", "csharp"}, WantSlug: "cpp-or-csharp"},
		{In: "c++17 build", Tokens: []string{"cpp", "17", "build"}, WantSlug: "cpp-17-build"},
		{In: "objective-c++", Tokens: []string{"objective", "cpp"}, WantSlug: "objective-cpp"},
		// Test 6: The plain spellings meet the marked ones.
		{In: "cpp", Tokens: []string{"cpp"}, WantSlug: "cpp"},
		// Test 7: The marks after a longer word name no language.
		{In: "abc#12", Tokens: []string{"abc", "12"}, WantSlug: "abc-12"},
		{In: "libstdc++", Tokens: []string{"libstdc"}, WantSlug: "libstdc"},
		{In: "#c general", Tokens: []string{"general"}, WantSlug: "c-general"},
	}
	for testNum, test := range tests {
		t.Run(test.In, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Tokens, Tokenize(test.In)); diff != "" {
				t.Errorf("test %d: Tokenize mismatch (-want +got):\n%s", testNum, diff)
			}
			if got := Slug(test.In); got != test.WantSlug {
				t.Errorf("test %d: Slug = %q, want %q", testNum, got, test.WantSlug)
			}
		})
	}
}
