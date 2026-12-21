package connector

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/model"
)

const (
	// SourceTeams is the source name on every record the Teams connector writes.
	SourceTeams = "teams"
	// teamsMaxConsecFailed stops a run only when many channels in a row could not
	// be read, which means the tenant is throttling or out of reach, not one channel.
	teamsMaxConsecFailed = 5
	// teamsWorkers is how many channels are read at once. Microsoft allows an app
	// 20 message requests a second in one tenant, and four channels at the pace
	// stay far below it.
	teamsWorkers = 4
	// teamsFeedMonths is how far back a channel's change feed is trusted. Microsoft
	// keeps eight months, so this stays a month inside it.
	teamsFeedMonths = 7
	// teamsQuiet is how far behind its own start a read places the cursor of a
	// channel with nothing newer. A cursor left on the newest message would bring
	// that message's whole thread back on every read.
	teamsQuiet = time.Hour
)

// TeamsOptions configures the Microsoft Teams connector.
type TeamsOptions struct {
	// IncludePrivate also reads private and shared channels the signed-in
	// person belongs to.
	IncludePrivate bool
	// SinceDays bounds history age; zero uses the default.
	SinceDays int
	// MaxMessages caps messages read per channel, roots plus replies; zero uses
	// the default.
	MaxMessages int
	// MaxChannels caps channels read, in team then channel name order; zero
	// means all.
	MaxChannels int
	// Episodes records each thread, so whotoask can point back at it.
	Episodes bool
	// MaxEpisodesPerChannel caps episodes kept per channel; zero uses the default.
	MaxEpisodesPerChannel int
	// Archive retains each thread's text, not just a link to it.
	Archive bool
	// MaxArchiveMessages caps retained messages per thread; zero uses the default.
	MaxArchiveMessages int
	// Resume holds where an earlier read stopped in each channel, keyed by
	// channel id. A channel missing from it is read over the whole window.
	Resume map[string]Position
	// Log receives progress lines; nil discards them.
	Log io.Writer
}

