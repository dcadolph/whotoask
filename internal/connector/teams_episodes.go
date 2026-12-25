package connector

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/text"
	"github.com/dcadolph/whotoask/internal/util"
)

// Episodes returns the threads seen by the most recent Fetch, each channel's
// newest first. It is empty unless TeamsOptions.Episodes was set.
func (t *Teams) Episodes() []episode.Episode { return slices.Clone(t.episodes) }

// threadEpisodes turns the roots of one channel that gained a counted reply
// into thread episodes, newest first and capped per channel. Each is built
// from the whole reply chain, so a thread that gains a reply on a later read
// is remembered whole and not as the new reply alone.
func (t *Teams) threadEpisodes(ch teamsChannel, roots []graph.Message, tenant string) []episode.Episode {
	limit := t.opts.MaxEpisodesPerChannel
	if limit <= 0 {
		limit = defaultMaxEpisodesPerChannel
	}
	out := make([]episode.Episode, 0, len(roots))
	seen := map[string]bool{}
	for _, root := range roots {
		ep, ok := t.threadEpisode(ch, root, tenant)
		if !ok || seen[ep.ID] {
			continue
		}
		seen[ep.ID] = true
		out = append(out, ep)
	}
	slices.SortStableFunc(out, func(a, b episode.Episode) int {
		return cmp.Or(b.Occurred.Compare(a.Occurred), strings.Compare(a.ID, b.ID))
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// threadEpisode builds one thread episode from a root and its replies, oldest
// first. Only messages that would be counted take part: live messages written
// by directory users of the home tenant. It returns false when no reply is
// left, since a root nobody answered is not a conversation.
func (t *Teams) threadEpisode(ch teamsChannel, root graph.Message, tenant string) (episode.Episode, bool) {
	var drops teamsDrops
	var msgs []graph.Message
	var asked model.ID
	if author, ok := teamsAuthor(root, tenant, &drops); ok {
		asked = model.ID(author.ID)
		msgs = append(msgs, root)
	}
	participants := []model.ID{}
	seen := map[model.ID]bool{}
	if asked != "" {
		participants = append(participants, asked)
		seen[asked] = true
	}
	replies := 0
	for _, r := range root.Replies {
		author, ok := teamsAuthor(r, tenant, &drops)
		if !ok {
			continue
		}
		replies++
		msgs = append(msgs, r)
		if id := model.ID(author.ID); !seen[id] {
			seen[id] = true
			participants = append(participants, id)
		}
	}
	if replies == 0 {
		return episode.Episode{}, false
	}
	var occurred time.Time
	for _, m := range msgs {
		if m.CreatedDateTime.After(occurred) {
			occurred = m.CreatedDateTime
		}
	}
	ep := episode.Episode{
		ID:           "teams:" + ch.channel.ID + ":" + root.ID,
		Source:       SourceTeams,
		Kind:         episode.KindThread,
		Place:        ch.name,
		PlaceID:      ch.channel.ID,
		Participants: participants,
		Asked:        asked,
		Occurred:     occurred,
		Permalink:    root.WebURL,
		Messages:     len(msgs),
		Body:         teamsEpisodeText(msgs),
	}
	if t.opts.Archive {
		limit := t.opts.MaxArchiveMessages
		if limit <= 0 {
			limit = defaultMaxArchiveMessages
		}
		ep.Archive = teamsNotes(msgs, limit)
	}
	return ep, true
}

// teamsEpisodeText joins a thread's messages into the text indexed against it,
// each message cut to maxMessageText and the whole to maxEpisodeText. The
// store tokenizes it and drops it.
func teamsEpisodeText(msgs []graph.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		if b.Len() >= maxEpisodeText {
			break
		}
		b.WriteString(text.Cut(teamsText(m), maxMessageText))
		b.WriteString(" ")
	}
	return util.Truncate(strings.TrimSpace(b.String()), maxEpisodeText)
}

// teamsNotes turns a thread's messages into retained notes, oldest first,
// stopping at limit notes or at the archive's size cap. A message with nothing
// to keep is passed over.
func teamsNotes(msgs []graph.Message, limit int) []episode.Note {
	var notes []episode.Note
	kept := 0
	for _, m := range msgs {
		if len(notes) >= limit {
			break
		}
		text := teamsNoteText(m)
		if text == "" {
			continue
		}
		if kept+len(text) > maxArchiveBytes {
			break
		}
		kept += len(text)
		notes = append(notes, episode.Note{
			Author: model.ID(m.Sender().ID),
			At:     m.CreatedDateTime,
			Text:   text,
		})
	}
	return notes
}

// teamsNoteText returns what to retain for one message: its plain text, or a
// line naming what was shared when it carries only attachments. Attachment
// content is never read, only the names Graph gives.
func teamsNoteText(m graph.Message) string {
	if body := teamsText(m); body != "" {
		return text.Cut(body, maxNoteBytes)
	}
	names := make([]string, 0, len(m.Attachments))
	for _, a := range m.Attachments {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return util.Truncate("shared "+strings.Join(names, ", "), maxNoteBytes)
}
