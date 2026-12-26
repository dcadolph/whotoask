// Finding credentials by the label in front of them: PASSWORD=..., "api_key":
// "...", token: .... The label says how likely the value is a secret, and the
// value has to look the part when the label is also an ordinary word.

package text

import (
	"strings"
	"unicode"
)

// guess says how much a label alone tells about the value after it, from an
// everyday word that needs proof to a name nothing but a secret goes by.
type guess int

const (
	// guessNone is a label that says nothing about secrets.
	guessNone guess = iota
	// guessWord is a label prose uses all the time, such as "auth".
	guessWord
	// guessToken is a label that is a word in one place and a credential in
	// the next, such as "token".
	guessToken
	// guessSecret is a label that usually means a credential, such as "secret".
	guessSecret
	// guessConfig is the name of a setting that holds a credential, such as
	// client_secret.
	guessConfig
	// guessPassword is a password by name.
	guessPassword
)

// Bounds on how far a label or a value is looked for, so the scan stays linear
// in the text.
const (
	// maxLabel is the longest label read, in bytes.
	maxLabel = 64
	// maxValue is how much of a value is judged, in bytes.
	maxValue = 256
	// maxQuoted is how far the end of a quoted value is looked for, in bytes.
	maxQuoted = 1024
)

// scrubLabeled replaces the value of every labeled credential in s, keeping
// the label and what separates them, and counts them. The separator has to be
// an = or a colon, because "my token expired" is a sentence, not a leak.
func scrubLabeled(s string) (string, int) {
	var out strings.Builder
	found, last := 0, 0
	for i := 0; i < len(s); {
		at := strings.IndexAny(s[i:], ":=")
		if at < 0 {
			break
		}
		at += i
		end := at + 1
		for end < len(s) && (s[end] == ':' || s[end] == '=' || s[end] == '>' && s[end-1] == '=') {
			end++
		}
		i = end
		g := labelGuess(s[:at])
		if g == guessNone {
			continue
		}
		start, stop, quoted := valueAt(s, end)
		value := s[start:stop]
		if value == "" || marked(value) {
			continue
		}
		assigned := strings.Contains(s[at:end], "=")
		if !secretValue(s, value, stop, g, assigned, quoted) {
			continue
		}
		if quoted {
			start, stop = start-quoteBefore(s, start), stop+quoteAfter(s, stop)
		}
		stop = tokenEnd(s, start, stop, quoted)
		out.WriteString(s[last:start])
		out.WriteString(redactedMark)
		last, i = stop, stop
		found++
	}
	if found == 0 {
		return s, 0
	}
	out.WriteString(s[last:])
	return out.String(), found
}

