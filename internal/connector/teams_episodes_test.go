package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/fakeapi"
	"github.com/dcadolph/whotoask/internal/model"
)

// testRootText is the plain text of the thread root in testTeamsThreads.
const testRootText = "Ledger cutover The ledger cutover is Friday"

// testTeamsThreads is a tenant with one channel holding a thread two people
// answered, among a bot and a guest, a root nobody answered, and a root only a
// bot answered.
func testTeamsThreads() *fakeapi.Graph {
	fake := testTeamsCompany()
	fake.Teams[0].Channels[0].Messages = []fakeapi.GraphMessage{{
		ID: "r1", Created: testAgo(48 * time.Hour), FromUserID: "u1", Subject: "Ledger cutover",
		HTML: "<p>The <b>ledger</b> cutover is Friday <at>Riley Park</at></p>",
		Replies: []fakeapi.GraphMessage{
			{ID: "x1", Created: testAgo(47 * time.Hour), FromUserID: "u2",
				HTML: "Reconciliation job is ready"},
			{ID: "x2", Created: testAgo(46*time.Hour + 30*time.Minute), HTML: "Build passed"},
			{ID: "x3", Created: testAgo(46 * time.Hour), FromUserID: "g1", FromIdentity: "anonymousGuest",
				HTML: "Guest words stay out"},
			{ID: "x4", Created: testAgo(45 * time.Hour), FromUserID: "u1", HTML: "Thanks, merging now"},
		},
	}, {
		ID: "r2", Created: testAgo(30 * time.Hour), FromUserID: "u2", HTML: "Nobody answered this",
	}, {
		ID: "r3", Created: testAgo(20 * time.Hour), FromUserID: "u1", HTML: "Only a bot answered",
		Replies: []fakeapi.GraphMessage{
			{ID: "y1", Created: testAgo(19 * time.Hour), HTML: "Automated reply"},
		},
	}}
	return fake
}

// testThreadEpisode is the episode testTeamsThreads' answered thread becomes.
func testThreadEpisode() episode.Episode {
	return episode.Episode{
		ID: "teams:c-general:r1", Source: "teams", Kind: episode.KindThread,
		Place: "Payments / General", PlaceID: "c-general",
		Participants: []model.ID{"u1", "u2"}, Asked: "u1", Occurred: testAgo(45 * time.Hour),
		Permalink: "https://teams.example/l/message/r1", Messages: 3,
		Body: testRootText + " Reconciliation job is ready Thanks, merging now",
	}
}

// testLongReplies returns n replies by u2, each one word of size bytes,
// starting an hour after the root of testTeamsThreads.
func testLongReplies(n, size int) []fakeapi.GraphMessage {
	out := make([]fakeapi.GraphMessage, 0, n)
	for i := range n {
		out = append(out, fakeapi.GraphMessage{
			ID: fmt.Sprintf("z%d", i), Created: testAgo(47*time.Hour - time.Duration(i)*time.Minute),
			FromUserID: "u2", HTML: strings.Repeat(string(rune('a'+i)), size),
		})
	}
	return out
}

