package text

import (
	"strings"
	"testing"
	"time"
)

// pastedSecrets are credentials the way people paste them, each with the part
// that must not survive. Values that a push protection scanner would take for
// real are put together at run time.
func pastedSecrets() []struct{ Name, In, Secret string } {
	r := func(s string, n int) string { return strings.Repeat(s, n) }
	const awsKey = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	return []struct{ Name, In, Secret string }{
		{"environment line", "export AWS_SECRET_ACCESS_KEY=" + awsKey, "wJalrXUtnFEMI"},
		{"AWS credentials file", "aws_secret_access_key = " + awsKey, "EXAMPLEKEY"},
		{"password with a prefix", "DB_PASSWORD=Correct-Horse9", "Horse9"},
		{"password in YAML", "POSTGRES_PASSWORD: Correct-Horse9", "Horse9"},
		{"password with a suffix", "PASSWORD_PROD=correcthorse", "correcthorse"},
		{"short password", "MYSQL_PWD=root1", "root1"},
		{"camel case label", "dbPassword: correcthorse", "correcthorse"},
		{"dotted label", "spring.datasource.password=correcthorse", "correcthorse"},
		{"quoted environment line", "export POSTGRES_PASSWORD='correct horse battery'", "horse"},
		{"API key", "DATADOG_API_KEY=0123456789abcdef0123456789abcdef", "0123456789abcdef"},
		{"API key as two words", "API key: 0123456789abcdef0123456789abcdef", "0123456789abcdef"},
		{"token with a prefix", "JIRA_TOKEN=9775a026f1ca7d1c6c5af9d94d9595a4", "9775a026"},
		{"token with a colon", "token: 9775a026f1ca7d1c6c5af9d94d9595a4", "9775a026"},
		{"short token", "token: abc123", "abc123"},
		{"secret with a colon", "the secret: hunter2", "hunter2"},
		{"JSON password", `{"user":"svc","password":"Correct-Horse9"}`, "Horse9"},
		{"JSON password with a space", `{"password" : "correct horse"}`, "horse"},
		{"JSON inside JSON", `{"body":"{\"password\":\"correcthorse\"}"}`, "correcthorse"},
		{"JSON password with a quote in it", `"password": "correct\"horse"`, "horse"},
		{"JSON client secret", `"client_secret": "Q8xyz~abcdefghijklmnop"`, "Q8xyz"},
		{"Ruby hash", `:password => "correcthorse"`, "correcthorse"},
		{"quoted value with spaces", `password: 'Correct Horse Battery9'`, "Horse"},
		{"curled quotes", "password: “correct horse”", "horse"},
		{"code font", "password: `correcthorse`", "correcthorse"},
		{"bold label", "*password:* correcthorse", "correcthorse"},
		{"next line", "password:\ncorrecthorse", "correcthorse"},
		{"connection string", "Server=db;User=svc;Password=Correct-Horse9;", "Horse9"},
		{"in a sentence", "the password is Winter2026! for now", "Winter2026"},
		{"command flag", "docker login -u svc --password correcthorse9", "correcthorse9"},
		{"URL with a user", "postgres://svc:Correct-Horse9@db.corp/x", "Horse9"},
		{"URL with no user", "redis://:Correct-Horse9@cache.corp:6379/0", "Horse9"},
		{"URL password with a slash", "postgres://svc:Corr/ect9Horse@db.corp/x", "ect9Horse"},
		{"URL password with an at sign", "https://svc:p@ssw0rd@db.corp/x", "ssw0rd"},
		{"basic header", "Authorization: Basic c3ZjOkNvcnJlY3QtSG9yc2U5", "c3ZjOkNvcnJl"},
		{"bearer header in JSON", `"Authorization": "Bearer abcdef0123456789"`, "abcdef0123456789"},
		{"token header", "Authorization: Token token=y_NbAkKc66ryYTWUXYEu", "y_NbAkKc66ryYTWUXYEu"},
		{"curl login", "curl -u svc:Correct-Horse9 https://x", "Horse9"},
		{"curl long login", "curl -s --user 'svc:Correct-Horse9' https://x", "Horse9"},
		{"npm token", "npm_" + r("aB3d", 9), "aB3daB3d"},
		{"npm config", "//registry.npmjs.org/:_authToken=" + r("aB3d", 9), "aB3daB3d"},
		{"npm basic config", "_auth=c3ZjOkNvcnJlY3Q=", "c3ZjOkNvcnJl"},
		{"Atlassian token", "ATATT3xFfGF0" + r("aB3d", 40) + "=1A2B3C4D", "1A2B3C4D"},
		{"GitLab token", "glpat-" + r("aB3d", 5), "aB3daB3d"},
		{"GitHub fine-grained token", "github_pat_11ABCDEFG0" + r("aB3d", 5) + "_" + r("aB3d", 14), "aB3daB3d"},
		{"Slack rotated token", "xoxe.xoxp-1-" + r("aB3d", 20), "aB3daB3d"},
		{"Slack webhook", "https://hooks.slack" + ".com/services/T000/B000/" + r("aB3d", 6), "aB3daB3d"},
		{"Teams webhook", "https://acme.webhook.office" + ".com/webhookb2/" + r("ab3d", 9), "ab3dab3d"},
		{"webhook signing secret", "whsec_" + r("aB3d", 8), "aB3daB3d"},
		{"Google OAuth secret", "GOCSPX-" + r("aB3d", 7), "aB3daB3d"},
		{"Vault token", "hvs." + r("aB3d", 8), "aB3daB3d"},
		{"PGP private key", "-----BEGIN PGP PRIVATE KEY BLOCK-----\nlQOYBF\n-----END PGP PRIVATE KEY BLOCK-----", "lQOYBF"},
		{"Azure storage key", "AccountName=x;AccountKey=" + r("aB3d", 21) + "Q==", "aB3daB3d"},
		{"shared link signature", "https://x.blob.core.windows.net/a?sv=1&sig=" + r("aB3d", 11) + "%3D", "aB3daB3d"},
		{"AWS secret key with no label", "and the other half is kX9vT2mQ7rLw4ZpB8nYc/3HsJ6dGfUe5AaNiO1+x", "kX9vT2mQ7r"},
		{"key with no label", "use qJ4lrXUtnF3MI7K8MD9ENG2x for it", "qJ4lrXUtnF3MI"},
		{"password in the past", "the password was Winter2026! until Monday", "Winter2026"},
		{"XML password", "<server><username>svc</username><password>correcthorse</password></server>", "correcthorse"},
		{"XML password with a namespace", `<ns:dbPassword type="text"> Correct Horse </ns:dbPassword>`, "Horse"},
		{"XML password in CDATA", "<password><![CDATA[correcthorse]]></password>", "correcthorse"},
		{"XML token", "<apiToken>y_NbAkKc66ryYTWUXYEu</apiToken>", "y_NbAkKc66ryYTWUXYEu"},
		{"password before a word", "password: swordfish for the staging box", "swordfish"},
		{"DigitalOcean token", "dop" + "_v1_" + r("ab3d", 16), "ab3dab3d"},
		{"Shopify token", "shp" + "at_" + r("ab3d", 8), "ab3dab3d"},
		{"value longer than any label looks for", "password=" + r("aB3d", 200), "aB3daB3d"},
	}
}