// labelGuess judges the label that ends where before does.
func labelGuess(before string) guess {
	quoted := false
	end := len(strings.TrimRight(before, " \t"))
	if len(before)-end > 8 {
		return guessNone
	}
	for end > 0 && strings.IndexByte("\"'`]*\\", before[end-1]) >= 0 {
		quoted = quoted || before[end-1] != '*'
		end--
	}
	start := end
	for start > 0 && end-start < maxLabel && isLabelByte(before[start-1]) {
		start--
	}
	label := strings.Trim(before[start:end], "-.")
	if label == "" {
		return guessNone
	}
	words := labelWords(label)
	for len(words) > 1 && labelSuffixes[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	last := words[len(words)-1]
	prior := ""
	if len(words) > 1 {
		prior = words[len(words)-2]
	} else if last == "key" {
		// "API key: ..." is two words of prose and one label.
		prior = wordBefore(before[:start])
	}
	setting := quoted || strings.Contains(strings.Trim(label, "_"), "_") || len(words) > 1 && !strings.Contains(label, "-")
	return judgeLabel(words, prior, last, setting)
}

// judgeLabel judges a label by its words, the one before the last, the last,
// and whether it is written as the name of a setting.
func judgeLabel(words []string, prior, last string, setting bool) guess {
	config := func(otherwise guess) guess {
		if setting {
			return guessConfig
		}
		return otherwise
	}
	switch {
	case strings.HasSuffix(last, "password"), strings.HasSuffix(last, "passwd"),
		strings.HasSuffix(last, "passphrase"):
		return guessPassword
	case last == "pwd", last == "pass", last == "pw", last == "passcode":
		if len(words) > 1 {
			return config(guessSecret)
		}
		return guessSecret
	case last == "secret", last == "credential", last == "credentials", last == "creds":
		if len(words) > 1 {
			return config(guessSecret)
		}
		return guessSecret
	case secretKeys[last], last == "key" && keyKinds[prior]:
		return config(guessToken)
	case last == "token", strings.HasSuffix(last, "token") && keyKinds[strings.TrimSuffix(last, "token")]:
		if len(words) > 1 {
			return config(guessToken)
		}
		return guessToken
	case last == "auth", last == "authorization":
		return guessWord
	}
	for _, w := range words {
		if w == "password" || w == "secret" || w == "token" || secretKeys[w] {
			return guessWord
		}
	}
	return guessNone
}

// secretKeys are the one-word names of keys that are credentials.
//
//nolint:gochecknoglobals // Read-only lookup table.
var secretKeys = map[string]bool{
	"apikey": true, "accesskey": true, "secretkey": true, "privatekey": true, "accountkey": true,
	"authkey": true, "signingkey": true, "encryptionkey": true, "masterkey": true, "sharedkey": true,
}

// keyKinds are the words that make the key or token after them a credential.
//
//nolint:gochecknoglobals // Read-only lookup table.
var keyKinds = map[string]bool{
	"api": true, "access": true, "secret": true, "private": true, "account": true, "auth": true,
	"signing": true, "encryption": true, "master": true, "shared": true, "app": true,
	"application": true, "storage": true, "subscription": true, "webhook": true, "sas": true,
	"refresh": true, "bearer": true, "bot": true, "session": true,
}

// passwordTalk are the words people write about a password where one would stand.
// It holds no word somebody might pick for one, so "default" is not here.
//
//nolint:gochecknoglobals // Read-only lookup table.
var passwordTalk = map[string]bool{
	"required": true, "optional": true, "mandatory": true, "needed": true, "missing": true,
	"incorrect": true, "invalid": true, "wrong": true, "expired": true, "expires": true,
	"expiring": true, "expiration": true, "changed": true, "changes": true, "changing": true,
	"rotated": true, "rotation": true, "rotate": true, "resets": true, "resetting": true,
	"forgotten": true, "unknown": true, "unchanged": true, "hidden": true, "redacted": true,
	"removed": true, "hashed": true, "encrypted": true, "enabled": true, "disabled": true,
	"updated": true, "stored": true, "policy": true, "policies": true, "requirements": true,
	"minimum": true, "maximum": true, "length": true, "characters": true, "please": true,
	"cannot": true, "should": true, "prompt": true, "prompts": true, "confirm": true,
	"provided": true, "requires": true, "accepted": true, "rejected": true,
}

// labelSuffixes are words after the name of a credential that leave it one:
// PASSWORD_PROD, token2.
//
//nolint:gochecknoglobals // Read-only lookup table.
var labelSuffixes = map[string]bool{
	"value": true, "prod": true, "production": true, "staging": true, "stage": true, "dev": true,
	"test": true, "qa": true, "old": true, "new": true, "current": true, "b64": true,
	"base64": true, "plain": true, "raw": true, "0": true, "1": true, "2": true, "3": true,
}

// labelWords splits a label into lowercase words at underscores, dots,
// hyphens, digits, and capitals.
func labelWords(label string) []string {
	var words []string
	start := 0
	cut := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(label[start:end]))
		}
		start = end
	}
	for i := range len(label) {
		c := label[i]
		switch {
		case c == '_' || c == '-' || c == '.':
			cut(i)
			start = i + 1
		case i == start:
		case isDigit(c) != isDigit(label[i-1]) && (isDigit(c) || !isLower(c)):
			cut(i)
		case isUpper(c) && isLower(label[i-1]):
			cut(i)
		case isLower(c) && isUpper(label[i-1]) && i-1 > start:
			cut(i - 1)
		}
	}
	cut(len(label))
	if len(words) == 0 {
		return []string{""}
	}
	return words
}

// wordBefore returns the lowercase word one space back from the end of s.
func wordBefore(s string) string {
	s, ok := strings.CutSuffix(s, " ")
	if !ok {
		return ""
	}
	start := len(s)
	for start > 0 && len(s)-start < maxLabel && (isLower(s[start-1]) || isUpper(s[start-1])) {
		start--
	}
	return strings.ToLower(s[start:])
}

