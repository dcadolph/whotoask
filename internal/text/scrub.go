package text

import (
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/util"
)

// redactedMark replaces each secret found in ingested text. It is a plain
// word on purpose: it tokenizes cleanly, it is greppable in a stored index,
// and it never carries any part of what it replaced.
const redactedMark = "[redacted]"

// secretPattern is one credential shape and how a match of it is rewritten.
type secretPattern struct {
	// re matches the credential as it actually appears in pasted text.
	re *regexp.Regexp
	// keep rebuilds the replacement from the submatches, preserving the parts
	// that are context rather than secret, or returns false when the match is
	// not a secret after all; nil replaces the whole match.
	keep func(sub []string) (string, bool)
	// needs lists fragments one of which every match holds, so text without any
	// of them skips the expression. Empty always runs it.
	needs []string
}

// secretPatterns match credentials as they actually appear in pasted chat and
// ticket text. Each pattern must be specific enough that prose never matches:
// a missed secret is redacted at the next pattern down, but a false positive
// eats someone's sentence. Credentials known only by the label in front of
// them are found by scrubLabeled, and those known only by their look by
// scrubNoise, which run after these.
var secretPatterns = []secretPattern{
	// Private key blocks, PEM and PGP armor and everything inside.
	{needs: []string{"PRIVATE KEY"}, re: regexp.MustCompile(
		`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?` +
			`(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`)},
	// AWS access key ids.
	{needs: []string{"AKIA", "ASIA"}, re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	// GitHub tokens: classic ghp_/gho_/ghu_/ghs_/ghr_ and fine-grained.
	{needs: []string{"gh"}, re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,255}\b`)},
	{needs: []string{"github_pat_"}, re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,255}\b`)},
	// Slack tokens: bot, user, app-level config, legacy, and the xoxc/xoxd
	// session pair, whose cookie half is pasted URL-encoded, hence the wider
	// character class and no trailing boundary to cut a padding "=" loose.
	{needs: []string{"xox"}, re: regexp.MustCompile(`\bxox[abcdeprs]-[A-Za-z0-9%+/=-]{10,255}`)},
	{needs: []string{"xapp-"}, re: regexp.MustCompile(`\bxapp-[A-Za-z0-9-]{10,255}`)},
	// Webhook addresses, where the path is the credential. The host survives.
	{
		needs: []string{"hooks.slack", "webhook.office.com", "/api/webhooks/"},
		re: regexp.MustCompile(`\b(hooks\.slack(?:-gov)?\.com/|[a-z0-9-]+\.webhook\.office\.com/|` +
			`webhook\.office\.com/|discord(?:app)?\.com/api/webhooks/)[^\s"'<>|\\\[\]]{8,}`),
		keep: func(sub []string) (string, bool) { return sub[1] + redactedMark, true },
	},
	// Stripe secret and restricted keys.
	{
		needs: []string{"k_live_", "k_test_"},
		re:    regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{16,255}\b`),
	},
	// OpenAI and Anthropic API keys, prefixed or bare. These are the providers
	// whotoask itself supports, so they are certain to be pasted near it. The
	// dashed tails demand length a hyphenated prose slug never reaches, since
	// "sk-proj-management-plan" is a phrase someone could actually write.
	// The dashed tail is tried first: alternation is leftmost-first, so the
	// other way around a long dashed key would end at its first hyphen and the
	// rest of it would survive.
	{needs: []string{"sk-"}, re: regexp.MustCompile(`\bsk-(?:` +
		`(?:proj|svcacct|admin)-(?:[A-Za-z0-9_-]{60,255}|[A-Za-z0-9_]{20,255})|` +
		`ant-[a-z0-9]{2,10}-[A-Za-z0-9_-]{20,255}|[A-Za-z0-9]{32,255})\b`)},
	// Google API keys, and OAuth client secrets and access tokens.
	{needs: []string{"AIza"}, re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{needs: []string{"GOCSPX-", "ya29."}, re: regexp.MustCompile(`\b(?:GOCSPX-|ya29\.)[A-Za-z0-9_-]{20,}`)},
	// Atlassian, GitLab, npm, PyPI, HashiCorp Vault, Hugging Face, SendGrid, and
	// webhook signing secrets, each known by its prefix.
	{needs: []string{"ATATT", "ATCTT", "ATSTT", "ATBB"}, re: regexp.MustCompile(
		`\bAT(?:ATT|CTT|STT|BB)[A-Za-z0-9+/_-]{20,}(?:=[0-9A-F]{8})?=*`)},
	{needs: []string{"gl"}, re: regexp.MustCompile(
		`\bgl(?:pat|dt|rt|ptt|cbt|oas|soat|ft|imt|agent)-[A-Za-z0-9_.-]{16,}`)},
	{needs: []string{"npm_"}, re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`)},
	{needs: []string{"pypi-"}, re: regexp.MustCompile(`\bpypi-[A-Za-z0-9_-]{50,}`)},
	{needs: []string{"hvs.", "hvb.", "hvr."}, re: regexp.MustCompile(`\bhv[sbr]\.[A-Za-z0-9_-]{20,}`)},
	{needs: []string{"hf_"}, re: regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`)},
	{needs: []string{"SG."}, re: regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`)},
	{needs: []string{"whsec_"}, re: regexp.MustCompile(`\bwhsec_[A-Za-z0-9+/=]{16,}`)},
	// DigitalOcean and Shopify access tokens.
	{needs: []string{"_v1_"}, re: regexp.MustCompile(`\bdo[opr]_v1_[a-f0-9]{32,}`)},
	{needs: []string{"shp"}, re: regexp.MustCompile(`\bshp(?:at|ca|pa|ss|tka)_[A-Fa-f0-9]{24,}`)},
	// JWTs: three dot-separated base64url parts, first decoding to '{"'.
	{needs: []string{"eyJ"}, re: regexp.MustCompile(
		`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)},
	// URL userinfo passwords: https://alice:hunter2@db.example.com, or with no
	// user, as Redis has it. No label and no known prefix, so nothing else here
	// would catch it, and it is one of the commonest paste shapes in incident
	// channels. The scheme and user survive; the password goes. A password
	// normally stops at /, ? and #, and the second pattern takes one that holds
	// them raw.
	{
		needs: []string{"://"},
		re:    regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/:@\[\]"'<>]*:)([^\s/?#"'<>]+)@`),
		keep:  keepUserinfo,
	},
	{
		needs: []string{"://"},
		re:    regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/:@\[\]"'<>]*:)([^\s@"'<>]{3,256})@`),
		keep:  keepUserinfo,
	},
	// Authorization header values. The label and the scheme word survive.
	{
		needs: []string{"uthoriz", "UTHORIZ"},
		re: regexp.MustCompile(`(?i)\b(authorization\\?["']?\s*[:=]\s*\\?["']?` +
			`(?:basic|bearer|token|digest|negotiate|apikey|api-key|key)\s+)([A-Za-z0-9._~+/=:-]{8,})`),
		keep: keepUnlessWord,
	},
	{
		needs: []string{"earer", "EARER", "uthorization:", "UTHORIZATION:"},
		re:    regexp.MustCompile(`(?i)\b((?:bearer|authorization:)\s+)([A-Za-z0-9._~+/=-]{16,})`),
		keep:  keepUnlessWord,
	},
	// Passwords handed to a command: curl -u user:password, --password value.
	// A pair of numbers is a user and group id, not a login.
	{
		needs: []string{"curl", "wget"},
		re:    regexp.MustCompile(`(\s(?:-u|--user|--proxy-user)[\s=]*["']?[^\s:"'/]*:)([^\s"']{3,})`),
		keep: func(sub []string) (string, bool) {
			return sub[1] + redactedMark, !marked(sub[2]) && strings.Trim(sub[2], "0123456789") != ""
		},
	},
	{
		needs: []string{"--"},
		re: regexp.MustCompile(`(\s--(?:[a-z0-9]+-)*(?:password|passwd|token|secret|api-key|access-key|secret-key)` +
			`\s+["']?)([^\s"'-][^\s"']{5,})`),
		keep: func(sub []string) (string, bool) {
			return sub[1] + redactedMark, !marked(sub[2]) && looksSecret(sub[2], guessSecret)
		},
	},
	// A password given in a sentence, when it reads like one: "the password is
	// Winter2026!", but not "the password is wrong".
	{
		needs: []string{" is ", " was "},
		re:    regexp.MustCompile("(?i)\\b((?:password|passphrase|passcode|pwd) (?:is|was) [\"'`]?)([^\\s\"'`]{6,})"),
		keep: func(sub []string) (string, bool) {
			return sub[1] + redactedMark, !marked(sub[2]) && looksSecret(sub[2], guessSecret)
		},
	},
	// The value of an XML element named for a password or a key, as in a Maven
	// settings file. Any other secret or token has to look like one.
	{
		needs: []string{"</"},
		re: regexp.MustCompile(`(?i)(<(?:[a-z][a-z0-9_.-]*[:_.-])?[a-z0-9]*` +
			`(password|passwd|passphrase|api[_-]?key|secret|token)(?:\s[^<>]*)?>\s*(?:<!\[CDATA\[)?)([^\s<>](?:[^<>]{0,254}[^\s<>\]])?)((?:\]\]>)?\s*</)`),
		keep: func(sub []string) (string, bool) {
			known := strings.HasPrefix(strings.ToLower(sub[2]), "pass") && !passwordTalk[strings.ToLower(sub[3])]
			return sub[1] + redactedMark + sub[4], !marked(sub[3]) && len(sub[3]) >= 4 &&
				!strings.HasPrefix(sub[3], "${") && (known || looksSecret(sub[3], guessSecret))
		},
	},
	// Signatures that let anyone holding the link open it.
	{
		needs: []string{"sig=", "ignature="},
		re:    regexp.MustCompile(`([?&](?:sig|X-Amz-Signature|X-Goog-Signature)=)([A-Za-z0-9%+/=_-]{20,})`),
		keep:  func(sub []string) (string, bool) { return sub[1] + redactedMark, true },
	},
}