// TestScrubTakesPastedSecrets checks a credential goes in every shape people
// paste one in, that scrubbing what is left changes nothing, and that a word
// around it stays.
func TestScrubTakesPastedSecrets(t *testing.T) {
	t.Parallel()
	for _, test := range pastedSecrets() {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			in := "staging needs it\n" + test.In + "\nthe ledger works"
			out, found := Scrub(in)
			if strings.Contains(out, test.Secret) || found == 0 {
				t.Errorf("Scrub(%q) = %q, %d found, want %q gone", in, out, found, test.Secret)
			}
			if !strings.HasPrefix(out, "staging needs it\n") || !strings.HasSuffix(out, "\nthe ledger works") {
				t.Errorf("Scrub(%q) = %q, want the lines around it kept", in, out)
			}
			if again, n := Scrub(out); again != out || n != 0 {
				t.Errorf("scrubbing again found %d and gave %q, want %q unchanged", n, again, out)
			}
			if words := ScrubWords(in); strings.Contains(words, "redacted") || strings.Contains(words, test.Secret) {
				t.Errorf("ScrubWords = %q, want neither the secret nor a mark", words)
			}
		})
	}
}

// TestScrubKeepsWords checks ordinary titles and sentences pass through whole,
// even where a word in them is also a label for a credential.
func TestScrubKeepsWords(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		"auth: terraform module for okta",
		"auth: refactor SAML login flow",
		"auth: oauth2 device flow",
		"auth(oidc): sha256 signing for tokens",
		"auth: OPS-1234 follow up",
		"auth: 2026-12-01 outage notes",
		"auth: v2.14.1 rollout",
		"auth: ada@corp.com cannot sign in",
		"auth: http://wiki.corp/login-guide explains it",
		"auth: checkout-service-v2 needs a new route",
		"Token: refresh flow",
		"token: base64url encoding of the header",
		"token: JWT-based sessions",
		"access token: rotation runbook",
		"API key: rotation runbook",
		"api_token: rotation design",
		"client_secret: rotation runbook",
		"secret: rotation runbook",
		"secret: vault-prod-2 is the new cluster",
		"pwd: /srv/billing/deploy",
		"PWD=/srv/billing/deploy",
		"secret santa: sign up by Friday",
		"password reset",
		"password reset: users never get the email",
		"passwordless: rollout plan",
		"password_policy: twelve characters",
		"the password is wrong",
		"the password is case-sensitive",
		"bearer authentication for the partner API",
		"Authorization: basic authentication is going away",
		"primary_key: customer_id, partition_key: tenant",
		"key: value pairs",
		"tokens: 4096 per request",
		"author: Ada Park, reviewers: two",
		"sk-learn pipelines and the AKIA prefix",
		"see commit 7e6d740c3378efe650d930715173e0d423a6c63a",
		"image@sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"pod checkout-api-7d9f8b6c5d-x2k4q restarted",
		"TestRefreshReadsEveryCommitThatWasMergedSince42 fails",
		"SHA256WithRSA2048AndMGF1 and TestX509CertWithRSA2048AndSHA256Signature",
		"testFloat32x16ConvertLoToInt64x2 is slow",
		"https://db.corp.com:8080/x?owner=ada@corp.com",
		"docker run -u 1000:1000 curl",
		"Password: required for all users",
		"Password: Optional",
		"password: minimum twelve characters",
		"the password was changed on Monday",
		"the password was incorrect",
		"<password>required</password> in the form",
		"<token>JWT-based</token> sessions",
		"<password>${env.DB_PASSWORD}</password>",
		"the map crashed at 0xb5c0fbcfec4d3b2f again",
		"0xE1EBCE4DC7F16DFC and 0x2c17b6a6ed39d76b",
		"send it to 0x52908400098527886E0F7030069857D2E4169EE7",
		"send it to 0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed",
	} {
		if out, found := Scrub(in); out != in || found != 0 {
			t.Errorf("Scrub(%q) = %q, %d found, want it unchanged", in, out, found)
		}
	}
}