// withDefaults fills zero fields with defaults.
func (o TeamsOptions) withDefaults() TeamsOptions {
	if o.SinceDays <= 0 {
		o.SinceDays = defaultSinceDays
	}
	if o.MaxMessages <= 0 {
		o.MaxMessages = defaultMaxMessages
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	o.Log = &lockedWriter{w: o.Log}
	return o
}

// Teams is a Source that reads the channels of the teams the signed-in person
// belongs to. Chats are never read.
type Teams struct {
	// client calls Microsoft Graph.
	client *graph.Client
	// opts holds the resolved read bounds.
	opts TeamsOptions
	// now reads the clock.
	now func() time.Time
	// episodes holds the threads seen by the last Fetch.
	episodes []episode.Episode
	// positions holds where the last Fetch stopped in each channel it read.
	positions map[string]Position
	// skipped names the channels the last Fetch could not read, and the teams
	// whose channels it could not list.
	skipped []string
}

// NewTeams returns a Teams connector over client.
func NewTeams(client *graph.Client, opts TeamsOptions) *Teams {
	if client == nil {
		panic("connector.NewTeams: client required")
	}
	return &Teams{client: client, opts: opts.withDefaults(), now: time.Now}
}

// Ping confirms the sign-in works with one cheap call.
func (t *Teams) Ping(ctx context.Context) error {
	_, err := t.client.TenantID(ctx)
	return err
}

// Positions returns where the most recent Fetch stopped in each channel it
// read to the end, keyed by channel id.
func (t *Teams) Positions() map[string]Position { return clonePositions(t.positions) }

// Skipped names the channels the most recent Fetch could not read, and the teams
// whose channels it could not list, because of throttling or an outage.
func (t *Teams) Skipped() []string { return slices.Clone(t.skipped) }

// teamsChannel is one channel to read, with the name it is indexed under.
type teamsChannel struct {
	// teamID is the channel's team.
	teamID string
	// name is "Team / Channel".
	name string
	// channel is the channel itself.
	channel graph.Channel
	// archived reports that the channel or its team takes no new posts.
	archived bool
}

// teamsPost is one counted message.
type teamsPost struct {
	// author is the sender's directory object id.
	author string
	// authorName is the sender's name as the message gave it.
	authorName string
	// text is the message's plain text.
	text string
	// created is when it was sent.
	created time.Time
}

// teamsDrops counts messages left out of a read, by why.
type teamsDrops struct {
	// apps counts messages an app or bot sent.
	apps int
	// outsiders counts messages from guests, anonymous users, and other tenants.
	outsiders int
}

// Fetch reads the channels of the signed-in person's teams and returns person,
// text, and channel records. Each author is looked up once for an email and a
// chat link.
func (t *Teams) Fetch(ctx context.Context) ([]Record, error) {
	tenant, err := t.client.TenantID(ctx)
	if err != nil {
		return nil, fmt.Errorf("teams tenant: %w", err)
	}
	t.skipped = nil
	channels, lastFailure, err := t.channels(ctx, tenant)
	if err != nil {
		return nil, err
	}
	start := t.now()
	reads, failure, err := t.readChannels(ctx, channels, tenant, start)
	if err != nil {
		return nil, err
	}
	if failure != nil {
		lastFailure = failure
	}
	t.positions = make(map[string]Position)
	t.episodes = nil
	var records []Record
	authors := map[string]string{}
	var drops teamsDrops
	read := 0
	for i, r := range reads {
		switch r.outcome {
		case teamsUnread:
			t.skipped = append(t.skipped, channels[i].name)
			continue
		case teamsNoAccess:
			continue
		}
		read++
		t.positions[channels[i].channel.ID] = r.position
		for id, name := range r.authors {
			if _, ok := authors[id]; !ok {
				authors[id] = name
			}
		}
		records = append(records, r.records...)
		t.episodes = append(t.episodes, r.episodes...)
		drops.apps += r.drops.apps
		drops.outsiders += r.drops.outsiders
	}
	if drops.apps > 0 || drops.outsiders > 0 {
		fmt.Fprintf(t.opts.Log, "teams: left out %d messages from apps and %d from guests or other tenants\n",
			drops.apps, drops.outsiders)
	}
	if read == 0 && len(t.skipped) > 0 {
		return nil, fmt.Errorf("teams: no channel could be read: %w", lastFailure)
	}
	if len(t.skipped) > 0 {
		fmt.Fprintf(t.opts.Log,
			"teams: %d channels or whole teams could not be read this time; the next refresh picks "+
				"each one up where it stopped\n", len(t.skipped))
	}
	return append(t.people(ctx, tenant, authors), records...), nil
}

// teamsOutcome is how the read of one channel ended.
type teamsOutcome int

const (
	// teamsUnread is a channel that failed or was never reached, kept for a retry.
	teamsUnread teamsOutcome = iota
	// teamsNoAccess is a channel the signed-in person cannot read.
	teamsNoAccess
	// teamsRead is a channel read to its end.
	teamsRead
)

// teamsResult is what reading one channel gave. It holds the records made from
// the messages and not the messages, so a long read keeps little in memory.
type teamsResult struct {
	// outcome is how the read ended. The rest is set only for teamsRead.
	outcome teamsOutcome
	// records are the channel's record and its authors' text records.
	records []Record
	// episodes are the channel's threads.
	episodes []episode.Episode
	// authors maps each author's id to the name their first message gave.
	authors map[string]string
	// position is where the next read of the channel resumes.
	position Position
	// drops counts the messages left out.
	drops teamsDrops
}

// readChannels reads channels, a few at a time, and returns one result for each
// in the same order, with the last failure that was not a matter of access.
// Microsoft limits how fast one channel is read, and the client keeps that pace
// within each, so reading several at once fills the waits. Too many failures
// with no channel read between them stop the run and leave the rest unread.
func (t *Teams) readChannels(ctx context.Context, channels []teamsChannel, tenant string, start time.Time,
) ([]teamsResult, error, error) {
	window := start.AddDate(0, 0, -t.opts.SinceDays)
	results := make([]teamsResult, len(channels))
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	var lastFailure error
	consecFailed := 0
	stopped := false
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, teamsWorkers)
	for i, ch := range channels {
		select {
		case sem <- struct{}{}:
		case <-runCtx.Done():
			continue
		}
		wg.Add(1)
		go func(i int, ch teamsChannel) {
			defer wg.Done()
			defer func() { <-sem }()
			res, n, err := t.readOne(runCtx, ch, tenant, window, start)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				consecFailed = 0
				results[i] = res
				fmt.Fprintf(t.opts.Log, "teams: indexed %s (%d messages)\n", ch.name, n)
			case runCtx.Err() != nil:
			case teamsUnreadable(err):
				consecFailed = 0
				results[i].outcome = teamsNoAccess
				fmt.Fprintf(t.opts.Log, "teams: skipping %s: %v\n", ch.name, err)
			default:
				consecFailed++
				lastFailure = err
				fmt.Fprintf(t.opts.Log, "teams: could not read %s, skipping it: %v\n", ch.name, err)
				if consecFailed >= teamsMaxConsecFailed {
					stopped = true
					stop()
				}
			}
		}(i, ch)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("teams messages: %w", err)
	}
	if stopped {
		fmt.Fprintf(t.opts.Log, "teams: %d channels in a row could not be read, so the read stopped early\n",
			consecFailed)
	}
	return results, lastFailure, nil
}

