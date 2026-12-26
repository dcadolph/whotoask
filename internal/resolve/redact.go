package resolve

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/text"
)

// nameMark stands where a title or team name named somebody.
const nameMark = "[name]"

// titleWords are the words titles and team names are made of. One of them
// standing alone is not taken for a person's name, or an account called Support
// would blank out the role of everybody on support.
var titleWords = wordSet(`account admin administrator advisor analyst architect
	assistant associate backend business chief consultant coordinator corporate
	counsel customer data department design designer dev developer development
	director division engineer engineering executive finance frontend general
	group head help hr human infrastructure intern internal it junior lead leader
	legal manager management marketing member mobile office officer operations ops
	owner partner people platform president principal product program project
	quality regional release research resources sales scientist security senior
	service services software specialist squad staff success support system systems
	team tech technical technician technology test tools vice vp web`)

// wordSet returns the words of s as a set.
func wordSet(s string) map[string]bool {
	set := make(map[string]bool)
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// nameMask blanks out the people of an index wherever a title or team name
// names them, such as "Executive Assistant to Ann Vale". Titles and teams go to
// a cloud model under the redacted policy, and the names in them must not.
type nameMask struct {
	// names maps the first word of a name, email, or handle to every way on from
	// it, longest first, each as folded lower case words.
	names map[string][][]string
	// unspaced are the names in scripts that put no space between words, looked
	// for inside a word as well as on their own.
	unspaced []string
}

// newNameMask collects every name, email name, and handle of the people in ix.
// Each part of a name counts on its own too, unless it is also an ordinary title
// word or a subject the organization has.
func newNameMask(ix *index.Index) nameMask {
	m := nameMask{names: make(map[string][][]string)}
	ordinary := func(w string) bool { return titleWords[w] || namesASubject(ix, text.Slug(w)) }
	seen := make(map[string]bool)
	add := func(words ...string) {
		key := strings.Join(words, " ")
		if seen[key] || utf8.RuneCountInString(key) < 2 || !strings.ContainsFunc(key, unicode.IsLetter) ||
			!slices.ContainsFunc(words, func(w string) bool { return !ordinary(w) }) {
			return
		}
		seen[key] = true
		m.names[words[0]] = append(m.names[words[0]], words)
	}
	addName := func(name string) {
		words := make([]string, 0, 4)
		for _, sp := range wordSpans(name) {
			words = append(words, sp.word)
		}
		if len(words) == 0 {
			return
		}
		add(words...)
		add(strings.Join(words, ""))
	}
	for id, p := range ix.Graph.People {
		if id.IsTeam() {
			continue
		}
		addName(p.Name)
		for _, sp := range wordSpans(p.Name) {
			add(sp.word)
		}
		if strings.ContainsFunc(p.Name, unspacedScript) && utf8.RuneCountInString(p.Name) > 1 {
			m.unspaced = append(m.unspaced, p.Name)
		}
		addName(handleOf(p.Email))
		addName(handleOf(string(id)))
		for _, alt := range p.Identities {
			addName(handleOf(string(alt)))
		}
	}
	for _, ways := range m.names {
		slices.SortFunc(ways, func(a, b []string) int {
			if len(a) != len(b) {
				return len(b) - len(a)
			}
			return slices.Compare(a, b)
		})
	}
	return m
}

// handleOf returns the part of an identifier that names somebody: what stands
// before the @ of an email, and after the source of a handle such as github:ann.
func handleOf(id string) string {
	id = id[strings.LastIndexByte(id, ':')+1:]
	name, _, _ := strings.Cut(id, "@")
	return name
}

// addressed matches an email address or an @handle.
var addressed = regexp.MustCompile(`\S*@\S+`)

// hide returns s with every person it names blanked out.
func (m nameMask) hide(s string) string {
	s = addressed.ReplaceAllString(s, nameMark)
	for _, name := range m.unspaced {
		s = strings.ReplaceAll(s, name, nameMark)
	}
	spans := wordSpans(s)
	var b strings.Builder
	done := 0
	for i := 0; i < len(spans); {
		n := m.nameAt(s, spans[i:])
		if n == 0 {
			i++
			continue
		}
		b.WriteString(s[done:spans[i].start])
		b.WriteString(nameMark)
		done = spans[i+n-1].end
		i += n
	}
	b.WriteString(s[done:])
	return b.String()
}

// nameAt returns how many of spans, words of s, a name takes from the first one
// on, and zero when no name starts there. A word the search ignores, such as
// will, is a name on its own only where it is written as one.
func (m nameMask) nameAt(s string, spans []wordSpan) int {
	for _, name := range m.names[spans[0].word] {
		if len(name) > len(spans) {
			continue
		}
		same := true
		for j, w := range name {
			same = same && spans[j].word == w
		}
		if !same {
			continue
		}
		if len(name) == 1 && len(text.Tokenize(name[0])) == 0 {
			if first, _ := utf8.DecodeRuneInString(s[spans[0].start:]); !unicode.IsUpper(first) {
				continue
			}
		}
		return len(name)
	}
	return 0
}

// wordSpan is one word of a string and where it stands.
type wordSpan struct {
	// word is the word folded and in lower case.
	word string
	// start and end are its bytes in the string.
	start, end int
}

// wordSpans returns the runs of letters, digits, and accents in s.
func wordSpans(s string) []wordSpan {
	var out []wordSpan
	start := -1
	end := func(at int) {
		if start >= 0 {
			out = append(out, wordSpan{word: strings.ToLower(text.Fold(s[start:at])), start: start, end: at})
		}
		start = -1
	}
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			if start < 0 {
				start = i
			}
			continue
		}
		end(i)
	}
	end(len(s))
	return out
}

// unspacedScript reports whether r is from a script written without spaces
// between words.
func unspacedScript(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai,
		unicode.Lao, unicode.Khmer, unicode.Myanmar)
}