// TestScrubIsLinear checks text built to make the scan look far from every
// position is still scrubbed quickly: a scan that went back over it would take
// minutes.
func TestScrubIsLinear(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{
		"token:", `token:"`, "a:", "=", "password=", "http://a:", "<password>", "<a password", "eyJ", "-----BEGIN PRIVATE KEY", "aB3d", "curl -u a", "_-.",
	} {
		in := strings.Repeat(unit, 1<<19/len(unit))
		start := time.Now()
		Scrub(in)
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("half a megabyte of %q took %v", unit, took)
		}
	}
}

// TestIsSecretTerm checks which stored terms are taken for credentials on
// their own, lowercase and with their signs gone.
func TestIsSecretTerm(t *testing.T) {
	t.Parallel()
	for term, want := range map[string]bool{
		"akiaiosfodnn7example":   true,
		"akiaiosfodnn7exampl":    true,
		"xb3dxb3dxb3dxb3dxb3d":   true,
		"wj4lrxutnf3mik7mdeng":   true,
		"kubernetes":             false,
		"0xb5c0fbcfec4d3b2f":     false,
		"0xb5c0fbcfec4d3b2z":     true,
		"asiapacificoperation":   false,
		"internationalization":   false,
		"20261201":               false,
		"1234567890123456":       false,
		"sha256withrsa2048pkcs1": false,
		"v1alpha1":               false,
		"utf8mb4unicodeci":       false,
		"7d9f8b6c5d":             false,
		"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08": false,
		"7e6d740c3378efe650d930715173e0d423a6c63a":                         false,
		"migration20261201ledgertable":                                     false,
	} {
		if got := IsSecretTerm(term); got != want {
			t.Errorf("IsSecretTerm(%q) = %v, want %v", term, got, want)
		}
	}
	if !HoldsSecret("rotate AKIAIOSFODNN7EXAMPLE") || HoldsSecret("rotate the ledger certificates") {
		t.Error("HoldsSecret does not judge a phrase by its words")
	}
}