// valueAt returns where the value after a separator that ends at i starts and
// stops, inside its quotes when it has them. A value with no quotes runs to the
// next space or quote, and is cut at maxValue: tokenEnd finds the rest.
func valueAt(s string, i int) (start, stop int, quoted bool) {
	for i < len(s) && (s[i] == '*' || s[i] == '~') {
		i++
	}
	newline := false
	for i < len(s) && isSpace(s[i]) {
		if s[i] == '\n' {
			if newline {
				return i, i, false
			}
			newline = true
		}
		i++
	}
	for _, q := range quotes {
		if !strings.HasPrefix(s[i:], q.open) {
			continue
		}
		in := i + len(q.open)
		rest := s[in:min(len(s), in+maxQuoted)]
		if end := closingQuote(rest, q.shut); end >= 0 {
			return in, in + end, true
		}
		i = in
		break
	}
	stop = i
	for stop < len(s) && stop-i < maxValue && !isSpace(s[stop]) && s[stop] != '"' && s[stop] != '\'' {
		stop++
	}
	return i, stop, false
}

// quotes are the marks a value may stand between. JSON inside JSON escapes
// its own, and a phone or a word processor curls them.
//
//nolint:gochecknoglobals // Read-only lookup table.
var quotes = []struct{ open, shut string }{
	{`\"`, `\"`}, {`"`, `"`}, {`'`, `'`}, {"`", "`"}, {"“", "”"}, {"‘", "’"},
}

// closingQuote returns where shut closes a quoted value in s, or -1 when the
// line ends first. A backslash keeps the mark after it from closing anything.
func closingQuote(s, shut string) int {
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\n':
			return -1
		case strings.HasPrefix(s[i:], shut):
			return i
		case s[i] == '\\':
			i++
		}
	}
	return -1
}

// quoteBefore returns the length of the opening quote that ends at i.
func quoteBefore(s string, i int) int {
	for _, q := range quotes {
		if strings.HasSuffix(s[:i], q.open) {
			return len(q.open)
		}
	}
	return 0
}

// quoteAfter returns the length of the closing quote that starts at i.
func quoteAfter(s string, i int) int {
	for _, q := range quotes {
		if strings.HasPrefix(s[i:], q.shut) {
			return len(q.shut)
		}
	}
	return 0
}

// tokenEnd returns where a value that is going really ends: past the part that
// was judged when it is longer than that.
func tokenEnd(s string, start, stop int, quoted bool) int {
	if quoted || stop-start < maxValue {
		return stop
	}
	for stop < len(s) && !isSpace(s[stop]) && s[stop] != '"' && s[stop] != '\'' {
		stop++
	}
	return stop
}

// secretValue reports whether the value of a label judged g is a secret.
// assigned says it was set with an =, as nobody does in a sentence.
func secretValue(s, value string, stop int, g guess, assigned, quoted bool) bool {
	bare := strings.Trim(value, valueEdges)
	switch strings.ToLower(bare) {
	case "", "null", "none", "nil", "true", "false", "undefined":
		return false
	}
	switch {
	case g == guessPassword && (assigned || quoted):
		return len(value) >= 4
	case g == guessPassword && passwordTalk[strings.ToLower(bare)]:
		// "Password: required for all users" is about passwords and gives none.
		return false
	case g == guessPassword:
		return len(value) >= 6 || len(bare) >= 4 && strings.ContainsAny(bare, "0123456789")
	case assigned && g == guessSecret && (bare[0] == '/' || bare[0] == '~'):
		// PWD is also the folder a shell stands in.
		return looksSecret(value, guessToken)
	case assigned && g >= guessSecret:
		return len(value) >= 4
	case assigned:
		return len(value) >= 6
	case g == guessConfig:
		// "client_secret: rotation runbook" is somebody naming a subject.
		return len(bare) >= 6 && (quoted || !wordFollows(s, stop) || looksSecret(value, guessSecret))
	}
	return looksSecret(value, g)
}

// valueEdges is the punctuation around a value that is not part of it.
const valueEdges = ".,;:!?()[]{}<>*_~\"'`"

// wordFollows reports whether another word stands after i on the same line.
func wordFollows(s string, i int) bool {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i < len(s) && (isLower(s[i]) || isUpper(s[i]))
}

// isLabelByte reports whether c can be part of a label.
func isLabelByte(c byte) bool {
	return isLower(c) || isUpper(c) || isDigit(c) || c == '_' || c == '-' || c == '.'
}

// isLower reports whether c is a lowercase ASCII letter.
func isLower(c byte) bool { return c >= 'a' && c <= 'z' }

// isUpper reports whether c is an uppercase ASCII letter.
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isSpace reports whether c is ASCII white space.
func isSpace(c byte) bool { return c < unicode.MaxASCII && unicode.IsSpace(rune(c)) }