// keepUserinfo replaces a URL's password, unless what reads as one is a port
// followed by a path that happens to hold an @ further on.
func keepUserinfo(sub []string) (string, bool) {
	port := strings.IndexAny(sub[2], "/?#")
	if marked(sub[2]) || port >= 0 && strings.Trim(sub[2][:port], "0123456789") == "" {
		return "", false
	}
	return sub[1] + redactedMark + "@", true
}

// keepUnlessWord replaces a header value, unless it is a plain word, as in
// "bearer authentication".
func keepUnlessWord(sub []string) (string, bool) {
	plain := strings.Trim(sub[2], "abcdefghijklmnopqrstuvwxyz-./") == ""
	return sub[1] + redactedMark, !plain
}

// marked reports whether a value was already redacted.
func marked(value string) bool { return strings.HasPrefix(value, redactedMark) }

// Scrub replaces credential-shaped substrings with a redaction mark and
// reports how many were found. It runs over every piece of prose whotoask
// ingests, because people paste keys into Slack and tickets, and a
// who-knows-what index must never become a where-the-secrets-are index.
// Scrubbing scrubbed text changes nothing.
func Scrub(s string) (string, int) {
	found := 0
	// Taking one secret out can leave the next one standing where its label
	// points, so text that held any is looked over again.
	for range maxPasses {
		out, n := scrubOnce(s)
		if n == 0 {
			break
		}
		s, found = out, found+n
	}
	return s, found
}

