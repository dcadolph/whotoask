// Package core is the whotoask surface the Mac and iPhone apps call through
// gomobile, bound as the WhoToAskCore framework.
//
// The API is flat because gomobile restricts what crosses the language
// boundary: strings, ints, and bools in, JSON strings and errors out. Answers
// are the same JSON the command line prints with --json. Only keyword ranking
// and recall run here, under the strict egress policy, so nothing an app asks
// leaves the device. The host supplies the clock, so the core never reads one.
//
// The host also supplies every secret. The index key is an argument to Open,
// and source tokens come through a Secrets the host sets on the handle. The
// core never reads the environment or a keychain, so a sandboxed app keeps its
// tokens in its own Keychain items and the core never learns where they live.
package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/fact"
	"github.com/dcadolph/whotoask/internal/graph"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/recall"
	"github.com/dcadolph/whotoask/internal/resolve"
	"github.com/dcadolph/whotoask/internal/siteaddr"
	"github.com/dcadolph/whotoask/internal/text"
	"github.com/dcadolph/whotoask/internal/tokenhelp"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// defaultLimit is the result count used when a caller passes zero or less.
const defaultLimit = 5

// maxLimit caps results per call so a bad argument cannot ask for everything.
const maxLimit = 100

// Handle is an opened whotoask data directory usable from Swift. Its methods
// are safe to call from several threads: a question asked while Index or
// Refresh runs answers from the index as it was until the new one is loaded.
type Handle struct {
	// mu guards loaded, secrets, and signIn.
	mu sync.RWMutex
	// loaded is the index and conversations questions answer from. Nil means
	// the directory has no index yet.
	loaded *loaded
	// writeMu serializes Index and Refresh on the handle.
	writeMu sync.Mutex
	// markMu serializes marking and unmarking a subject. It is apart from writeMu, which a
	// refresh holds for as long as its sources take to read.
	markMu sync.Mutex
	// sealed reports whether the index was opened with a key.
	sealed bool
	// store reads and writes the files in the data directory under the key.
	store *engine.Store
	// secrets supplies source tokens by name. Nil reads every name as empty.
	secrets Secrets
	// progress hears each line of an Index or Refresh as it happens. Nil hears nothing.
	progress Progress
	// cancel stops the Index or Refresh running now, nil when none is.
	cancel context.CancelFunc
	// signIn is the Microsoft Teams sign-in TeamsSignInStart began and TeamsSignInFinish has
	// not taken, nil when none is waiting. It lives in memory only.
	signIn *pendingSignIn
}

// Progress hears an Index or Refresh as it runs, one line at a time and in order.
// The host implements it, such as a Swift type showing the newest line.
type Progress interface {
	// Line receives one line of progress with no line ending.
	Line(text string)
}

// loaded is one load of the data directory, swapped whole so a question never
// sees an index from one load and conversations from another.
type loaded struct {
	// eng answers from the index under the strict policy.
	eng *engine.Engine
	// episodes holds the conversations recall answers from.
	episodes *episode.Store
}

// Secrets supplies source credentials to the core. The host implements it,
// such as a Swift type reading the app's Keychain, since gomobile binds a Go
// interface to a Swift protocol but cannot carry a Go func value.
type Secrets interface {
	// Get returns the secret stored under name, or empty when it is unset.
	// Names are the environment variable names the command line reads, such as
	// WHOTOASK_JIRA_TOKEN, so the app and the command line agree on them.
	Get(name string) string
	// Set stores value under name, replacing what is there. The core calls it
	// for credentials it mints, such as the Microsoft Teams sign-in and each
	// renewal of it, never for a token a person typed.
	Set(name, value string) error
}

// SetSecrets sets where the handle reads source credentials. A nil Secrets
// makes every credential read as empty.
func (h *Handle) SetSecrets(s Secrets) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.secrets = s
}

// SetProgress sets who hears Index and Refresh as they run. A nil Progress hears
// nothing.
func (h *Handle) SetProgress(p Progress) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.progress = p
}

// Cancel stops the Index or Refresh running now, which then returns
// engine.ErrCanceled or the scopes that finished. It does nothing when no run is
// going, and never reaches a run that starts later.
func (h *Handle) Cancel() {
	if h == nil {
		return
	}
	h.mu.RLock()
	cancel := h.cancel
	h.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

// begin starts a run the host can cancel and returns its context and what ends it.
// The caller holds writeMu, so only one run is ever registered.
func (h *Handle) begin() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cancel = cancel
	return ctx, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.cancel = nil
		cancel()
	}
}

// runLog returns the log for one run, which keeps its end and tells the handle's
// Progress each line.
func (h *Handle) runLog() *tailLog {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return &tailLog{max: maxLog, progress: h.progress}
}

// secret returns the credential stored under name, or empty when the handle
// has no Secrets or the host has none by that name.
func (h *Handle) secret(name string) string {
	if h == nil {
		return ""
	}
	h.mu.RLock()
	s := h.secrets
	h.mu.RUnlock()
	if s == nil {
		return ""
	}
	return s.Get(name)
}

// errNoSecrets is returned when the core has a credential to store and the host set no Secrets.
var errNoSecrets = errors.New("core: no Secrets is set to store the credential in")

// saveSecret stores value under name through the host's Secrets.
func (h *Handle) saveSecret(name, value string) error {
	h.mu.RLock()
	s := h.secrets
	h.mu.RUnlock()
	if s == nil {
		return errNoSecrets
	}
	return s.Set(name, value)
}

// Open opens the data directory at dir. key is the base64 index key that
// `whotoask vault keygen` prints and WHOTOASK_INDEX_KEY holds, or empty for a
// plain index. A sealed index opened with no key, or with the wrong key, fails
// here with an error that names the key, rather than on the first question. A
// directory with no index yet, or none at all, opens unbuilt: Index or Refresh
// builds it, and until then a question says there is no index yet.
func Open(dir, key string) (h *Handle, err error) {
	defer rescue("open", &err)
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("core: data directory is empty")
	}
	codec, err := keyCodec(key)
	if err != nil {
		return nil, err
	}
	st := engine.NewStore(engine.Dir(dir), codec)
	old := engine.Indexer{
		Dir: st.Dir(), Codec: func() (vault.Codec, error) { return codec, nil }, Log: io.Discard,
	}
	old.ScrubStored()
	l, err := load(st)
	if err != nil {
		return nil, err
	}
	return &Handle{loaded: l, sealed: codec != nil, store: st}, nil
}

// load reads the index, feedback, and conversations in st. A missing index
// returns nil and no error, since a directory nothing has indexed into yet is
// not a fault.
func load(st *engine.Store) (*loaded, error) {
	ix, err := st.LoadIndex()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, openError(st.Dir().Index(), st.Codec(), err)
	}
	st.CleanIndex(ix)
	eng := engine.New(ix, policy.Default())
	fb, err := st.LoadFeedback()
	if err != nil {
		return nil, openError(st.Dir().Feedback(), st.Codec(), err)
	}
	eng.SetFeedback(fb)
	eps, err := st.LoadEpisodes()
	if err != nil {
		return nil, openError(st.Dir().Episodes(), st.Codec(), err)
	}
	st.CleanEpisodes(eps)
	return &loaded{eng: eng, episodes: eps}, nil
}

// keyCodec builds the raw-key codec for key, or nil when key is empty.
func keyCodec(key string) (vault.Codec, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return nil, fmt.Errorf("core: the index key must be base64, as whotoask vault keygen prints it: %w", err)
	}
	c, err := vault.NewKeyCipher(raw)
	if err != nil {
		return nil, fmt.Errorf("core: index key: %w", err)
	}
	return c, nil
}

// openError says what to do about a file that would not open. A sealed file
// with no key and a key that does not fit are the two failures an app can fix
// by asking for the key again, so both name it.
func openError(path string, codec vault.Codec, err error) error {
	switch {
	case errors.Is(err, vault.ErrEncrypted) && engine.NeedsKey(path):
		return fmt.Errorf("core: %s is sealed: open it with the index key from whotoask vault keygen: %w",
			path, err)
	case errors.Is(err, vault.ErrEncrypted):
		return fmt.Errorf("core: %s is sealed with a passphrase: the app opens only an index sealed "+
			"with the index key from whotoask vault keygen: %w", path, err)
	case codec != nil && errors.Is(err, vault.ErrCorrupt):
		return fmt.Errorf("core: the index key does not open %s: %w", path, err)
	default:
		return fmt.Errorf("core: open %s: %w", path, err)
	}
}

// errPanic is returned by a call that panicked. A panic that reached gomobile would
// kill the host app, so every exported call turns one into this error instead.
var errPanic = errors.New("core: internal error")

// rescue turns a panic in the exported call name into errPanic in err. It runs only
// as that call's deferred function and reaches panics on the call's own goroutine. A
// panic on a goroutine a connector starts, and a fatal runtime error, still end the
// process.
func rescue(name string, err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("%w: %s: %v", errPanic, name, r)
	}
}

// errNotOpen is returned by a handle Swift built directly instead of with Open.
var errNotOpen = errors.New("core: handle is not open: get one from Open")

// errNoIndex is returned by a question asked of a directory with no index yet.
var errNoIndex = errors.New("core: no index yet: index a source first")

// ready reports whether the handle came from Open. gomobile exposes a bare
// initializer for every struct, so a Swift caller can hold an empty handle.
func (h *Handle) ready() error {
	if h == nil || h.store == nil {
		return errNotOpen
	}
	return nil
}

// current returns what questions answer from, nil when there is no index yet.
func (h *Handle) current() *loaded {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.loaded
}

