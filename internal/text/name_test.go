package text

import (
	"fmt"
	"testing"
)

// TestFoldName checks that a name folds the same however its accents were typed,
// and that Korean syllables stay whole.
func TestFoldName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: Plain letters are only lowercased.
		In: "Jane O'Neil", Want: "jane o'neil",
	}, { // Test 1: Composed accents go.
		In: "José García", Want: "jose garcia",
	}, { // Test 2: So do accents typed as separate marks.
		In: "Jose\u0301 Garci\u0301a", Want: "jose garcia",
	}, { // Test 3: Letters with a stroke fold to the plain letter.
		In: "Søren Łuk", Want: "soren luk",
	}, { // Test 4: A ligature folds to its two letters.
		In: "Weiß", Want: "weiss",
	}, { // Test 5: Korean syllables stay composed.
		In: "김민수", Want: "김민수",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := FoldName(test.In); got != test.Want {
				t.Errorf("FoldName(%q) = %q, want %q", test.In, got, test.Want)
			}
		})
	}
}

// TestHoldsName checks that a whole name is found in a sentence whatever the
// length of its parts and whatever its script, and that a part of one is not.
func TestHoldsName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Text       string
		Name       string
		WantResult bool
	}{{ // Test 0: Two short words in a row.
		Text: "why did Bo Li leave", Name: "Bo Li", WantResult: true,
	}, { // Test 1: The possessive.
		Text: "what is Bo Li's team", Name: "Bo Li", WantResult: true,
	}, { // Test 2: Only one word of the name.
		Text: "did Bo break billing", Name: "Bo Li",
	}, { // Test 3: Both words, not in a row.
		Text: "bo and li", Name: "Bo Li",
	}, { // Test 4: The name inside longer words.
		Text: "turbo lines", Name: "Bo Li",
	}, { // Test 5: A name of one word is left to the caller's own rule.
		Text: "who will own this", Name: "Will",
	}, { // Test 6: A stopword can be part of a name.
		Text: "ask An Do about it", Name: "An Do", WantResult: true,
	}, { // Test 7: Accents typed or not.
		Text: "is ana noe in", Name: "Ana Noé", WantResult: true,
	}, { // Test 8: A Chinese name with no spaces around it.
		Text: "王伟负责什么", Name: "王伟", WantResult: true,
	}, { // Test 9: The same name stored with a space.
		Text: "王伟负责什么", Name: "王 伟", WantResult: true,
	}, { // Test 10: One character is not a name.
		Text: "国王", Name: "王",
	}, { // Test 11: A Korean name with a particle attached.
		Text: "김민수는 뭐해", Name: "김민수", WantResult: true,
	}, { // Test 12: A Korean syllable is not the start of another.
		Text: "김민수는 뭐해", Name: "김미",
	}, { // Test 13: No name.
		Text: "who knows billing", Name: "",
	}, { // Test 14: A sentence shorter than the name.
		Text: "bo", Name: "Bo Li",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := HoldsName(test.Text, test.Name); got != test.WantResult {
				t.Errorf("HoldsName(%q, %q) = %t, want %t", test.Text, test.Name, got, test.WantResult)
			}
		})
	}
}
