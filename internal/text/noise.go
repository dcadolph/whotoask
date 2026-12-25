// Telling a secret from a word by its look: how letters, digits, and capitals
// follow one another in it.

package text

import (
	"regexp"
	"strings"
)

// Shapes of ordinary values that mix letters, digits, and signs.
//
//nolint:gochecknoglobals // Compiled once.
var (
	// addressRe matches an email address.
	addressRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[A-Za-z]{2,}$`)
	// ticketRe matches a ticket id.
	ticketRe = regexp.MustCompile(`^#?[A-Za-z][A-Za-z0-9]{0,15}-\d+$`)
	// numberRe matches a version, a date, a time, or any other number in parts.
	numberRe = regexp.MustCompile(`^[vV]?\d+(?:[.:/_-]\d+)+[A-Za-z]{0,3}\d{0,2}$`)
)

// techWords are ordinary words with digits inside them.
//
//nolint:gochecknoglobals // Read-only lookup table.
var techWords = map[string]bool{
	"oauth1": true, "oauth2": true, "oauth20": true, "saml2": true, "sha1": true, "sha224": true,
	"sha256": true, "sha384": true, "sha512": true, "base32": true, "base58": true, "base64": true,
	"base64url": true, "base64encoded": true, "ed25519": true, "x25519": true, "secp256k1": true,
	"rs256": true, "es256": true, "hs256": true, "ps256": true, "aes128": true, "aes256": true,
	"rsa2048": true, "rsa4096": true, "hmacsha256": true, "utf8mb4": true, "log4j2": true,
	"argon2id": true, "http401": true, "http403": true, "python3": true, "ec2instance": true,
	"pkcs11": true, "pkcs12": true, "fido2": true, "k8ssecret": true, "k8ssecrets": true,
}

// looksSecret reports whether a value reads like a credential and not like a
// word, a name, a version, or a ticket id. The surer the label in front of it,
// the less proof it takes.
func looksSecret(value string, g guess) bool {
	v := strings.Trim(value, valueEdges)
	if len(v) < 6 || strings.Contains(v, "://") {
		return false
	}
	if strings.Contains(v, "@") && addressRe.MatchString(v) ||
		len(v) < 64 && (ticketRe.MatchString(v) || numberRe.MatchString(v)) {
		return false
	}
	var lower, upper, digit, sign bool
	for i := range len(v) {
		switch c := v[i]; {
		case isLower(c):
			lower = true
		case isUpper(c):
			upper = true
		case isDigit(c):
			digit = true
		case i > 0 && strings.IndexByte("!@#$%^*+~|\\", c) >= 0:
			sign = true
		}
	}
	if sign && (digit && (lower || upper) || lower && upper) {
		return true
	}
	parts := strings.FieldsFunc(v, func(r rune) bool { return !isWordRune(r) })
	if len(parts) == 1 && digit && !lower && !upper {
		return g >= guessToken
	}
	for _, part := range parts {
		if techWords[strings.ToLower(part)] {
			continue
		}
		letters, digits, turns := mix(part)
		switch {
		case letters == 0 || digits == 0:
			if len(part) >= 16 && isNoise(part) {
				return true
			}
		case len(part) >= 16, len(part) >= 8 && turns >= 2:
			return true
		case g >= guessToken && len(parts) == 1 && digits >= 3:
			return true
		case g >= guessSecret && len(part) >= 6 && !strings.Contains(v, "/"):
			return true
		}
	}
	return false
}

// mix counts the letters and digits of an alphanumeric word and how many times
// one gives way to the other.
func mix(word string) (letters, digits, turns int) {
	for i := range len(word) {
		d := isDigit(word[i])
		if d {
			digits++
		} else {
			letters++
		}
		if i > 0 && d != isDigit(word[i-1]) {
			turns++
		}
	}
	return letters, digits, turns
}

// isNoise reports whether a run of characters changes between small letters,
// capitals, and digits as often as random ones do. Two characters picked at
// random differ in kind about two times in three. In a name made of words, a
// few long words or many short ones, they differ about one time in two at most.
func isNoise(s string) bool {
	kind := func(c byte) int {
		switch {
		case isLower(c):
			return 1
		case isUpper(c):
			return 2
		case isDigit(c):
			return 3
		}
		return 0
	}
	last, pairs, turns := 0, 0, 0
	var seen [4]bool
	for i := range len(s) {
		k := kind(s[i])
		if k == 0 {
			continue
		}
		seen[k] = true
		if last != 0 {
			pairs++
			if k != last {
				turns++
			}
		}
		last = k
	}
	return seen[1] && seen[2] && pairs >= 12 && turns*2 >= pairs
}

// Bounds of a stored term that IsSecretTerm takes for a credential.
const (
	// minNoiseTerm is the shortest term that can be told from an ordinary one.
	minNoiseTerm = 16
	// minNoiseDigits is how many separate runs of digits it needs.
	minNoiseDigits = 3
)

// IsSecretTerm reports whether a stored search term is a credential on its
// own. A term has lost its capitals, its signs, and sometimes its ending, so
// only two shapes can still be told: an AWS access key id, and a run of at
// least sixteen letters and digits with three or more separate runs of digits
// in it. A run of hexadecimal digits stays, since a commit hash, a checksum,
// and a UUID look the same as a hexadecimal key. Shorter runs stay too, which
// covers versions, ticket ids, and the names Kubernetes gives out.
func IsSecretTerm(term string) bool {
	term = strings.ToLower(term)
	if len(term) < minNoiseTerm {
		return false
	}
	digits, runs, hex := 0, 0, true
	for i := range len(term) {
		c := term[i]
		switch {
		case isDigit(c):
			digits++
			if i == 0 || !isDigit(term[i-1]) {
				runs++
			}
		case !isLower(c):
			return false
		case c > 'f':
			hex = false
		}
	}
	if len(term) <= 20 && len(term) >= 18 && digits > 0 &&
		(strings.HasPrefix(term, "akia") || strings.HasPrefix(term, "asia")) {
		return true
	}
	return !hex && digits < len(term) && runs >= minNoiseDigits
}

// HoldsSecret reports whether any word of s is a credential on its own, as
// IsSecretTerm judges it.
func HoldsSecret(s string) bool {
	if len(s) < minNoiseTerm {
		return false
	}
	for _, word := range Tokenize(s) {
		if IsSecretTerm(word) {
			return true
		}
	}
	return false
}