// built returns what questions answer from, or an error when the handle is
// not open or the directory has no index yet.
func (h *Handle) built() (*loaded, error) {
	if err := h.ready(); err != nil {
		return nil, err
	}
	l := h.current()
	if l == nil {
		return nil, fmt.Errorf("%w in %s", errNoIndex, h.store.Dir())
	}
	return l, nil
}

// clampLimit maps a caller's limit onto the accepted range.
func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return defaultLimit
	case limit > maxLimit:
		return maxLimit
	default:
		return limit
	}
}

// toJSON encodes v compactly, the way the command line prints --json.
func toJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("core: encode: %w", err)
	}
	return string(raw), nil
}

// Ask answers who to talk to and where to ask about query, ranked by keyword,
// with up to limit results per section.
func (h *Handle) Ask(query string, limit int) (out string, err error) {
	defer rescue("ask", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("core: ask needs a question")
	}
	ans, err := l.eng.Ask(context.Background(), query, clampLimit(limit), engine.ResolverConfig{})
	if err != nil {
		return "", fmt.Errorf("core: ask: %w", err)
	}
	return toJSON(ans.View(query))
}

// Search finds people and channels by name, email, title, team, or topic.
func (h *Handle) Search(query string, limit int) (out string, err error) {
	defer rescue("search", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("core: search needs a query")
	}
	return toJSON(map[string]any{"query": query, "results": l.eng.Search(query, clampLimit(limit))})
}

// peopleView is the JSON shape People returns.
type peopleView struct {
	// People lists each person sorted by name.
	People []personRow `json:"people"`
}

// personRow is one person in the JSON People returns.
type personRow struct {
	// ID is the person's canonical id, which Person takes.
	ID string `json:"id"`
	// Name is the person's display name.
	Name string `json:"name"`
	// Title is the person's job title, empty when not known.
	Title string `json:"title"`
	// Team is the name of the person's team, empty when not known.
	Team string `json:"team"`
	// Links are deep links that open a conversation with the person, empty when none.
	Links []string `json:"links"`
	// Deactivated marks a person whose every known account is deactivated.
	Deactivated bool `json:"deactivated,omitempty"`
	// OnRecord marks a person on record for at least one subject. It orders nothing and is
	// left out when false.
	OnRecord bool `json:"onRecord,omitempty"`
}

// People lists every person in the index sorted by name, with title, team name,
// and links, up to limit people, every one when limit is zero or less. A search
// answers a question and never lists everyone, so a host showing who the index
// holds reads it here.
func (h *Handle) People(limit int) (out string, err error) {
	defer rescue("people", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	g := ix.Graph
	onRecord := resolve.OnRecordPeople(ix)
	v := peopleView{People: make([]personRow, 0, len(g.People))}
	for id, p := range g.People {
		if id.IsTeam() {
			continue
		}
		row := personRow{
			ID: string(p.ID), Name: p.Name, Title: p.Title, Links: []string{}, Deactivated: p.Deactivated(),
			OnRecord: onRecord[id],
		}
		if t, ok := g.Teams[p.TeamID]; ok {
			row.Team = t.Name
		}
		row.Links = append(row.Links, p.Links...)
		v.People = append(v.People, row)
	}
	slices.SortFunc(v.People, func(a, b personRow) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name),
			strings.Compare(a.ID, b.ID),
		)
	})
	if limit > 0 && len(v.People) > limit {
		v.People = v.People[:limit]
	}
	return toJSON(v)
}

// personView is the JSON shape Person returns: the profile the command line prints, with the
// id of the person's team and the people who report to them.
type personView struct {
	// JSONProfile is the engine's profile, its fields at the top level.
	resolve.JSONProfile
	// TeamID is the id of the person's team of record, which Team takes, absent when none.
	TeamID string `json:"teamId,omitempty"`
	// Reports are everyone whose manager on record is the person, by name, with no team of
	// record among them.
	Reports []resolve.CoverPerson `json:"reports"`
}

// Person returns the full profile of the person with canonical id, with the id of their team
// and the people who report to them by name.
func (h *Handle) Person(id string) (out string, err error) {
	defer rescue("person", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	p, ok := l.eng.Person(strings.TrimSpace(id))
	if !ok {
		return "", fmt.Errorf("core: unknown person: %s", id)
	}
	ix := l.eng.Index()
	v := personView{JSONProfile: p, Reports: resolve.ReportsOf(ix, p.ID)}
	if gp := ix.Graph.People[model.ID(p.ID)]; gp != nil && ix.Graph.Teams[gp.TeamID] != nil {
		v.TeamID = string(gp.TeamID)
	}
	return toJSON(v)
}

// departureView is the JSON shape Departure returns: what `whotoask risk PERSON --json`
// prints, with the people also on record for each subject the person leads, and the subjects
// the person is on record for without leading them.
type departureView struct {
	// DepartureImpact is the command line's answer, its fields at the top level.
	resolve.DepartureImpact
	// AlsoOnRecord lists, for each subject under Top and in the same order, everyone else on
	// record for it, sorted by name, with no score or order of preference.
	AlsoOnRecord []resolve.SubjectCover `json:"alsoOnRecord"`
	// Also lists every other subject the person is on record for, neither under Sole nor under
	// Top, by name, each with everyone else on record for it.
	Also []resolve.HeldSubject `json:"also"`
}

// Departure reports what the record shows resting on person, an id, email, or name, as
// `whotoask risk PERSON` does: the subjects where they are the only active person on record,
// and the subjects they lead where others are also on record, with who those others are. It adds
// every other subject they are on record for, each with everyone else on record for it. A
// person matching several people is refused as the command line refuses it, and a team of
// record is refused because it is not a person.
func (h *Handle) Departure(person string) (out string, err error) {
	defer rescue("departure", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	who := strings.TrimSpace(person)
	if who == "" {
		return "", errors.New("core: risk needs a person, such as an email or id")
	}
	ix := l.eng.Index()
	imp := resolve.Departure(ix, who)
	if len(imp.Candidates) > 0 {
		names := make([]string, 0, len(imp.Candidates))
		for _, c := range imp.Candidates {
			names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.ID))
		}
		return "", fmt.Errorf("core: %q matches %d people, name one by email or id: %s",
			who, len(imp.Candidates), strings.Join(names, ", "))
	}
	if imp.Person == "" {
		return "", fmt.Errorf("core: unknown person: %s", who)
	}
	if model.ID(imp.Person).IsTeam() {
		return "", fmt.Errorf("core: %s is a team of record, not a person", cmp.Or(imp.Name, imp.Person))
	}
	return toJSON(departureView{
		DepartureImpact: imp,
		AlsoOnRecord:    resolve.AlsoOnRecordFor(ix, imp.Person, imp.Top),
		Also:            resolve.HeldFor(ix, imp.Person, slices.Concat(imp.Sole, imp.Top)),
	})
}

// subjectRow is one subject in the JSON Subjects returns.
type subjectRow struct {
	// Name is the subject, which Subject takes.
	Name string `json:"name"`
	// Heading is how many people with an open account are on record for it.
	Heading resolve.Heading `json:"heading"`
}

// subjectsView is the JSON shape Subjects returns.
type subjectsView struct {
	// Subjects lists each subject in name order.
	Subjects []subjectRow `json:"subjects"`
}