// readOne reads one channel and turns its messages into records and episodes.
// It also returns how many messages counted.
func (t *Teams) readOne(ctx context.Context, ch teamsChannel, tenant string, window, start time.Time,
) (teamsResult, int, error) {
	res := teamsResult{outcome: teamsRead, authors: map[string]string{}}
	posts, threads, pos, err := t.readChannel(ctx, ch, tenant, window, start, &res.drops)
	if err != nil {
		return teamsResult{}, 0, err
	}
	res.position = pos
	for _, p := range posts {
		if _, ok := res.authors[p.author]; !ok {
			res.authors[p.author] = p.authorName
		}
	}
	chRec, authorText, authorLatest := teamsChannelRecord(ch, posts)
	res.records = append([]Record{chRec}, teamsAuthorRecords(authorText, authorLatest)...)
	if t.opts.Episodes {
		res.episodes = t.threadEpisodes(ch, threads, tenant)
	}
	return res, len(posts), nil
}

// channels lists the channels to read in team then channel name order. Teams
// from another tenant are skipped, a name two teams share carries the first
// four characters of each team's id, and private and shared channels are read
// only when asked for. A team whose channels could not be listed counts as
// skipped unless the person has no access to it, and the last such failure is
// returned beside the channels.
func (t *Teams) channels(ctx context.Context, tenant string) (out []teamsChannel, lastFailure, err error) {
	teams, err := t.client.JoinedTeams(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("teams joined teams: %w", err)
	}
	home := teams[:0:0]
	names := map[string]int{}
	for _, tm := range teams {
		if tm.TenantID != "" && tm.TenantID != tenant {
			fmt.Fprintf(t.opts.Log, "teams: skipping %s, which belongs to another tenant\n", tm.DisplayName)
			continue
		}
		home = append(home, tm)
		names[strings.ToLower(tm.DisplayName)]++
	}
	for _, tm := range home {
		teamName := tm.DisplayName
		if names[strings.ToLower(teamName)] > 1 {
			teamName = fmt.Sprintf("%s (%s)", teamName, tm.ID[:min(4, len(tm.ID))])
		}
		chans, err := t.client.Channels(ctx, tm.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, fmt.Errorf("teams channels for %s: %w", teamName, err)
			}
			if !teamsUnreadable(err) {
				t.skipped = append(t.skipped, teamName)
				lastFailure = err
			}
			fmt.Fprintf(t.opts.Log, "teams: could not list the channels of %s: %v\n", teamName, err)
			continue
		}
		for _, ch := range chans {
			if !t.wanted(ch, tenant) {
				continue
			}
			out = append(out, teamsChannel{teamID: tm.ID, name: teamName + " / " + ch.DisplayName, channel: ch,
				archived: tm.IsArchived || ch.IsArchived})
		}
	}
	slices.SortStableFunc(out, func(a, b teamsChannel) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)),
			strings.Compare(a.channel.ID, b.channel.ID))
	})
	fmt.Fprintf(t.opts.Log, "teams: %d teams, %d channels\n", len(home), len(out))
	if t.opts.MaxChannels > 0 && len(out) > t.opts.MaxChannels {
		fmt.Fprintf(t.opts.Log, "teams: stopping at %d channels (cap)\n", t.opts.MaxChannels)
		out = out[:t.opts.MaxChannels]
	}
	return out, lastFailure, nil
}