// TestTeamsEpisodes verifies each thread with a counted reply becomes one
// thread episode built from its whole chain, a root nobody or only an app
// answered does not, and a later read re-emits a thread only when it gained a
// reply.
func TestTeamsEpisodes(t *testing.T) {
	t.Parallel()
	long := testLongReplies(5, 1000)
	longBody := testRootText + " "
	for _, r := range long {
		longBody += r.HTML[:maxMessageText] + " "
	}
	tests := []struct {
		Opts         TeamsOptions
		Change       func(fake *fakeapi.Graph)
		Later        func(fake *fakeapi.Graph, later time.Time)
		WantEpisodes []episode.Episode
	}{{ // Test 0: Episodes off records none.
		Opts: TeamsOptions{},
	}, { // Test 1: The answered thread is one episode; the guest, the app, and mentions stay out.
		Opts: TeamsOptions{Episodes: true}, WantEpisodes: []episode.Episode{testThreadEpisode()},
	}, { // Test 2: A root an app wrote has no asker and no text in the body.
		Opts: TeamsOptions{Episodes: true},
		Change: func(fake *fakeapi.Graph) {
			fake.Teams[0].Channels[0].Messages[0].FromUserID = ""
		},
		WantEpisodes: []episode.Episode{func() episode.Episode {
			ep := testThreadEpisode()
			ep.Asked, ep.Participants, ep.Messages = "", []model.ID{"u2", "u1"}, 2
			ep.Body = "Reconciliation job is ready Thanks, merging now"
			return ep
		}()},
	}, { // Test 3: The per-channel cap keeps the newest thread.
		Opts: TeamsOptions{Episodes: true, MaxEpisodesPerChannel: 1},
		Change: func(fake *fakeapi.Graph) {
			msgs := fake.Teams[0].Channels[0].Messages
			msgs[1].Replies = []fakeapi.GraphMessage{
				{ID: "w1", Created: testAgo(29 * time.Hour), FromUserID: "u1", HTML: "Answered late"},
			}
		},
		WantEpisodes: []episode.Episode{{
			ID: "teams:c-general:r2", Source: "teams", Kind: episode.KindThread,
			Place: "Payments / General", PlaceID: "c-general",
			Participants: []model.ID{"u2", "u1"}, Asked: "u2", Occurred: testAgo(29 * time.Hour),
			Permalink: "https://teams.example/l/message/r2", Messages: 2,
			Body: "Nobody answered this Answered late",
		}},
	}, { // Test 4: Each message is cut to its own cap and the body to the episode cap.
		Opts: TeamsOptions{Episodes: true},
		Change: func(fake *fakeapi.Graph) {
			fake.Teams[0].Channels[0].Messages[0].Replies = long
		},
		WantEpisodes: []episode.Episode{func() episode.Episode {
			ep := testThreadEpisode()
			ep.Participants, ep.Messages, ep.Occurred = []model.ID{"u1", "u2"}, 6, long[4].Created
			ep.Body = longBody[:maxEpisodeText]
			return ep
		}()},
	}, { // Test 5: A later read with a new reply re-emits the thread whole.
		Opts: TeamsOptions{Episodes: true},
		Later: func(fake *fakeapi.Graph, later time.Time) {
			root := &fake.Teams[0].Channels[0].Messages[0]
			root.Replies = append(root.Replies, fakeapi.GraphMessage{
				ID: "x5", Created: later.Add(-time.Hour), FromUserID: "u2", HTML: "Cutover moved to Monday",
			})
		},
		WantEpisodes: []episode.Episode{func() episode.Episode {
			ep := testThreadEpisode()
			ep.Messages, ep.Occurred = 4, testTeamsNow.Add(23*time.Hour)
			ep.Body += " Cutover moved to Monday"
			return ep
		}()},
	}, { // Test 6: A later read after only an edit and a reaction emits nothing.
		Opts: TeamsOptions{Episodes: true},
		Later: func(fake *fakeapi.Graph, later time.Time) {
			fake.Teams[0].Channels[0].Messages[0].Modified = later.Add(-time.Hour)
			fake.Teams[0].Channels[0].Messages[0].Replies[0].Modified = later.Add(-time.Hour)
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsThreads()
			if test.Change != nil {
				test.Change(fake)
			}
			c := newTestTeams(t, fake, test.Opts)
			if _, err := c.Fetch(context.Background()); err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if test.Later != nil {
				later := testTeamsNow.Add(24 * time.Hour)
				test.Later(fake, later)
				opts := test.Opts
				opts.Resume = c.Positions()
				c = newTestTeams(t, fake, opts)
				c.now = func() time.Time { return later }
				if _, err := c.Fetch(context.Background()); err != nil {
					t.Fatalf("second Fetch: %v", err)
				}
			}
			if diff := cmp.Diff(test.WantEpisodes, c.Episodes(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("episodes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTeamsArchive verifies an archive keeps one note per message of the
// thread, oldest first, names what an attachment-only message shared, holds to
// the message, note, and byte caps, and never reads a chat or export path.
func TestTeamsArchive(t *testing.T) {
	t.Parallel()
	rootNote := episode.Note{Author: "u1", At: testAgo(48 * time.Hour), Text: testRootText}
	tests := []struct {
		Opts      TeamsOptions
		Replies   []fakeapi.GraphMessage
		WantNotes []episode.Note
	}{{ // Test 0: Every message of the thread, an attachment-only one as what it shared.
		Opts: TeamsOptions{Episodes: true, Archive: true},
		Replies: []fakeapi.GraphMessage{
			{ID: "x1", Created: testAgo(47 * time.Hour), FromUserID: "u2",
				HTML: "Reconciliation job is ready"},
			{ID: "x2", Created: testAgo(46 * time.Hour), HTML: "Build passed"},
			{ID: "x3", Created: testAgo(45 * time.Hour), FromUserID: "u2",
				HTML: `<attachment id="a1"></attachment>`, Attachments: []string{"plan.pdf", "cutover.xlsx"}},
			{ID: "x4", Created: testAgo(44 * time.Hour), FromUserID: "u1", HTML: "Thanks, merging now"},
		},
		WantNotes: []episode.Note{
			rootNote,
			{Author: "u2", At: testAgo(47 * time.Hour), Text: "Reconciliation job is ready"},
			{Author: "u2", At: testAgo(45 * time.Hour), Text: "shared plan.pdf, cutover.xlsx"},
			{Author: "u1", At: testAgo(44 * time.Hour), Text: "Thanks, merging now"},
		},
	}, { // Test 1: The message cap keeps the oldest.
		Opts: TeamsOptions{Episodes: true, Archive: true, MaxArchiveMessages: 2},
		Replies: []fakeapi.GraphMessage{
			{ID: "x1", Created: testAgo(47 * time.Hour), FromUserID: "u2",
				HTML: "Reconciliation job is ready"},
			{ID: "x4", Created: testAgo(44 * time.Hour), FromUserID: "u1", HTML: "Thanks, merging now"},
		},
		WantNotes: []episode.Note{
			rootNote,
			{Author: "u2", At: testAgo(47 * time.Hour), Text: "Reconciliation job is ready"},
		},
	}, { // Test 2: One long message is cut to the note cap.
		Opts:    TeamsOptions{Episodes: true, Archive: true},
		Replies: testLongReplies(1, 3000),
		WantNotes: []episode.Note{
			rootNote,
			{Author: "u2", At: testAgo(47 * time.Hour), Text: strings.Repeat("a", maxNoteBytes)},
		},
	}, { // Test 3: The byte cap stops the archive before the message that would pass it.
		Opts:    TeamsOptions{Episodes: true, Archive: true},
		Replies: testLongReplies(7, maxNoteBytes-1),
		WantNotes: func() []episode.Note {
			notes := []episode.Note{rootNote}
			for _, r := range testLongReplies(5, maxNoteBytes-1) {
				notes = append(notes, episode.Note{Author: "u2", At: r.Created, Text: r.HTML})
			}
			return notes
		}(),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			fake := testTeamsThreads()
			fake.Teams[0].Channels[0].Messages[0].Replies = test.Replies
			c := newTestTeams(t, fake, test.Opts)
			if _, err := c.Fetch(context.Background()); err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			eps := c.Episodes()
			if len(eps) != 1 {
				t.Fatalf("episodes = %d, want 1", len(eps))
			}
			if diff := cmp.Diff(test.WantNotes, eps[0].Archive); diff != "" {
				t.Errorf("notes mismatch (-want +got):\n%s", diff)
			}
			if n := fake.Calls("/forbidden"); n != 0 {
				t.Errorf("chat or export calls = %d, want 0", n)
			}
		})
	}
}

// TestTeamsNoArchiveKeepsNoText verifies that with the archive off no episode
// holds a note, and an episode as saved holds no sentence of the thread.
func TestTeamsNoArchiveKeepsNoText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Opts TeamsOptions
	}{{ // Test 0: Episodes alone.
		Opts: TeamsOptions{Episodes: true},
	}, { // Test 1: An archive cap set without the archive keeps nothing either.
		Opts: TeamsOptions{Episodes: true, MaxArchiveMessages: 10},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			c := newTestTeams(t, testTeamsThreads(), test.Opts)
			if _, err := c.Fetch(context.Background()); err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			eps := c.Episodes()
			if len(eps) != 1 {
				t.Fatalf("episodes = %d, want 1", len(eps))
			}
			if eps[0].Archived() {
				t.Errorf("episode holds %d notes, want none", len(eps[0].Archive))
			}
			saved, err := json.Marshal(eps)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			for _, sentence := range []string{"ledger cutover is Friday", "Reconciliation job is ready",
				"Thanks, merging now"} {
				if strings.Contains(string(saved), sentence) {
					t.Errorf("saved episode holds %q", sentence)
				}
			}
		})
	}
}