// Subjects lists the subjects the organization has, the names `whotoask directory topics` lists,
// in name order, each under the heading for how many people with an open account are on record for
// it. It names no lead and counts nobody. A listed name no one holds any weight in is under none.
func (h *Handle) Subjects() (out string, err error) {
	defer rescue("subjects", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	heading := make(map[string]resolve.Heading)
	for _, t := range resolve.Risk(ix, 0) {
		heading[t.Topic] = resolve.HeadingOf(t)
	}
	v := subjectsView{Subjects: []subjectRow{}}
	for _, t := range resolve.BuildDirectory(ix).Topics {
		hd, ok := heading[t.Name]
		if !ok {
			hd = resolve.HeadingNone
		}
		v.Subjects = append(v.Subjects, subjectRow{Name: t.Name, Heading: hd})
	}
	slices.SortFunc(v.Subjects, func(a, b subjectRow) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	return toJSON(v)
}

// subjectView is the JSON shape Subject returns: one subject as the record holds it.
type subjectView struct {
	// Subject is the subject's name as the index holds it.
	Subject string `json:"subject"`
	// Heading is how many people with an open account are on record for it.
	Heading resolve.Heading `json:"heading"`
	// People are everyone on record for it, active and closed, by name, each with why.
	People []resolve.SubjectPerson `json:"people"`
	// Channels are where to ask about it, by name, each with why.
	Channels []placeRow `json:"channels"`
	// Declared are the owners a source of record names for it, by name, with no word on whether
	// they do the work.
	Declared []declaredOwner `json:"declared"`
	// Related are the subjects held by the same people or worked on together with it, by name.
	Related []string `json:"related"`
	// Facts are the recorded facts that name it.
	Facts []factRow `json:"facts"`
	// Marked is when the user marked it out of date on this Mac, RFC 3339, absent when unmarked.
	Marked string `json:"marked,omitempty"`
}

// placeRow is one channel a subject answer says to ask in.
type placeRow struct {
	// ID is the channel's id, which Channel takes.
	ID string `json:"id"`
	// Name is the channel name without a leading symbol.
	Name string `json:"name"`
	// Topic is the channel's stated topic, empty when none.
	Topic string `json:"topic"`
	// URL opens the channel in its source tool, empty when unknown.
	URL string `json:"url"`
	// Reasons say which name of the subject the channel's name or topic carries.
	Reasons []string `json:"reasons"`
}

// declaredOwner is one owner a source of record names for a subject.
type declaredOwner struct {
	// ID is the owner's canonical id.
	ID string `json:"id"`
	// Name is the owner's display name, or a CODEOWNERS handle for a group.
	Name string `json:"name"`
	// Group marks a CODEOWNERS group, which is a team and not a person.
	Group bool `json:"group,omitempty"`
}

// factRow is one recorded fact in a subject answer.
type factRow struct {
	// Subject is what the fact is about.
	Subject string `json:"subject"`
	// Relation is how the two ends relate, such as owned_by.
	Relation string `json:"relation"`
	// Object is the other end of the relation.
	Object string `json:"object"`
	// Detail is a note explaining the fact, empty when none.
	Detail string `json:"detail,omitempty"`
	// Source names who asserted the fact, empty when not known.
	Source string `json:"source,omitempty"`
	// Time is when the fact was recorded, RFC 3339. It is absent when either end names a person,
	// so no date stands beside a name.
	Time string `json:"time,omitempty"`
}

// relatedShown is how many related subjects a subject answer looks at, the number
// `whotoask related` shows by default.
const relatedShown = 10

// Subject returns what the record holds about one subject, named as `whotoask directory topics`
// names it or by any name folded into it: everyone on record for it in name order with why, the
// channels to ask in, the owners a source of record declares apart and with no verdict, related
// subjects, recorded facts, and its heading. Nothing in it is ranked, scored, or counted beside a
// name.
func (h *Handle) Subject(name string) (out string, err error) {
	defer rescue("subject", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	t, alias, err := findSubject(ix, name)
	if err != nil {
		return "", err
	}
	facts, err := h.store.LoadFacts()
	if err != nil {
		return "", fmt.Errorf("core: subject: facts: %w", err)
	}
	marks, err := h.store.LoadStale()
	if err != nil {
		return "", fmt.Errorf("core: subject: marks: %w", err)
	}
	v := subjectView{
		Subject: t.Topic, Heading: resolve.HeadingOf(t), People: resolve.OnRecord(ix, t),
		Channels: []placeRow{}, Declared: declaredFor(ix, t), Related: []string{},
		Facts: factsFor(ix, t, facts.List(fact.Filter{})),
	}
	if at, ok := marks.Marked(subjectNames(t)); ok {
		v.Marked = at.UTC().Format(time.RFC3339)
	}
	for _, ch := range sortedChannels(ix) {
		if ch.Archived {
			continue
		}
		if reasons := channelHits(newChannelTerms(ch), t); len(reasons) > 0 {
			v.Channels = append(v.Channels, placeRow{
				ID: string(ch.ID), Name: ch.Name, Topic: ch.Topic, URL: ch.URL, Reasons: reasons,
			})
		}
	}
	seen := map[string]bool{t.Topic: true}
	for _, r := range resolve.Related(ix, t.Topic, relatedShown) {
		if s, ok := alias[r.Topic]; ok && !seen[s] {
			seen[s] = true
			v.Related = append(v.Related, s)
		}
	}
	slices.Sort(v.Related)
	return toJSON(v)
}

// findSubject returns the scored subject in ix that name names, by its own name or any name
// folded into it, with the map from every subject name to its subject.
func findSubject(ix *index.Index, name string) (resolve.TopicRisk, map[string]string, error) {
	key := index.CanonicalTopic(strings.TrimSpace(name))
	if key == "" {
		return resolve.TopicRisk{}, nil, errors.New("core: subject needs a name")
	}
	all := resolve.Risk(ix, 0)
	alias := subjectAliases(all)
	topic, ok := alias[key]
	if !ok {
		return resolve.TopicRisk{}, nil, fmt.Errorf("core: unknown subject: %s", name)
	}
	for _, r := range all {
		if r.Topic == topic {
			return r, alias, nil
		}
	}
	return resolve.TopicRisk{}, nil, fmt.Errorf("core: unknown subject: %s", name)
}

// subjectNames returns t's own name and every name folded into it.
func subjectNames(t resolve.TopicRisk) []string {
	return append([]string{t.Topic}, t.Includes...)
}

// MarkSubject marks the subject name names out of date on this Mac at nowUnix, the host's clock
// in seconds since the Unix epoch, and returns what Subject returns. A subject already marked
// keeps its first time. The mark holds the subject's name and the time, and no ranking, count,
// command, or export reads it. It refuses a name the index does not hold and a subject whose name
// names a person.
func (h *Handle) MarkSubject(name string, nowUnix int64) (out string, err error) {
	defer rescue("mark subject", &err)
	err = h.changeMark(name, func(t resolve.TopicRisk) error {
		return h.store.MarkStale(t.Topic, time.Unix(nowUnix, 0))
	})
	if err != nil {
		return "", err
	}
	return h.Subject(name)
}

// UnmarkSubject takes the out-of-date mark off the subject name names, under its own name and
// every name folded into it, and returns what Subject returns. An unmarked subject changes
// nothing.
func (h *Handle) UnmarkSubject(name string) (out string, err error) {
	defer rescue("unmark subject", &err)
	err = h.changeMark(name, func(t resolve.TopicRisk) error {
		return h.store.ClearStale(subjectNames(t))
	})
	if err != nil {
		return "", err
	}
	return h.Subject(name)
}

// changeMark resolves name to its subject, refuses one whose name names a person, and runs change
// under the index lock. That lock is all it takes: a run holds it only while it saves, so a mark
// set during a refresh lands at once and does not wait for every source to be read.
func (h *Handle) changeMark(name string, change func(resolve.TopicRisk) error) error {
	l, err := h.built()
	if err != nil {
		return err
	}
	ix := l.eng.Index()
	t, _, err := findSubject(ix, name)
	if err != nil {
		return err
	}
	if namesPerson(ix, t.Topic) {
		return fmt.Errorf("core: %s names a person, and a mark is kept on subjects only", t.Topic)
	}
	h.markMu.Lock()
	defer h.markMu.Unlock()
	unlock, err := util.LockFile(h.store.Dir().Index() + util.LockSuffix)
	if err != nil {
		return fmt.Errorf("core: mark: %w", err)
	}
	defer unlock()
	if err := change(t); err != nil {
		return fmt.Errorf("core: mark: %w", err)
	}
	return nil
}

// subjectAliases maps every name of every scored subject in all, its own and each folded into
// it, to the subject.
func subjectAliases(all []resolve.TopicRisk) map[string]string {
	out := make(map[string]string)
	for _, t := range all {
		out[t.Topic] = t.Topic
		for _, inc := range t.Includes {
			if _, taken := out[inc]; !taken {
				out[inc] = t.Topic
			}
		}
	}
	return out
}

// declaredFor returns everyone a source of record names as an owner of any name of t, people and
// CODEOWNERS groups alike, in name order.
func declaredFor(ix *index.Index, t resolve.TopicRisk) []declaredOwner {
	names := append([]model.ID{model.ID(t.Topic)}, ids(t.Includes)...)
	seen := make(map[model.ID]bool)
	out := []declaredOwner{}
	for id, p := range ix.Graph.People {
		canon := ix.CanonicalID(id)
		if seen[canon] || !slices.ContainsFunc(p.Owns, func(o model.ID) bool { return slices.Contains(names, o) }) {
			continue
		}
		seen[canon] = true
		out = append(out, declaredOwner{ID: string(canon), Name: cmp.Or(p.Name, string(canon)), Group: canon.IsTeam()})
	}
	slices.SortFunc(out, func(a, b declaredOwner) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out
}

// ids converts names to graph ids.
func ids(names []string) []model.ID {
	out := make([]model.ID, 0, len(names))
	for _, n := range names {
		out = append(out, model.ID(n))
	}
	return out
}

// factsFor returns the facts whose subject or object names t by any of its names, ordered by
// subject, relation, object, and source. A fact keeps its time only when neither end names a
// person in the index or by the person kind.
func factsFor(ix *index.Index, t resolve.TopicRisk, facts []fact.Fact) []factRow {
	names := append([]string{t.Topic}, t.Includes...)
	out := []factRow{}
	for _, f := range facts {
		if !slices.Contains(names, factTopic(f.Subject)) && !slices.Contains(names, factTopic(f.Object)) {
			continue
		}
		row := factRow{Subject: f.Subject, Relation: f.Relation, Object: f.Object, Detail: f.Detail, Source: f.Source}
		if !f.Time.IsZero() && !namesPerson(ix, f.Subject) && !namesPerson(ix, f.Object) {
			row.Time = f.Time.UTC().Format(time.RFC3339)
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b factRow) int {
		return cmp.Or(strings.Compare(a.Subject, b.Subject), strings.Compare(a.Relation, b.Relation),
			strings.Compare(a.Object, b.Object), strings.Compare(a.Source, b.Source))
	})
	return out
}

// factTopic returns the subject name a fact reference names: the part after a kind such as
// service: or team:, in the form the index keys subjects by.
func factTopic(ref string) string {
	if _, rest, ok := strings.Cut(ref, ":"); ok {
		ref = rest
	}
	return index.CanonicalTopic(strings.TrimSpace(ref))
}

// namesPerson reports whether a fact reference names a person: it has the person kind, or it, or
// the part after its kind, is the id of a person in the index.
func namesPerson(ix *index.Index, ref string) bool {
	ref = strings.ToLower(strings.TrimSpace(ref))
	kind, rest, ok := strings.Cut(ref, ":")
	if ok && kind == "person" {
		return true
	}
	for _, id := range []string{ref, rest} {
		if id == "" {
			continue
		}
		canon := ix.CanonicalID(model.ID(id))
		if p := ix.Graph.People[canon]; p != nil && !canon.IsTeam() {
			return true
		}
	}
	return false
}

// channelTerms holds the stemmed words of one channel's name and of its stated topic.
type channelTerms struct {
	// name holds the stems of the channel name.
	name map[string]bool
	// topic holds the stems of the channel topic and its stated topic tags.
	topic map[string]bool
}

// newChannelTerms stems the name and topic of ch.
func newChannelTerms(ch *model.Channel) channelTerms {
	ct := channelTerms{name: make(map[string]bool), topic: make(map[string]bool)}
	for _, s := range text.Terms(ch.Name) {
		ct.name[s] = true
	}
	topics := []string{ch.Topic}
	for tid := range ch.Topics {
		topics = append(topics, string(tid))
	}
	for _, tp := range topics {
		for _, s := range text.Terms(tp) {
			ct.topic[s] = true
		}
	}
	return ct
}

// channelHits returns why a channel is a place to ask about t: for each name of t whose every
// word, stemmed the way an ask answer stems it, is in the channel's name or its topic, the name
// and the field it is in. It returns nothing when no name of t is.
func channelHits(ct channelTerms, t resolve.TopicRisk) []string {
	var out []string
	for _, name := range append([]string{t.Topic}, t.Includes...) {
		stems := text.Terms(name)
		if len(stems) == 0 {
			continue
		}
		inName, inEither := true, true
		for _, s := range stems {
			inName = inName && ct.name[s]
			inEither = inEither && (ct.name[s] || ct.topic[s])
		}
		switch {
		case inName:
			out = append(out, name+" (name)")
		case inEither:
			out = append(out, name+" (topic)")
		}
	}
	slices.Sort(out)
	return out
}

// sortedChannels returns the index's channels in name order.
func sortedChannels(ix *index.Index) []*model.Channel {
	out := slices.Collect(maps.Values(ix.Graph.Channels))
	slices.SortFunc(out, func(a, b *model.Channel) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name), strings.Compare(string(a.ID), string(b.ID)))
	})
	return out
}

// channelRow is one channel as Channels and Channel return it: its topic, the subjects it carries,
// and its link, with no members and no count of them.
type channelRow struct {
	// ID is the channel's id, which Channel takes.
	ID string `json:"id"`
	// Name is the channel name without a leading symbol.
	Name string `json:"name"`
	// Topic is the channel's stated topic, empty when none.
	Topic string `json:"topic"`
	// URL opens the channel in its source tool, empty when unknown.
	URL string `json:"url"`
	// Subjects are the scored subjects the channel's name or topic carries, in name order.
	Subjects []string `json:"subjects"`
}

// channelsView is the JSON shape Channels returns.
type channelsView struct {
	// Channels lists each channel in name order.
	Channels []channelRow `json:"channels"`
}

// rowOf builds the row for ch over the scored subjects in all.
func rowOf(ch *model.Channel, all []resolve.TopicRisk) channelRow {
	row := channelRow{ID: string(ch.ID), Name: ch.Name, Topic: ch.Topic, URL: ch.URL, Subjects: []string{}}
	ct := newChannelTerms(ch)
	for _, t := range all {
		if len(channelHits(ct, t)) > 0 {
			row.Subjects = append(row.Subjects, t.Topic)
		}
	}
	slices.Sort(row.Subjects)
	return row
}

// Channels lists every channel the index holds, the channels `whotoask directory channels` lists,
// in name order, each with its topic, the subjects it carries, and its link. A channel answer has
// no member list and no count of members.
func (h *Handle) Channels() (out string, err error) {
	defer rescue("channels", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	all := resolve.Risk(ix, 0)
	v := channelsView{Channels: []channelRow{}}
	for _, ch := range sortedChannels(ix) {
		v.Channels = append(v.Channels, rowOf(ch, all))
	}
	return toJSON(v)
}

// Channel returns one channel, by id or by name with or without a leading #, as Channels lists it.
func (h *Handle) Channel(id string) (out string, err error) {
	defer rescue("channel", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	want := strings.TrimSpace(id)
	ch := ix.Graph.Channels[model.ID(want)]
	if ch == nil {
		name := strings.TrimPrefix(want, "#")
		for _, c := range sortedChannels(ix) {
			if strings.EqualFold(c.Name, name) {
				ch = c
				break
			}
		}
	}
	if ch == nil || want == "" {
		return "", fmt.Errorf("core: unknown channel: %s", id)
	}
	return toJSON(rowOf(ch, resolve.Risk(ix, 0)))
}

// teamRow is one team in the JSON Teams returns.
type teamRow struct {
	// ID is the team's id, which Team takes.
	ID string `json:"id"`
	// Name is the team name, or the handle of a CODEOWNERS group.
	Name string `json:"name"`
	// Org is the name of the team's organization, empty when not known.
	Org string `json:"org"`
	// Group marks a CODEOWNERS group: declared as an owner, with no membership on record.
	Group bool `json:"group"`
}

// teamsView is the JSON shape Teams returns.
type teamsView struct {
	// Teams lists each team in name order.
	Teams []teamRow `json:"teams"`
}

// teamRows returns every team of record and every CODEOWNERS group in the index, unsorted.
func teamRows(ix *index.Index) []teamRow {
	g := ix.Graph
	out := make([]teamRow, 0, len(g.Teams))
	for tid, t := range g.Teams {
		row := teamRow{ID: string(tid), Name: cmp.Or(t.Name, string(tid))}
		if o := g.Orgs[t.OrgID]; o != nil {
			row.Org = o.Name
		}
		out = append(out, row)
	}
	for id, p := range g.People {
		if id.IsTeam() {
			out = append(out, teamRow{ID: string(id), Name: cmp.Or(p.Name, string(id)), Group: true})
		}
	}
	return out
}

// Teams lists every team the index holds, the teams `whotoask directory teams` lists, in name
// order: each team of record and each CODEOWNERS group, marked as one. It carries no count and no
// subjects, since a team's subjects are an area built from a list of people.
func (h *Handle) Teams() (out string, err error) {
	defer rescue("teams", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	v := teamsView{Teams: teamRows(l.eng.Index())}
	slices.SortFunc(v.Teams, func(a, b teamRow) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return toJSON(v)
}

// teamView is the JSON shape Team returns: what the record declares about one team. It holds no
// subjects, no heading, and no count.
type teamView struct {
	// ID is the team's id.
	ID string `json:"id"`
	// Name is the team name, or the handle of a CODEOWNERS group.
	Name string `json:"name"`
	// Org is the name of the team's organization, empty when not known.
	Org string `json:"org"`
	// Group marks a CODEOWNERS group: declared as an owner, with no membership on record.
	Group bool `json:"group"`
	// Members are the people on the team, by name. A CODEOWNERS group has none on record.
	Members []resolve.CoverPerson `json:"members"`
	// Declared are what a CODEOWNERS group declares the team owns, by subject.
	Declared []teamDeclared `json:"declared"`
}

// teamDeclared is one thing a CODEOWNERS group declares a team owns.
type teamDeclared struct {
	// Subject is what is declared owned, folded to the subject it belongs to when it is scored.
	Subject string `json:"subject"`
	// By is the handle of the CODEOWNERS group whose line declares it.
	By string `json:"by"`
	// ByID is that group's id.
	ByID string `json:"byId"`
}

// Team returns one team by id as the record declares it: its organization, its members by name,
// and what it is declared to own with the CODEOWNERS group that declares it. A team of record takes
// the declarations of the one group whose handle names it, a match on names only, and a
// CODEOWNERS group its own, with no members on record.
func (h *Handle) Team(id string) (out string, err error) {
	defer rescue("team", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	g := ix.Graph
	want := model.ID(strings.TrimSpace(id))
	var v teamView
	var groups []*model.Person
	switch t, p := g.Teams[want], g.People[want]; {
	case want == "":
		return "", errors.New("core: team needs an id")
	case t != nil:
		v.ID, v.Name = string(want), cmp.Or(t.Name, string(want))
		if o := g.Orgs[t.OrgID]; o != nil {
			v.Org = o.Name
		}
		for gid, gp := range g.People {
			if gid.IsTeam() && resolve.SquadTeam(g, gid) == want {
				groups = append(groups, gp)
			}
		}
	case p != nil && want.IsTeam():
		v.ID, v.Name, v.Group = string(want), cmp.Or(p.Name, string(want)), true
		groups = []*model.Person{p}
	default:
		return "", fmt.Errorf("core: unknown team: %s", id)
	}
	v.Members = []resolve.CoverPerson{}
	if !v.Group {
		for pid, p := range g.People {
			if p.TeamID == want && !pid.IsTeam() {
				v.Members = append(v.Members, resolve.CoverPerson{
					ID: string(pid), Name: cmp.Or(p.Name, string(pid)), Deactivated: p.Deactivated(),
				})
			}
		}
	}
	slices.SortFunc(v.Members, func(a, b resolve.CoverPerson) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	alias := subjectAliases(resolve.Risk(ix, 0))
	seen := make(map[teamDeclared]bool)
	v.Declared = []teamDeclared{}
	for _, gp := range groups {
		for _, tid := range gp.Owns {
			d := teamDeclared{Subject: cmp.Or(alias[string(tid)], string(tid)), By: cmp.Or(gp.Name, string(gp.ID)),
				ByID: string(gp.ID)}
			if !seen[d] {
				seen[d] = true
				v.Declared = append(v.Declared, d)
			}
		}
	}
	slices.SortFunc(v.Declared, func(a, b teamDeclared) int {
		return cmp.Or(strings.Compare(a.Subject, b.Subject), strings.Compare(a.ByID, b.ByID))
	})
	return toJSON(v)
}

// Coverage files every scored subject an area names under how many people with an open account
// are on record for it, as `whotoask risk --area` prints it. areasJSON is a JSON list of the
// subjects and folders that make up the area, such as ["services/payments", "ledger"].
func (h *Handle) Coverage(areasJSON string) (out string, err error) {
	defer rescue("coverage", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	var areas []string
	if err := json.Unmarshal([]byte(areasJSON), &areas); err != nil {
		return "", fmt.Errorf("core: coverage takes a JSON list of subjects and folders: %w", err)
	}
	if len(areas) == 0 {
		return "", errors.New("core: coverage needs an area, such as a subject or folder")
	}
	ix := l.eng.Index()
	all := resolve.Risk(ix, 0)
	return toJSON(resolve.Coverage(all, resolve.SubjectFolders(ix, all), areas))
}

// areaChoicesView is the JSON shape AreaChoices returns.
type areaChoicesView struct {
	// Choices lists each subject and folder that can be picked as an area, in name order.
	Choices []resolve.AreaChoice `json:"choices"`
}

// AreaChoices lists what Coverage can take as an area: every scored subject and every folder
// recorded for one, each marked subject or folder, in name order. No choice is a person or a team.
func (h *Handle) AreaChoices() (out string, err error) {
	defer rescue("area choices", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	all := resolve.Risk(ix, 0)
	return toJSON(areaChoicesView{Choices: resolve.AreaChoices(all, resolve.SubjectFolders(ix, all))})
}

// selfView is the JSON shape MyRecord, ClaimSelf, and ForgetPerson return: which person in the
// index is the user, and how that is known.
type selfView struct {
	// Person is the canonical id of the user's own record, empty when none is tied.
	Person string `json:"person"`
	// Name is the display name of the user's own record, empty when none is tied.
	Name string `json:"name"`
	// Via names the sources whose sign-ins tied the record, or holds "picked" for a record
	// picked by hand. It is empty when none is tied.
	Via []string `json:"via"`
	// At is when the newest answer behind the tie was saved, RFC 3339, empty when none is tied.
	At string `json:"at"`
	// Conflict names the sources whose sign-ins name different people, so none is tied.
	Conflict []string `json:"conflict"`
	// CanPick reports whether the user may pick their record by hand: nothing ties one, no
	// sign-ins disagree, no pick was made before, and the index is not the sample company.
	CanPick bool `json:"canPick"`
}

// selfOf reads which person in l's index is the user.
func (h *Handle) selfOf(l *loaded) (selfView, error) {
	ix := l.eng.Index()
	rec, err := h.store.LoadSelf()
	if err != nil {
		return selfView{}, fmt.Errorf("core: own record: %w", err)
	}
	loadedAt, err := h.store.LoadSample()
	if err != nil {
		return selfView{}, fmt.Errorf("core: %w", err)
	}
	tie := rec.Tie(ix)
	v := selfView{Via: []string{}, Conflict: []string{}}
	v.Conflict = append(v.Conflict, tie.Conflict...)
	if tie.Person == "" {
		v.CanPick = len(tie.Conflict) == 0 && rec.Picked == nil && loadedAt.IsZero()
		return v, nil
	}
	v.Person = string(tie.Person)
	v.Via = append(v.Via, tie.Via...)
	v.At = tie.At.UTC().Format(time.RFC3339)
	if p := ix.Graph.People[tie.Person]; p != nil {
		v.Name = p.Name
	}
	return v, nil
}

// MyRecord reports which person in the index is the user: the record a GitHub, Jira, or
// Confluence sign-in names, or the one picked by hand when none does, and how that is known.
// Slack and PagerDuty are never asked. Two sign-ins naming two different people tie nothing and
// say which. It is not named Self, since gomobile would bind that over NSObject's own self.
func (h *Handle) MyRecord() (out string, err error) {
	defer rescue("my record", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	v, err := h.selfOf(l)
	if err != nil {
		return "", err
	}
	return toJSON(v)
}

// ClaimSelf records the person with canonical id as the user's own record, picked by hand at
// nowUnix, the host's clock in seconds since the Unix epoch, and returns what MyRecord returns. It
// is allowed once per data directory and only while no sign-in names anyone, and only a reset
// takes it back. It refuses on the sample company, and for a team of record or anyone not in
// the index.
func (h *Handle) ClaimSelf(id string, nowUnix int64) (out string, err error) {
	defer rescue("claim self", &err)
	if _, err := h.built(); err != nil {
		return "", err
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	unlock, err := util.LockFile(h.store.Dir().Index() + util.LockSuffix)
	if err != nil {
		return "", fmt.Errorf("core: own record: %w", err)
	}
	defer unlock()
	l := h.current()
	if err := h.store.ClaimSelf(l.eng.Index(), id, time.Unix(nowUnix, 0)); err != nil {
		return "", fmt.Errorf("core: own record: %w", err)
	}
	v, err := h.selfOf(l)
	if err != nil {
		return "", err
	}
	return toJSON(v)
}

// ForgetPerson purges the person with canonical id from everything the data directory holds,
// as `whotoask forget` does: the index, the conversations, the recorded facts, the change log,
// the feedback votes, the record tied to the user, and every pin, saved ask, page item, and
// kept question that names them, and lists every identifier they were known by so no later
// index brings them back. It returns what MyRecord returns afterward. It refuses on the sample
// company, and for a team of record or anyone not in the index.
func (h *Handle) ForgetPerson(id string) (out string, err error) {
	defer rescue("forget person", &err)
	if _, err := h.built(); err != nil {
		return "", err
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := h.refuseSample(); err != nil {
		return "", err
	}
	unlock, err := util.LockFile(h.store.Dir().Index() + util.LockSuffix)
	if err != nil {
		return "", fmt.Errorf("core: forget: %w", err)
	}
	defer unlock()
	// The purge reads the index and its sources from disk, not the loaded copy, so it saves
	// exactly what a fold would have read and never a graph a question is reading.
	ix, err := h.store.LoadIndex()
	if err != nil {
		return "", fmt.Errorf("core: forget: %w", err)
	}
	if err := h.store.LoadSources(ix); err != nil {
		return "", fmt.Errorf("core: forget: %w", err)
	}
	key := model.ID(strings.TrimSpace(id))
	p := ix.Graph.People[ix.CanonicalID(key)]
	switch {
	case p == nil:
		return "", fmt.Errorf("core: unknown person: %s", id)
	case p.ID.IsTeam():
		return "", fmt.Errorf("core: %s is a team of record, not a person", cmp.Or(p.Name, string(p.ID)))
	}
	if _, err := h.store.ForgetPerson(ix, p, nil); err != nil {
		return "", fmt.Errorf("core: forget: %w", err)
	}
	if err := h.reload(); err != nil {
		return "", fmt.Errorf("core: forget saved, but the index would not load: "+
			"open the data directory again: %w", err)
	}
	v, err := h.selfOf(h.current())
	if err != nil {
		return "", err
	}
	return toJSON(v)
}

// Recall finds past conversations about query that the user took part in: the person My record
// ties to them, by a sign-in or a pick. It takes no person, so no caller can read anyone else's
// conversations, and it refuses when no record is tied.
func (h *Handle) Recall(query string, limit int) (out string, err error) {
	defer rescue("recall", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	me, err := h.store.OwnRecord(l.eng.Index())
	if err != nil {
		return "", fmt.Errorf("core: recall: %w", err)
	}
	ans := l.eng.Recaller(l.episodes).Resolve(context.Background(),
		recall.Query{Text: strings.TrimSpace(query), Person: me, Limit: clampLimit(limit)})
	return toJSON(ans)
}

// statusView is the JSON shape Status returns.
type statusView struct {
	// People is the number of people indexed, deactivated people included.
	People int `json:"people"`
	// Deactivated is how many of People have every known account deactivated.
	Deactivated int `json:"deactivated,omitempty"`
	// Channels is the number of channels indexed.
	Channels int `json:"channels"`
	// Teams is the number of teams of record indexed.
	Teams int `json:"teams"`
	// Subjects counts the subjects people are on record for, folded to one per
	// group.
	Subjects int `json:"subjects"`
	// Words counts topics mined from prose that do not read as a subject.
	Words int `json:"words"`
	// Sources maps each source name to the records it contributed.
	Sources map[string]int `json:"sources"`
	// Embeddings reports whether the index carries vectors.
	Embeddings bool `json:"embeddings"`
	// Conversations is the number of conversations recall can search.
	Conversations int `json:"conversations"`
	// Sealed reports whether the index was opened with a key.
	Sealed bool `json:"sealed"`
	// BuiltAt is when the index was last written, RFC 3339, empty when never.
	BuiltAt string `json:"built_at,omitempty"`
	// ReadAt is when a source last indexed successfully, RFC 3339, empty when
	// no recorded run says.
	ReadAt string `json:"read_at,omitempty"`
	// AgeSeconds is how long before now ReadAt was, or BuiltAt when ReadAt is
	// empty.
	AgeSeconds int64 `json:"age_seconds"`
	// Scopes lists each recorded index run in source then scope order, or each
	// source once under the scope "sample" when the index holds sample data.
	Scopes []scopeView `json:"scopes"`
	// Sample reports whether the index holds the sample company.
	Sample bool `json:"sample"`
	// LoadedAt is when the sample company was loaded, RFC 3339, empty when it was not.
	LoadedAt string `json:"loaded_at,omitempty"`
	// Hosts lists each host a source contacted in the runs the host log keeps, by host then
	// source.
	Hosts []engine.ContactedHost `json:"hosts"`
	// Excluded is how many people the exclusion list keeps out of the index.
	Excluded int `json:"excluded"`
	// Policy is the egress policy the core runs under.
	Policy engine.PolicyInForce `json:"policy"`
}

// scopeView is one recorded index run in the JSON Status returns.
type scopeView struct {
	// Source is the source the run reads.
	Source string `json:"source"`
	// Scope is the refresh key the run was recorded under.
	Scope string `json:"scope"`
	// RanAt is when the scope last indexed successfully, RFC 3339, empty when
	// not known.
	RanAt string `json:"ran_at,omitempty"`
	// AgeSeconds is how long before now RanAt was, zero when RanAt is empty.
	AgeSeconds int64 `json:"age_seconds"`
	// AttemptedAt is when the scope was last tried, RFC 3339, empty when not known.
	AttemptedAt string `json:"attempted_at,omitempty"`
	// Error is why the last try failed, empty when it succeeded.
	Error string `json:"error,omitempty"`
	// Kind is what sort of failure Error is, unreachable, outage, or rate_limit, empty
	// when it has none.
	Kind engine.FailureKind `json:"kind,omitempty"`
	// Host is the host that could not be reached when Kind is unreachable.
	Host string `json:"host,omitempty"`
	// Misses counts the tries since the source last worked that could not reach it
	// or met trouble of its own, back to back. A try a person asked for counts
	// only when it is the first.
	Misses int `json:"misses,omitempty"`
	// Waiting reports a failed last try that is likely to pass on its own, which
	// the app shows with no failure mark.
	Waiting bool `json:"waiting"`
	// Found is what the scope's last successful run read, absent when the run
	// was recorded without it.
	Found *engine.Outcome `json:"found,omitempty"`
	// Conversations reports whether the run records who took part in each
	// conversation. It is false for sample data, which no run read.
	Conversations bool `json:"conversations"`
}

// scopeViews reads the recorded index runs and says how old each is at now.
func (h *Handle) scopeViews(now time.Time) ([]scopeView, error) {
	inv, err := h.store.LoadInvocations()
	if err != nil {
		return nil, fmt.Errorf("core: status: %w", err)
	}
	views := []scopeView{}
	for _, source := range slices.Sorted(maps.Keys(inv)) {
		for _, scope := range slices.Sorted(maps.Keys(inv[source])) {
			run := inv[source][scope]
			v := scopeView{
				Source: source, Scope: scope, Error: run.Error, Found: run.Found,
				Kind: run.Kind, Host: run.Host, Misses: run.Misses, Waiting: run.Waiting(now),
				Conversations: run.RecordsEpisodes(source),
			}
			if !run.RanAt.IsZero() {
				v.RanAt = run.RanAt.UTC().Format(time.RFC3339)
				v.AgeSeconds = max(0, int64(now.Sub(run.RanAt)/time.Second))
			}
			if !run.AttemptedAt.IsZero() {
				v.AttemptedAt = run.AttemptedAt.UTC().Format(time.RFC3339)
			}
			views = append(views, v)
		}
	}
	return views, nil
}

// Status reports what the index holds and how old it is at nowUnix, the host's
// clock in seconds since the Unix epoch, beside the hosts each source contacted,
// how many people the exclusion list keeps out, and the policy in force. A
// directory with no index yet reports zero counts and no build time.
func (h *Handle) Status(nowUnix int64) (out string, err error) {
	defer rescue("status", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	now := time.Unix(nowUnix, 0)
	scopes, err := h.scopeViews(now)
	if err != nil {
		return "", err
	}
	readAt, err := h.store.LastRead()
	if err != nil {
		return "", fmt.Errorf("core: status: %w", err)
	}
	loadedAt, err := h.store.LoadSample()
	if err != nil {
		return "", fmt.Errorf("core: status: %w", err)
	}
	v := statusView{Sources: map[string]int{}, Sealed: h.sealed, Scopes: scopes, Sample: !loadedAt.IsZero()}
	if v.Sample {
		v.LoadedAt = loadedAt.UTC().Format(time.RFC3339)
	}
	hosts, err := h.store.LoadHosts()
	if err != nil {
		return "", fmt.Errorf("core: status: %w", err)
	}
	excluded, err := h.store.LoadExclusions()
	if err != nil {
		return "", fmt.Errorf("core: status: %w", err)
	}
	v.Hosts, v.Excluded, v.Policy = hosts.Contacted(), excluded.Len(), engine.PolicyOf(policy.Default())
	l := h.current()
	if l == nil {
		return toJSON(v)
	}
	st := l.eng.Status(now)
	v.People, v.Channels, v.Teams, v.Subjects, v.Words = st.People, st.Channels, st.Teams, st.Subjects, st.Words
	v.Deactivated = st.Deactivated
	v.Sources, v.Embeddings, v.Conversations = st.Sources, st.Embeddings, l.episodes.Len()
	if !st.BuiltAt.IsZero() {
		v.BuiltAt = st.BuiltAt.UTC().Format(time.RFC3339)
		v.AgeSeconds = int64(st.Age / time.Second)
		if !v.Sample && !readAt.IsZero() {
			v.ReadAt = readAt.UTC().Format(time.RFC3339)
			v.AgeSeconds = max(0, int64(now.Sub(readAt)/time.Second))
		}
	}
	if v.Sample {
		v.Scopes = sampleScopes(st.Sources, loadedAt, now)
	}
	return toJSON(v)
}

// sampleScopes lists each source of a sample index once, as loaded at loadedAt.
func sampleScopes(sources map[string]int, loadedAt, now time.Time) []scopeView {
	views := []scopeView{}
	for _, source := range slices.Sorted(maps.Keys(sources)) {
		views = append(views, scopeView{
			Source: source, Scope: "sample", RanAt: loadedAt.UTC().Format(time.RFC3339),
			AgeSeconds: max(0, int64(now.Sub(loadedAt)/time.Second)),
		})
	}
	return views
}

// changesView is the JSON shape ChangesSince returns.
type changesView struct {
	// AsOf is when the newest counted fold ran, RFC 3339, empty when none.
	AsOf string `json:"as_of,omitempty"`
	// Entries is how many logged folds the answer merges.
	Entries int `json:"entries"`
	// Changes is the net of those folds: who and what joined or left.
	Changes index.Changes `json:"changes"`
}

// ChangesSince reports what changed in the index after sinceUnix, seconds since
// the Unix epoch, merged into one set of changes. Zero means everything the
// log holds. The host keeps its own last-look time and passes it in.
func (h *Handle) ChangesSince(sinceUnix int64) (out string, err error) {
	defer rescue("changes", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	entries, err := h.store.LoadChanges()
	if err != nil {
		return "", fmt.Errorf("core: changes: %w", err)
	}
	var v changesView
	for _, e := range entries {
		if e.At.Unix() <= sinceUnix {
			continue
		}
		v.Changes = v.Changes.Merge(e.Changes)
		v.Entries++
		v.AsOf = e.At.UTC().Format(time.RFC3339)
	}
	return toJSON(v)
}

// maxLog caps the progress log an Index or Refresh returns, keeping its end,
// so a long git run cannot grow the answer without bound.
const maxLog = 64 << 10

// tailLog keeps the last max bytes written to it and tells progress each line. Sources
// may log from more than one goroutine, so writes are serialized.
type tailLog struct {
	// mu serializes writes.
	mu sync.Mutex
	// buf holds the kept bytes.
	buf []byte
	// max is how many bytes to keep.
	max int
	// progress hears each complete line. Nil hears nothing.
	progress Progress
	// partial is the line still being written.
	partial []byte
}

// Write appends p, drops the oldest bytes past the cap, and tells progress each line p
// completes. Holding the lock through the call keeps the lines in order.
func (l *tailLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if len(l.buf) > l.max {
		l.buf = append([]byte(nil), l.buf[len(l.buf)-l.max:]...)
	}
	if l.progress == nil {
		return len(p), nil
	}
	l.partial = append(l.partial, p...)
	for {
		end := bytes.IndexByte(l.partial, '\n')
		if end < 0 {
			break
		}
		if line := strings.TrimSpace(string(l.partial[:end])); line != "" {
			l.progress.Line(line)
		}
		l.partial = l.partial[end+1:]
	}
	if len(l.partial) > maxLog {
		l.partial = nil
	}
	return len(p), nil
}

// String returns the kept log.
func (l *tailLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.buf)
}

// indexer returns the engine indexer every write on the handle runs through,
// so Index and Refresh cannot differ in policy, key, or credentials. It runs
// under the strict policy, reads credentials and stores the ones a source
// renews only through the host's Secrets, never prompts, and reads now as its
// clock. began is when the host's call arrived, which times what the run saves.
func (h *Handle) indexer(now, began time.Time, log *tailLog) *engine.Indexer {
	codec := h.store.Codec()
	return &engine.Indexer{
		Dir:      h.store.Dir(),
		Codec:    func() (vault.Codec, error) { return codec, nil },
		Policy:   policy.Default(),
		Creds:    h.secret,
		SaveCred: h.saveSecret,
		Log:      log,
		Stdin:    strings.NewReader(""),
		Now:      func() time.Time { return now },
		SavedAt:  func() time.Time { return savedAt(now, began) },
		// The host keeps one scope per source: after each run it forgets every
		// scope but the newest. A person who picks another file or folder means
		// to replace the old one, so its records go with it.
		SingleScope: true,
	}
}

// savedAt returns the time to stamp what a run saves now, when the host said it
// was now at the moment its call arrived, at began. A host moves its last look to
// the second a person closes the window, and a look that closed while the run was
// going has not seen this, so the stamp is the start of the next second, always
// later than any look before it. A call can wait its turn before it arrives, so a
// host clock a little behind this machine's is taken as having waited.
func savedAt(now, began time.Time) time.Time {
	at := now.Add(time.Since(began))
	if wall := time.Now(); wall.After(at) && wall.Sub(at) < time.Hour {
		at = wall
	}
	return at.Truncate(time.Second).Add(time.Second)
}

// reload loads the data directory again and swaps it in whole, so the next
// question sees what the write just saved. On failure the old load stays.
func (h *Handle) reload() error {
	l, err := load(h.store)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loaded = l
	return nil
}

// splitFlags splits a newline-separated flag list into its arguments, one
// per line, skipping blank lines. A line is passed as it is, so a path with a
// space in it needs no quoting.
func splitFlags(flags string) []string {
	var args []string
	for _, line := range strings.Split(flags, "\n") {
		if line != "" {
			args = append(args, line)
		}
	}
	return args
}

// indexView is the JSON shape Index returns.
type indexView struct {
	// Source is the source that was indexed.
	Source string `json:"source"`
	// Scope is the refresh key the run was recorded under.
	Scope string `json:"scope"`
	// Repos is how many repositories the run read, zero for a source other than git.
	Repos int `json:"repos"`
	// People is how many people the index holds after the run.
	People int `json:"people"`
	// Found is what the run found, counted the way the Index tab's source rows count it.
	Found *engine.Outcome `json:"found,omitempty"`
	// Log is the end of the run's progress output.
	Log string `json:"log"`
}

// Index reads one source and merges it into the index at nowUnix, the host's
// clock in seconds since the Unix epoch. flags holds the index flags the
// command line takes, one argument per line, such as "--repo-path" and a path
// on the next line, or "--file=/path/people.csv". A relative path is read
// against the working directory and recorded as an absolute one. The run is
// recorded the way the command line records it, so Refresh replays it later.
// Every run merges, so a second source adds to the first; to start over, Wipe
// then Index. Credentials come from the handle's Secrets. --policy is refused,
// since the core runs only under the strict policy. offline says the host had no
// network when the run started. A failure that would stop the source's recorded runs
// too, such as a rejected token, is saved on each of them.
func (h *Handle) Index(source, flags string, nowUnix int64, offline bool) (out string, err error) {
	defer rescue("index", &err)
	began := time.Now()
	if err := h.ready(); err != nil {
		return "", err
	}
	source = strings.TrimSpace(source)
	run, err := engine.IndexFromFlags(source, splitFlags(flags))
	if err != nil {
		return "", fmt.Errorf("core: index %s: %w", source, err)
	}
	if run.Policy != "" {
		return "", fmt.Errorf("core: index %s: %w: --policy is not accepted: "+
			"the core runs only under the strict policy", source, engine.ErrBadArgs)
	}
	if engine.ReadsStdin(source, run.Request.File) {
		return "", fmt.Errorf("core: index %s: %w: the source reads standard input, "+
			"which an app cannot supply: pass --file", source, engine.ErrBadArgs)
	}
	run.Request.Merge = true
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := h.refuseSample(); err != nil {
		return "", err
	}
	log := h.runLog()
	now := time.Unix(nowUnix, 0)
	x := h.indexer(now, began, log)
	ctx, done := h.begin()
	defer done()
	var scope string
	x.Record = func(src, sc string) error {
		scope = sc
		return h.store.RecordInvocation(src, sc, run.Replay, now)
	}
	var read engine.Outcome
	x.Outcome = func(o engine.Outcome) { read = o }
	if err := x.Index(ctx, run.Request); err != nil {
		if ctx.Err() != nil {
			return "", engine.ErrCanceled
		}
		if recErr := h.store.RecordIndexFailure(source, now, err, offline); recErr != nil {
			fmt.Fprintf(log, "warning: could not save how index %s went: %v\n", source, recErr)
		}
		return "", fmt.Errorf("core: index %s: %w", source, err)
	}
	if err := h.store.RecordFound(source, scope, read); err != nil {
		fmt.Fprintf(log, "warning: could not save what index %s found: %v\n", source, err)
	}
	if err := h.reload(); err != nil {
		return "", fmt.Errorf("core: index %s saved, but it would not load: "+
			"open the data directory again: %w", source, err)
	}
	v := indexView{Source: source, Scope: scope, Repos: read.Repos, Found: &read, Log: log.String()}
	if l := h.current(); l != nil {
		v.People = l.eng.Status(now).People
	}
	return toJSON(v)
}

// refreshResult is one replayed scope in the JSON Refresh returns.
type refreshResult struct {
	// Source is the replayed source.
	Source string `json:"source"`
	// Scope is the refresh key the flags were recorded under.
	Scope string `json:"scope"`
	// RanAt is when the refresh ran, RFC 3339.
	RanAt string `json:"ran_at"`
	// OK is true when the scope indexed without error.
	OK bool `json:"ok"`
	// Error is the scope's failure, empty when OK.
	Error string `json:"error,omitempty"`
	// Found is what the scope read, absent when it failed.
	Found *engine.Outcome `json:"found,omitempty"`
}

// heldScope is one scope a refresh did not read yet, in the JSON Refresh returns.
type heldScope struct {
	// Source is the source that was not read.
	Source string `json:"source"`
	// Scope is the refresh key the flags were recorded under.
	Scope string `json:"scope"`
	// Until is when a refresh reads it again, RFC 3339. Index reads it at any time.
	Until string `json:"until"`
}

// refreshView is the JSON shape Refresh returns.
type refreshView struct {
	// OK is true when every replayed scope succeeded.
	OK bool `json:"ok"`
	// Canceled is true when the host stopped the run before every scope ran.
	Canceled bool `json:"canceled,omitempty"`
	// Results lists each replayed scope in source then scope order.
	Results []refreshResult `json:"results"`
	// Held lists each recorded scope this refresh left unread because its source is read at most
	// once a day, absent when there is none. A held scope has no result.
	Held []heldScope `json:"held,omitempty"`
	// Log is the end of the refresh's progress output.
	Log string `json:"log"`
}

// Refresh replays every recorded index run of the named sources at nowUnix,
// the host's clock in seconds since the Unix epoch. sources is a comma list,
// or empty for every recorded source. One scope failing, such as on an expired
// token, does not stop the others: the answer lists each scope with its error,
// and ok is false. An error is returned only when nothing could run, or when
// Cancel stopped the run before any scope finished, which is engine.ErrCanceled.
// Canceled later, the answer lists what finished and canceled is true. A scope whose
// source is read at most once a day and was read since is under held instead. onItsOwn
// says the host started the run and no person asked for it, and offline that it had
// no network when the run started. Both are recorded with each failure.
func (h *Handle) Refresh(sources string, nowUnix int64, onItsOwn, offline bool) (out string, err error) {
	defer rescue("refresh", &err)
	began := time.Now()
	if err := h.ready(); err != nil {
		return "", err
	}
	var names []string
	for _, name := range strings.Split(sources, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := engine.SourceByName(name); !ok {
			return "", fmt.Errorf("core: refresh: %w: %q (want %s)", engine.ErrUnknownSource, name,
				engine.SourceNames())
		}
		names = append(names, name)
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := h.refuseSample(); err != nil {
		return "", err
	}
	now := time.Unix(nowUnix, 0)
	log := h.runLog()
	ctx, done := h.begin()
	defer done()
	x := h.indexer(now, began, log)
	x.Try = engine.Try{OnItsOwn: onItsOwn, Offline: offline}
	var held []heldScope
	x.Held = func(source, scope string, until time.Time) {
		held = append(held, heldScope{Source: source, Scope: scope, Until: until.UTC().Format(time.RFC3339)})
	}
	results, err := x.Refresh(ctx, names, now)
	if errors.Is(err, engine.ErrNothingRecorded) {
		return "", engine.ErrNothingRecorded
	}
	canceled := errors.Is(err, context.Canceled)
	if canceled && len(results) == 0 {
		return "", engine.ErrCanceled
	}
	if err != nil && len(results) == 0 {
		return "", fmt.Errorf("core: refresh: %w", err)
	}
	v := refreshView{OK: err == nil, Canceled: canceled, Results: []refreshResult{}, Held: held}
	ranOK := false
	for _, r := range results {
		rr := refreshResult{
			Source: r.Source, Scope: r.Scope, RanAt: r.RanAt.UTC().Format(time.RFC3339), OK: r.OK, Found: r.Found,
		}
		if r.Err != nil {
			rr.Error = r.Err.Error()
		}
		ranOK = ranOK || r.OK
		v.Results = append(v.Results, rr)
	}
	if ranOK {
		if err := h.reload(); err != nil {
			return "", fmt.Errorf("core: refresh saved, but the index would not load: "+
				"open the data directory again: %w", err)
		}
	}
	v.Log = log.String()
	return toJSON(v)
}

// ForgetScopes stops Refresh replaying what source recorded, except the scope named keep, which
// an Index answer gives. An empty keep forgets them all. What they put in the index stays until
// a wipe. A place the host no longer holds access to could only fail on every refresh from then
// on, and a project a person took out of Settings should not go on being read.
func (h *Handle) ForgetScopes(source, keep string) (err error) {
	defer rescue("forget scopes", &err)
	if err := h.ready(); err != nil {
		return err
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if err := h.store.DropScopes(source, keep); err != nil {
		return fmt.Errorf("core: forget scopes: %w", err)
	}
	return nil
}

// refuseSample returns engine.ErrSample when the index holds sample data, so real
// sources never merge into it.
func (h *Handle) refuseSample() error {
	loadedAt, err := h.store.LoadSample()
	if err != nil {
		return fmt.Errorf("core: %w", err)
	}
	if !loadedAt.IsZero() {
		return engine.ErrSample
	}
	return nil
}

// sampleView is the JSON shape ImportSample returns.
type sampleView struct {
	// People is the number of people the sample holds.
	People int `json:"people"`
	// Channels is the number of channels the sample holds.
	Channels int `json:"channels"`
	// Sources is the number of sources the sample was built from.
	Sources int `json:"sources"`
	// LoadedAt is when the sample was loaded, RFC 3339.
	LoadedAt string `json:"loaded_at"`
}

// ImportSample copies the sample company at dir, a plain index.json and
// episodes.json the app bundles, into the data directory under the handle's key
// at nowUnix, the host's clock in seconds since the Unix epoch. It refuses a
// directory holding real data, and loading over an earlier sample replaces it.
// The marker goes first, so an import cut short can never leave sample data that
// reads as real. Until a wipe, Index and Refresh refuse, since nothing about a
// simulated company can be refreshed.
func (h *Handle) ImportSample(dir string, nowUnix int64) (out string, err error) {
	defer rescue("load sample", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	earlier, err := h.store.LoadSample()
	if err != nil {
		return "", fmt.Errorf("core: load sample: %w", err)
	}
	old := h.current()
	if old != nil && earlier.IsZero() {
		return "", engine.ErrRealIndex
	}
	now := time.Unix(nowUnix, 0)
	src := engine.NewStore(engine.Dir(dir), nil).WithNow(func() time.Time { return now })
	ix, err := src.LoadIndex()
	if err != nil {
		return "", fmt.Errorf("core: load sample: %w", err)
	}
	eps, err := src.LoadEpisodes()
	if err != nil {
		return "", fmt.Errorf("core: load sample: %w", err)
	}
	if err := h.store.SaveSample(now); err != nil {
		return "", fmt.Errorf("core: load sample: %w", err)
	}
	if err := h.saveSample(ix, eps, old != nil, now); err != nil {
		return "", fmt.Errorf("core: load sample: %w", err)
	}
	if err := h.reload(); err != nil {
		return "", fmt.Errorf("core: load sample: saved, but it would not load: %w", err)
	}
	st := h.current().eng.Status(now)
	return toJSON(sampleView{
		People: st.People, Channels: st.Channels, Sources: len(st.Sources),
		LoadedAt: now.UTC().Format(time.RFC3339),
	})
}

// saveSample writes the sample under the handle's key and replaces the change
// log with the one entry a load into an empty directory records, so a record an
// earlier build or an earlier sample wrote never outlives the load. A reload over
// an earlier sample keeps that entry's time, so the same sample loaded again
// shows nothing new since the last look.
func (h *Handle) saveSample(ix *index.Index, eps *episode.Store, reload bool, now time.Time) error {
	if err := h.store.SaveIndex(ix); err != nil {
		return err
	}
	if err := h.store.SaveEpisodes(eps); err != nil {
		return err
	}
	at := now
	if reload {
		entries, err := h.store.LoadChanges()
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			at = entries[0].At
		}
	}
	var log []engine.ChangeEntry
	if changes := index.Diff(nil, ix.Graph); !changes.Empty() {
		log = []engine.ChangeEntry{{At: at, Changes: changes}}
	}
	return h.store.SaveChanges(log)
}

// TokenHelp returns, as a JSON list, how to make the token each typed-token
// source needs, in the words the connect wizard prints.
func TokenHelp() (out string, err error) {
	defer rescue("token help", &err)
	return toJSON(tokenhelp.All())
}

// SiteAddress returns, as JSON, the Jira or Confluence site address raw as it is
// saved, tidied the way the connect wizard tidies it, and whether the site is on
// Atlassian's own cloud.
func SiteAddress(raw string) (out string, err error) {
	defer rescue("site address", &err)
	return toJSON(siteaddr.Clean(raw))
}

// wipeView is the JSON shape Wipe returns.
type wipeView struct {
	// Removed lists the files the wipe deleted.
	Removed []string `json:"removed"`
}

// Wipe deletes every file whotoask keeps in the data directory at dir, then the
// directory itself when nothing else is left in it. It needs no key, so a lost
// key never blocks a wipe. Files whotoask did not write are left in place. A
// handle open on dir still answers from memory afterward, so drop it. The
// host's own Keychain items are the host's to delete.
func Wipe(dir string) (out string, err error) {
	defer rescue("wipe", &err)
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("core: data directory is empty")
	}
	files, err := engine.Wipe(engine.Dir(dir))
	if err != nil {
		return "", fmt.Errorf("core: wipe: %w", err)
	}
	if files == nil {
		files = []string{}
	}
	return toJSON(wipeView{Removed: files})
}

// TeamsRedirect is where the Microsoft sign-in sends the app back to. The app's authentication
// session catches it by its scheme, so the app declares no URL type and runs no listener. The app
// registration lists it beside the command line's loopback address.
const TeamsRedirect = "msauth.com.dcadolph.whotoask://auth"

// pendingSignIn is a Microsoft Teams sign-in the host started and has not finished.
type pendingSignIn struct {
	// signIn exchanges the code for the tenant and app registration the host named.
	signIn *graph.SignIn
	// tenant is the directory id or domain, as stored after the sign-in.
	tenant string
	// clientID is the app registration's application id, as stored after the sign-in.
	clientID string
	// state is the value the answer must carry back.
	state string
	// verifier is the PKCE verifier the exchange proves the sign-in with.
	verifier string
}

// signInError is a Microsoft Teams sign-in that did not go through, worded as the sentence the
// app shows. It matches graph.ErrSignIn.
type signInError struct {
	// text says what happened, with Microsoft's error and AADSTS code when Microsoft refused.
	text string
}

// Error returns the sentence.
func (e signInError) Error() string { return "core: " + e.text }

// Unwrap returns graph.ErrSignIn, so a caller can tell a refused sign-in from a failure to reach
// Microsoft.
func (e signInError) Unwrap() error { return graph.ErrSignIn }

// teamsRedirected reports whether back is TeamsRedirect. The scheme and host match in any case,
// and a path of one slash counts as none, because Microsoft sends the answer to auth/.
func teamsRedirected(back *url.URL) bool {
	want, err := url.Parse(TeamsRedirect)
	if err != nil {
		return false
	}
	return strings.EqualFold(back.Scheme, want.Scheme) && strings.EqualFold(back.Host, want.Host) &&
		strings.TrimSuffix(back.Path, "/") == want.Path && back.User == nil && back.Port() == ""
}

// unfinished says the sign-in stopped on this side for why, before or without Microsoft refusing.
func unfinished(why string) error {
	return signInError{text: "the Teams sign-in did not finish: " + why}
}

// refused says Microsoft refused the sign-in when err is a refusal, and wraps err otherwise.
func refused(err error) error {
	if errors.Is(err, graph.ErrSignIn) {
		return signInError{text: "Microsoft refused the Teams sign-in (" + engine.SignInCode(err) + ")"}
	}
	return fmt.Errorf("core: the Teams sign-in did not finish: %w", err)
}

// TeamsSignInStart begins a Microsoft Teams sign-in for the app registration clientID in tenant
// and returns the address of Microsoft's sign-in page. The page sends the browser back to
// TeamsRedirect, and the host hands that address to TeamsSignInFinish. The state and PKCE
// verifier stay on the handle in memory, and a second start replaces the first. The sign-in
// root is login.microsoftonline.com, or what the host's Secrets holds under
// WHOTOASK_TEAMS_AUTHORITY. Nothing is sent anywhere.
func (h *Handle) TeamsSignInStart(tenant, clientID string) (out string, err error) {
	defer rescue("teams sign-in start", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	s, err := graph.NewSignIn(tenant, clientID, graph.WithAuthority(h.secret(engine.TeamsAuthorityEnv)))
	if err != nil {
		return "", signInError{text: "the Teams sign-in could not start: " + engine.SignInCode(err)}
	}
	authURL, state, verifier, err := s.AuthorizeURL(TeamsRedirect)
	if err != nil {
		return "", fmt.Errorf("core: the Teams sign-in could not start: %w", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.signIn = &pendingSignIn{
		signIn: s, tenant: strings.TrimSpace(tenant), clientID: strings.TrimSpace(clientID),
		state: state, verifier: verifier,
	}
	return authURL, nil
}

// TeamsSignInFinish finishes the sign-in TeamsSignInStart began from callbackURL, the address
// Microsoft's page sent the browser back to, at nowUnix, the host's clock in seconds since the
// Unix epoch. The address must be TeamsRedirect and carry the sign-in's state. An address that
// carries Microsoft's error= is refused with its code. The code is traded for tokens under the
// host log, so the log names the sign-in host as a teams run. The tenant, the client id, and the
// refresh token are stored through the host's Secrets, the refresh token last. The access token
// is dropped. A sign-in is finished once: any answer, good or bad, ends it.
func (h *Handle) TeamsSignInFinish(callbackURL string, nowUnix int64) (err error) {
	defer rescue("teams sign-in finish", &err)
	if err := h.ready(); err != nil {
		return err
	}
	h.mu.Lock()
	p := h.signIn
	h.signIn = nil
	h.mu.Unlock()
	if p == nil {
		return unfinished("no sign-in was waiting, so sign in again")
	}
	back, err := url.Parse(strings.TrimSpace(callbackURL))
	if err != nil || !teamsRedirected(back) {
		return unfinished("the answer did not come back to WhoToAsk")
	}
	q := back.Query()
	code, err := graph.Callback(q, p.state)
	switch {
	case err != nil && q.Get("error") != "" && q.Get("state") == p.state:
		return refused(err)
	case err != nil:
		return unfinished(engine.SignInCode(err))
	}
	now := time.Unix(nowUnix, 0)
	ctx, saveHosts := h.indexer(now, now, &tailLog{max: maxLog}).TrackHosts(context.Background(), "teams")
	tokens, err := p.signIn.Exchange(ctx, code, p.verifier, TeamsRedirect)
	saveHosts()
	if err != nil {
		return refused(err)
	}
	if tokens.Refresh == "" {
		return unfinished("Microsoft sent no refresh token")
	}
	for _, c := range [][2]string{
		{engine.TeamsTenantEnv, p.tenant}, {engine.TeamsClientIDEnv, p.clientID},
		{engine.TeamsRefreshTokenEnv, tokens.Refresh},
	} {
		if err := h.saveSecret(c[0], c[1]); err != nil {
			return fmt.Errorf("core: the Teams sign-in could not be stored under %s: %w", c[0], err)
		}
	}
	return nil
}