// wanted reports whether a channel is read: a standard channel always, a
// private or shared one only when asked for, a channel hosted in another
// tenant never, and anything Graph could not name never.
func (t *Teams) wanted(ch graph.Channel, tenant string) bool {
	if ch.TenantID != "" && ch.TenantID != tenant {
		return false
	}
	switch ch.MembershipType {
	case "standard":
		return true
	case "private", "shared":
		return t.opts.IncludePrivate
	default:
		return false
	}
}

// readChannel reads one channel's messages created at or after the later of
// the window and the channel's previous cursor, and returns them with the
// position the next read resumes from. A read that resumes asks the channel's
// change feed. Any other pages the listing, newest first, and stops at the first
// root whose chain is older than the bound. A new reply does not move an old root
// up the listing, so a read that stopped there asks the change feed for the older
// roots that changed since. Every message moves the position, counted or not, so a channel of app alerts is not
// read whole each time. A channel that lists oldest first is read whole. When
// episodes are asked for it also returns each root that gained a counted reply,
// with its whole reply chain oldest first.
func (t *Teams) readChannel(ctx context.Context, ch teamsChannel, tenant string, window, start time.Time,
	drops *teamsDrops,
) ([]teamsPost, []graph.Message, Position, error) {
	prev := t.opts.Resume[ch.channel.ID]
	bound := window
	if prev.Cursor.After(bound) {
		bound = prev.Cursor
	}
	b := newBoundary(prev, start, 0)
	var posts []teamsPost
	var threads []graph.Message
	var firstChain time.Time
	roots, whole, capped := 0, false, false
	listed, stopped := map[string]bool{}, false
	count := func(m graph.Message, key string) bool {
		if m.CreatedDateTime.Before(bound) {
			return true
		}
		if b.counted(key, m.CreatedDateTime) {
			return true
		}
		author, ok := teamsAuthor(m, tenant, drops)
		if !ok {
			return true
		}
		posts = append(posts, teamsPost{
			author: author.ID, authorName: author.DisplayName, text: teamsText(m),
			created: m.CreatedDateTime,
		})
		if len(posts) >= t.opts.MaxMessages {
			capped = true
			return false
		}
		return true
	}
	take := func(root graph.Message) bool {
		if !count(root, root.ID) {
			return false
		}
		replies := slices.Clone(root.Replies)
		slices.SortStableFunc(replies, func(a, b graph.Message) int {
			return a.CreatedDateTime.Compare(b.CreatedDateTime)
		})
		before, more := len(posts), true
		for _, r := range replies {
			if more = count(r, root.ID+"/"+r.ID); !more {
				break
			}
		}
		if t.opts.Episodes && len(posts) > before {
			root.Replies = replies
			threads = append(threads, root)
		}
		return more
	}
	// fromFeed takes the roots that changed since a time and were not listed.
	hasFeed := true
	fromFeed := func(since time.Time) error {
		changed, ok, err := t.changed(ctx, ch, since)
		hasFeed = ok
		for _, root := range changed {
			if !listed[root.ID] && !take(root) {
				break
			}
		}
		return err
	}
	reach := start.AddDate(0, -teamsFeedMonths, 0)
	resumed := !prev.Cursor.IsZero() && !bound.Before(reach)
	if resumed {
		if err := fromFeed(bound); err != nil {
			return nil, nil, Position{}, err
		}
	}
	if !resumed || !hasFeed {
		err := t.client.Messages(ctx, ch.teamID, ch.channel.ID, func(root graph.Message) bool {
			chain := root.ChainTime()
			roots++
			switch {
			case roots == 1:
				firstChain = chain
			case roots == 2 && chain.After(firstChain):
				whole = true
				fmt.Fprintf(t.opts.Log, "teams: %s lists oldest first, reading it whole\n", ch.name)
			case !whole && chain.Before(bound):
				stopped = true
				return false
			}
			listed[root.ID] = true
			return take(root)
		})
		if err != nil {
			return nil, nil, Position{}, err
		}
	}
	if stopped && hasFeed {
		since := bound
		if since.Before(reach) {
			since = reach
		}
		if err := fromFeed(since); err != nil {
			return nil, nil, Position{}, err
		}
	}
	if capped {
		fmt.Fprintf(t.opts.Log, "teams: %s hit the %d message cap; older messages skipped\n",
			ch.name, t.opts.MaxMessages)
	}
	pos := b.position()
	if quiet := start.Add(-teamsQuiet); pos.Cursor.Before(quiet) {
		pos = Position{Cursor: quiet}
	}
	return posts, threads, pos, nil
}

