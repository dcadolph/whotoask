package text

// commonWords are words a question is phrased with that name no subject, such
// as the "again" in "kafka is falling behind again". They are left out of a
// question only, never out of what is indexed, because any of them may still be
// a name somewhere: the index checks its own names before it drops one. The
// stopwords are the words nobody would name a thing after, so those go from both.
var commonWords = map[string]bool{
	"again": true, "already": true, "also": true, "always": true,
	"because": true, "ever": true, "every": true, "keep": true, "keeps": true,
	"kept": true, "maybe": true, "never": true, "now": true, "since": true,
	"so": true, "still": true, "than": true, "them": true, "then": true,
	"these": true, "they": true, "those": true, "too": true, "very": true,
	"while": true, "yet": true,
}

// Common reports whether token, as Tokenize returns it, is a common word that
// names no subject on its own.
func Common(token string) bool { return commonWords[token] }
