package text

import "testing"

// TestCommon verifies common words survive tokenizing, so what is indexed under
// one keeps it, and that no word sits on both lists.
func TestCommon(t *testing.T) {
	t.Parallel()
	for word := range commonWords {
		if stopwords[word] {
			t.Errorf("%q is a stopword and a common word", word)
		}
		if got := Tokenize(word); len(got) != 1 || !Common(got[0]) {
			t.Errorf("Tokenize(%q) = %v, want the word itself, reported common", word, got)
		}
	}
	for _, word := range []string{"kafka", "behind", "down", "failing"} {
		if Common(word) {
			t.Errorf("%q reported common, and it may say what the question is about", word)
		}
	}
}