// changed returns the roots that changed since a time, newest reply chain first,
// and whether the channel has a change feed. One the server refuses reports
// false, and the caller has the listing alone.
func (t *Teams) changed(ctx context.Context, ch teamsChannel, since time.Time) ([]graph.Message, bool, error) {
	roots, err := t.client.Changed(ctx, ch.teamID, ch.channel.ID, since)
	if feedRefused(err) {
		fmt.Fprintf(t.opts.Log,
			"teams: %s has no change feed, so a new reply on an old thread may be missed: %v\n", ch.name, err)
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	slices.SortStableFunc(roots, func(a, b graph.Message) int {
		return cmp.Or(b.ChainTime().Compare(a.ChainTime()), strings.Compare(a.ID, b.ID))
	})
	return roots, true, nil
}

// feedRefused reports a change feed the server does not offer for a channel, as
// opposed to a sign-in it refuses or a passing failure.
func feedRefused(err error) bool {
	var status *httputil.StatusError
	return errors.As(err, &status) && (status.Code == http.StatusNotImplemented ||
		status.Code >= 400 && status.Code < 500 && status.Code != http.StatusUnauthorized)
}

// teamsAuthor returns a message's sender when the message counts: a live
// message, not a system event, sent by a directory user of the home tenant.
func teamsAuthor(m graph.Message, tenant string, drops *teamsDrops) (*graph.FromUser, bool) {
	if m.MessageType != "message" || m.DeletedDateTime != nil {
		return nil, false
	}
	u := m.Sender()
	switch {
	case u == nil || u.ID == "":
		drops.apps++
		return nil, false
	case u.UserIdentityType != "aadUser" && u.UserIdentityType != "onPremiseAadUser",
		u.TenantID != "" && u.TenantID != tenant:
		drops.outsiders++
		return nil, false
	}
	return u, true
}

// teamsUnreadable reports a channel or team the signed-in person cannot read, which is
// skipped without counting toward the run's stop.
func teamsUnreadable(err error) bool {
	var status *httputil.StatusError
	return errors.As(err, &status) &&
		(status.Code == http.StatusForbidden || status.Code == http.StatusNotFound)
}

// teamsChannelRecord builds a channel record, each author's text, and each
// author's newest message time.
func teamsChannelRecord(ch teamsChannel, posts []teamsPost) (Record, map[string]string, map[string]time.Time) {
	var members []string
	seen := map[string]bool{}
	authorText := map[string]string{}
	authorLatest := map[string]time.Time{}
	var latest time.Time
	var sample strings.Builder
	for _, p := range posts {
		if !seen[p.author] {
			seen[p.author] = true
			members = append(members, p.author)
		}
		if len(authorText[p.author]) < maxAuthorText {
			authorText[p.author] += " " + p.text
		}
		if p.created.After(authorLatest[p.author]) {
			authorLatest[p.author] = p.created
		}
		if p.created.After(latest) {
			latest = p.created
		}
		if sample.Len() < sampleBudget {
			sample.WriteString(" ")
			sample.WriteString(p.text)
		}
	}
	rec := Record{
		Kind:      KindChannel,
		Source:    SourceTeams,
		Weight:    1,
		ChannelID: ch.channel.ID,
		Name:      ch.name,
		Link:      ch.channel.WebURL,
		Archived:  ch.archived,
		Text:      strings.TrimSpace(ch.channel.Description + " " + sample.String()),
		Members:   members,
		Time:      latest,
	}
	return rec, authorText, authorLatest
}

// teamsAuthorRecords turns each author's text into a person record, in sorted
// author order so a read is the same byte for byte every time.
func teamsAuthorRecords(authorText map[string]string, authorLatest map[string]time.Time) []Record {
	ids := make([]string, 0, len(authorText))
	for id := range authorText {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]Record, 0, len(ids))
	for _, id := range ids {
		out = append(out, Record{
			Kind: KindPerson, Source: SourceTeams, Weight: 1, PersonID: id,
			Text: authorText[id], Time: authorLatest[id],
		})
	}
	return out
}

