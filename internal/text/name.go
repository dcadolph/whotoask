package text

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// letterForms spells the Latin letters that Fold leaves whole, since a stroke or
// a ligature is no diacritic, the way they are typed without them.
//
//nolint:gochecknoglobals // Read-only replacer, safe for concurrent use.
var letterForms = strings.NewReplacer(
	"ø", "o", "ł", "l", "đ", "d", "ð", "d", "ħ", "h", "ı", "i",
	"ß", "ss", "æ", "ae", "œ", "oe", "þ", "th",
)

// unspaced are the scripts whose sentences don't set a name apart with spaces:
// most write none, and Korean attaches particles to the name.
//
//nolint:gochecknoglobals // Read-only lookup table.
var unspaced = []*unicode.RangeTable{
	unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
	unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar,
}

// FoldName lowercases s and folds its accents and letter forms, so a name typed
// without them, or composed another way, compares equal: "José" and "jose",
// "Søren" and "soren". It is for comparing names, never for keys that are
// stored, which Tokenize and Slug make.
func FoldName(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return strings.ToLower(s)
	}
	// Fold takes Korean syllables apart into letters. Composing puts them back,
	// so one syllable is never read as the start of another.
	return norm.NFC.String(letterForms.Replace(strings.ToLower(Fold(s))))
}

// HoldsName reports whether s holds the whole of a person's name: every word of
// it in a row, however short, or the name anywhere in s when it is in a script
// written without spaces. A name of one word in any other script is never held,
// since it can be an ordinary word, and one character of an unspaced script is
// not enough either.
func HoldsName(s, name string) bool {
	want := nameWords(name)
	if whole := strings.Join(want, ""); strings.ContainsFunc(whole, isUnspaced) {
		return utf8.RuneCountInString(whole) > 1 &&
			strings.Contains(strings.Join(nameWords(s), ""), whole)
	}
	if len(want) < 2 {
		return false
	}
	words := nameWords(s)
	for i := range len(words) - len(want) + 1 {
		if slices.Equal(words[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// nameWords splits s into folded words and keeps every one, short words and
// stopwords included, since either can be part of a name.
func nameWords(s string) []string {
	return strings.FieldsFunc(FoldName(s), func(r rune) bool { return !isWordRune(r) })
}

// isUnspaced reports whether r belongs to a script written without spaces
// around a name.
func isUnspaced(r rune) bool { return unicode.IsOneOf(unspaced, r) }