// maxPasses bounds how often one text is looked over. Real text needs two, the
// second finding nothing.
const maxPasses = 8

// scrubOnce looks s over once with every pattern.
func scrubOnce(s string) (string, int) {
	found := 0
	for _, pat := range secretPatterns {
		if len(pat.needs) > 0 &&
			!slices.ContainsFunc(pat.needs, func(need string) bool { return strings.Contains(s, need) }) {
			continue
		}
		var n int
		s, n = pat.scrub(s)
		found += n
	}
	s, labeled := scrubLabeled(s)
	s, noise := scrubNoise(s)
	return s, found + labeled + noise
}

// scrub rewrites every match of the pattern in s and counts them.
func (p secretPattern) scrub(s string) (string, int) {
	var out strings.Builder
	found, last := 0, 0
	for _, at := range p.re.FindAllStringSubmatchIndex(s, -1) {
		with := redactedMark
		if p.keep != nil {
			sub := make([]string, len(at)/2)
			for i := range sub {
				if at[2*i] >= 0 {
					sub[i] = s[at[2*i]:at[2*i+1]]
				}
			}
			var ok bool
			if with, ok = p.keep(sub); !ok {
				continue
			}
		}
		out.WriteString(s[last:at[0]])
		out.WriteString(with)
		last = at[1]
		found++
	}
	if found == 0 {
		return s, 0
	}
	out.WriteString(s[last:])
	return out.String(), found
}

// ScrubWords returns s with every credential taken out and nothing left in its
// place, for text about to be split into subjects: the mark itself would
// become one.
func ScrubWords(s string) string {
	out, found := Scrub(s)
	if found == 0 {
		return s
	}
	return strings.ReplaceAll(out, redactedMark, " ")
}

// Cut returns s cut to at most max bytes, for a source that keeps only the start
// of a long message or page. A credential goes before the cut, since half of
// one no longer looks like a credential and would be kept.
func Cut(s string, max int) string {
	if len(s) > max {
		s, _ = Scrub(s)
	}
	return util.Truncate(s, max)
}