// people looks up each author once and returns one identity record each, in
// sorted id order. A user the directory no longer lists is a closed account. One
// it lists is only listed, never active, since a basic profile does not say
// whether the account is disabled. A lookup that fails another way keeps the
// name the message gave.
func (t *Teams) people(ctx context.Context, tenant string, authors map[string]string) []Record {
	ids := make([]string, 0, len(authors))
	for id := range authors {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]Record, 0, len(ids))
	failed := 0
	for _, id := range ids {
		rec := Record{Kind: KindPerson, Source: SourceTeams, Weight: 1, PersonID: id, Name: authors[id]}
		p, err := t.client.Person(ctx, id)
		switch {
		case errors.Is(err, graph.ErrNotFound):
			rec.Account = model.AccountDeactivated
		case err != nil:
			failed++
		default:
			rec.Account = model.AccountListed
			if p.DisplayName != "" {
				rec.Name = p.DisplayName
			}
			rec.Email = p.Email()
			if p.UserPrincipalName != "" && !strings.EqualFold(p.UserPrincipalName, rec.Email) {
				rec.AltIDs = []string{p.UserPrincipalName}
			}
			rec.Link = teamsChatLink(tenant, p.UserPrincipalName)
		}
		out = append(out, rec)
	}
	if failed > 0 {
		fmt.Fprintf(t.opts.Log, "teams: %d of %d people could not be looked up; they keep the name "+
			"their messages gave and join other sources by directory id only\n", failed, len(ids))
	}
	return out
}

// teamsChatLink opens a Teams chat with the person signed in as upn, empty
// when the sign-in name is unknown. Teams takes the sign-in name, never the
// mail address or the object id.
func teamsChatLink(tenant, upn string) string {
	if tenant == "" || upn == "" {
		return ""
	}
	return "https://teams.microsoft.com/l/chat/0/0?tenantId=" + url.QueryEscape(tenant) +
		"&users=" + url.QueryEscape(upn)
}
