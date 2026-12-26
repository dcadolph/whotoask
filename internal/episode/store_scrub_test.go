package episode

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
)

// TestAddScrubsSecrets verifies a pasted credential never survives into the
// store: not the searchable terms, and not the archived notes, which are
// quoted back verbatim to whoever asks.
func TestAddScrubsSecrets(t *testing.T) {
	t.Parallel()
	s := New()
	s.Add(Episode{
		ID:     "slack:C1:1",
		Source: "slack",
		Kind:   KindThread,
		Body:   "the fix was setting AKIAIOSFODNN7EXAMPLE and password=hunterthreepassword in the bucket policy",
		Archive: []Note{{
			Author: "jo@corp.com",
			At:     time.Now(),
			Text:   "use password=hunter2superpassword and token ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
		}},
	})
	ep, ok := s.Episode("slack:C1:1")
	if !ok {
		t.Fatal("episode not stored")
	}
	for _, secret := range []string{
		"AKIAIOSFODNN7EXAMPLE", "hunter2superpassword", "ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
	} {
		if strings.Contains(ep.Body, secret) {
			t.Errorf("body kept %q", secret)
		}
		for _, n := range ep.Archive {
			if strings.Contains(n.Text, secret) {
				t.Errorf("archive note kept %q", secret)
			}
		}
	}
	if len(ep.Archive) == 0 || !strings.Contains(ep.Archive[0].Text, "password=[redacted]") {
		t.Errorf("archive note = %+v, want the label kept and the value redacted", ep.Archive)
	}
	// The body is dropped after indexing, so its real exposure is the search
	// terms built from it; a secret there is findable by anyone who greps the
	// stored file.
	for term := range s.postings {
		if strings.Contains(term, "akiaiosfodnn7example") ||
			strings.Contains(term, "hunterthreepassword") ||
			strings.Contains(term, "hunter2superpassword") {
			t.Errorf("search term %q carries a pasted secret", term)
		}
	}
	if _, ok := s.postings["bucket"]; !ok {
		t.Error("the conversation's own words were not indexed; scrubbing ate the discussion")
	}
}

// testPassword is a password in words, as nobody would tell it from any other
// term once it stands alone.
const testPassword = "correcthorsebattery"

// TestAddScrubsTitleAndPlace checks a credential in the subject line or the
// place of a conversation is not stored, since both are shown as they are.
func TestAddScrubsTitleAndPlace(t *testing.T) {
	t.Parallel()
	s := New()
	s.Add(Episode{
		ID: "jira:OPS-1", Place: "token: 9775a026f1ca7d1c6c5af9d94d9595a4",
		Title: "OPS-1 Rotate DB_PASSWORD=" + testPassword,
	})
	ep, _ := s.Episode("jira:OPS-1")
	if ep.Title != "OPS-1 Rotate DB_PASSWORD=[redacted]" || ep.Place != "token: [redacted]" {
		t.Errorf("title, place = %q, %q, want the credentials redacted", ep.Title, ep.Place)
	}
	if len(s.postings[text.Stem(testPassword)]) > 0 {
		t.Error("the password in the title is a search term")
	}
}

// TestScrubStored checks a store written before a credential's shape was known
// loses it from the title, the kept messages, and the search terms, keeps every
// other word, and has nothing left to lose the second time.
func TestScrubStored(t *testing.T) {
	t.Parallel()
	const key = "wj4lrxutnf3mik7mdeng"
	s := New()
	title, note := "Rotate DB_PASSWORD="+testPassword, "set DB_PASSWORD="+testPassword+" in the vault"
	archive := []Note{{Author: "jo@corp.com", Text: "which bucket"}, {Author: "sam@corp.com", Text: note}}
	s.episodes["a"] = &Episode{ID: "a", Title: title, Archive: archive, Participants: []model.ID{"jo@corp.com"}}
	s.episodes["b"] = &Episode{ID: "b", Title: "Rotate the ledger certificates"}
	for id, words := range map[string]string{
		"a": title + " " + note + " which bucket", "b": "rotate the ledger certificates " + key,
	} {
		for _, term := range text.Terms(words) {
			if s.postings[term] == nil {
				s.postings[term] = make(map[string]float64)
			}
			s.postings[term][id]++
		}
	}
	s.rebuildTerms()

	if !s.ScrubStored() {
		t.Fatal("ScrubStored found nothing")
	}
	ep, _ := s.Episode("a")
	if ep.Title != "Rotate DB_PASSWORD=[redacted]" || ep.Archive[1].Text != "set DB_PASSWORD=[redacted] in the vault" {
		t.Errorf("episode = %+v, want the password redacted", ep)
	}
	if archive[1].Text != note {
		t.Error("ScrubStored wrote to the messages it was given")
	}
	for _, term := range []string{text.Stem(testPassword), text.Stem(key)} {
		if len(s.postings[term]) > 0 || slices.Contains(s.termsOf["a"], term) || slices.Contains(s.termsOf["b"], term) {
			t.Errorf("search term %q survived", term)
		}
	}
	for word, want := range map[string]int{"rotate": 2, "vault": 1, "bucket": 1, "ledger": 1} {
		if got := len(s.postings[text.Stem(word)]); got != want {
			t.Errorf("%q finds %d conversations, want %d", word, got, want)
		}
	}
	if s.ScrubStored() {
		t.Error("a second ScrubStored found something")
	}
}
