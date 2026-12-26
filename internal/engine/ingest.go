package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/llm"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/policy"
	"github.com/dcadolph/whotoask/internal/resolve"
	"github.com/dcadolph/whotoask/internal/state"
	"github.com/dcadolph/whotoask/internal/text"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Passphrase labels name the sealed file an Unlock is asked to open, so a
// caller that prompts can say which one it wants.
const (
	// IndexPassphrase labels the index.
	IndexPassphrase = "Index passphrase"
	// EpisodesPassphrase labels the conversation store.
	EpisodesPassphrase = "Conversations passphrase"
)

// UnlockFunc obtains a codec for a sealed file the configured codec could not
// open. It calls try with each candidate and returns the first one try
// accepts. A terminal prompts for a passphrase; an app reads its keychain.
type UnlockFunc func(label string, try func(vault.Codec) error) (vault.Codec, error)

// Indexer reads sources and folds them into the index in a data directory. It
// never prompts: credentials, keys, and the refresh record come through its
// function fields, so the command line and an app drive it the same way.
type Indexer struct {
	// Dir is the data directory the index and its sidecars live in.
	Dir Dir
	// Codec resolves the at-rest codec. It is called where a sealed file is
	// first read or written, never earlier, so a bad key surfaces after the
	// fetch as it always has. Nil means plain JSON.
	Codec func() (vault.Codec, error)
	// Unlock is called when a file is sealed and Codec cannot open it. Nil
	// leaves the sealed error as the result.
	Unlock UnlockFunc
	// Policy is the egress policy for private channels, archives, and the
	// embedding host.
	Policy policy.Policy
	// PolicyFor resolves the policy a refreshed scope runs under from the
	// --policy value it was recorded with, empty when none was. Nil runs every
	// scope under Policy.
	PolicyFor func(recorded string) (policy.Policy, error)
	// Creds reads one credential by its environment variable name.
	Creds func(env string) string
	// SaveCred stores a credential a source renewed during a run, such as the
	// Microsoft Teams sign-in, by its environment variable name. Nil keeps the
	// renewed value for that run only.
	SaveCred func(name, value string) error
	// Record saves the flags a source was indexed with under its refresh
	// scope. Nil records nothing, which is what a refresh replaying a record
	// wants.
	Record func(source, scope string) error
	// Outcome receives what a successful index read, once, after the fold is
	// saved. Nil reports nothing.
	Outcome func(Outcome)
	// Held hears each scope a refresh left unread because its source is read at
	// most once in a while, and when a refresh next reads it. Nil hears nothing.
	Held func(source, scope string, until time.Time)
	// Log receives progress, warnings, and the change report.
	Log io.Writer
	// Stdin is what a source reading standard input reads.
	Stdin io.Reader
	// Now is the clock the index and the watermarks read. Nil means the system
	// clock.
	Now func() time.Time
	// SavedAt is the clock a change log entry is stamped by when it is saved. A
	// host that pins Now to when a run started sets it, so somebody who looks at
	// the changes while the run is going still sees what it saves on their next
	// look. Nil means Now.
	SavedAt func() time.Time
	// SingleScope makes a full read replace every other scope its source holds.
	// A host that keeps one scope per source, forgetting the old one when a
	// person picks a new file or folder, sets it. Unset, a second file or a
	// second set of repositories is kept beside the first.
	SingleScope bool
	// Try says who started a refresh and whether the host had a network. It is
	// recorded with each failure and changes nothing else.
	Try Try
	// Causes adds why a connection failed to each failed scope in the log. The
	// command line sets it; an app shows the plain sentence alone.
	Causes bool
	// unlocked is the codec an Unlock returned. It serves every later read and
	// write, so one passphrase covers the rest of the run.
	unlocked vault.Codec
}

// Outcome is what one successful index read, for a caller that reports it in
// plain words rather than as a refresh scope key. The refresh config keeps it
// per scope as what that scope last found.
type Outcome struct {
	// Repos is how many repositories the git source read, zero for other sources.
	Repos int `json:"repos"`
	// People is how many people in the index hold a record from this source, counted
	// after identities are joined, so it never exceeds the headline.
	People int `json:"people"`
	// Channels is how many distinct channels the source holds after the run.
	Channels int `json:"channels"`
	// Read is how many units of the source the run read to the end: channels for
	// Slack, repositories for GitHub, one for a source read as a single query,
	// zero for a source that keeps no positions. It is always written, so a run
	// that read nothing is told apart from a record made before runs counted it.
	Read int `json:"read"`
	// Skipped is how many units of the source, such as channels or repositories,
	// the run could not read. Each keeps its place and is read by a later run.
	Skipped int `json:"skipped,omitempty"`
	// InNoChannel is true when a Slack run read nothing because the app has not
	// been invited to any channel.
	InNoChannel bool `json:"in_no_channel,omitempty"`
}

// unitCounts returns how many units src read to the end and how many it could
// not read in its most recent Fetch, both zero for a source that does not
// report positions.
func unitCounts(src connector.Source) (read, skipped int) {
	res, ok := src.(connector.Resumable)
	if !ok {
		return 0, 0
	}
	return len(res.Positions()), len(res.Skipped())
}

// inNoChannel reports whether src is a chat source whose app was in no channel
// on its most recent Fetch, false for a source that does not say.
func inNoChannel(src connector.Source) bool {
	chat, ok := src.(interface{ InNoChannel() bool })
	return ok && chat.InNoChannel()
}

// heldRecords returns what ix holds after a fold for source and for every source
// recs name. A full read holds exactly what it fetched; an incremental read
// fetches only what changed, often nothing, while the index still holds the rest,
// so counting the fetch would report an unchanged source as finding no one.
func heldRecords(ix *index.Index, source string, recs []connector.Record) []connector.Record {
	names := map[string]bool{source: true}
	for _, r := range recs {
		names[r.Source] = true
	}
	var held []connector.Record
	for _, name := range slices.Sorted(maps.Keys(names)) {
		held = append(held, ix.SourceRecords(name)...)
	}
	return held
}

// countRecords returns how many people in ix hold a person record among recs, and
// the distinct channels among recs by name. A record names its person by source
// id, else by email, as the index keys it, and the name resolves through the
// joined identities, so one person seen under many addresses or accounts counts
// once and the count never exceeds the people ix holds. A record with neither id
// nor email is not counted.
func countRecords(ix *index.Index, recs []connector.Record) (people, channels int) {
	persons := map[model.ID]bool{}
	chans := map[string]bool{}
	for _, r := range recs {
		switch r.Kind {
		case connector.KindPerson:
			key := strings.ToLower(strings.TrimSpace(r.PersonID))
			if key == "" {
				key = util.NormalizeEmail(r.Email)
			}
			if key == "" {
				continue
			}
			if id := ix.CanonicalID(model.ID(key)); ix.Graph.People[id] != nil && !id.IsTeam() {
				persons[id] = true
			}
		case connector.KindChannel:
			if r.Name != "" {
				chans[r.Name] = true
			}
		}
	}
	return len(persons), len(chans)
}

// IndexRequest names one source and the flags to read it with.
type IndexRequest struct {
	// Source is the registry name of the source to read.
	Source string
	// IndexArgs holds every other index flag.
	IndexArgs
}

// FoldParams holds the index-build knobs shared by the index and connect
// commands: how records fold into the existing graph and how the result
// decays, embeds, and reports.
type FoldParams struct {
	// Merge adds records onto the existing index instead of replacing it.
	Merge bool
	// Incremental folds a since-limited fetch into the source's existing
	// records instead of replacing them, so a partial re-read keeps the people
	// and topics it did not re-fetch. It always runs inside a merge.
	Incremental bool
	// Source is the registry name of the source being read, empty when the
	// records come from no one source.
	Source string
	// Supersede reports whether a full read of Source replaces the records
	// held under another scope of it, or returns an error when the read must
	// be refused. Nil replaces only the scopes the records themselves carry.
	Supersede func(held string) (bool, error)
	// AllowShrink accepts a source that returned far less than it did last
	// time, which is otherwise refused as a truncated read.
	AllowShrink bool
	// HalfLifeDays halves a dated record's weight after this many days; 0
	// disables decay.
	HalfLifeDays int
	// AliasesFile joins one person across sources by canonical id when set.
	AliasesFile string
	// Embed generates embeddings via Ollama when true.
	Embed bool
	// EmbedModel names the Ollama embedding model; empty uses the default.
	EmbedModel string
	// OllamaURL is the Ollama base URL for embedding.
	OllamaURL string
	// ChangesFile writes the index diff as JSON to this path when set.
	ChangesFile string
	// Episodes are the conversations a source observed, stored beside the
	// index so recall can point back at them.
	Episodes []episode.Episode
	// Scope is the refresh scope the records were read under. It names what a
	// full read that returned nothing would take the place of.
	Scope string
	// run ties the fold to the run that read the records, nil when none did.
	run *foldRun
}

// foldRun is what a fold asks of the index run behind it, all under the index
// lock except the first check.
type foldRun struct {
	// check reports why the records can no longer be saved: the index is gone,
	// or another run moved the positions this one read from. It runs before the
	// lock is taken and again under it.
	check func() error
	// held reports whether ix holds what the run's positions say was read. An
	// increment on top of nothing would leave the rest missing.
	held func(ix *index.Index) bool
	// unread names what the run could not read that was read under scopes, which
	// the run takes the place of.
	unread func(scopes map[string]bool) ([]string, error)
	// opening runs right before the index is written, and saved right after, so
	// the positions move with the index and never apart from it.
	opening, saved func() error
	// quiet reports a read that may find nothing and keep what the index holds.
	quiet bool
	// complete reports a full read whose size says nothing about whether it worked:
	// it reached everything it was asked for on this machine, so coming back smaller
	// is no sign of a token or a rate limit.
	complete bool
}

// Index reads one source and folds it into the index: it decides whether the
// run is incremental, builds the source from the registry, indexes the
// records, and saves the refresh record and the watermark the next run resumes
// from. The hosts the run contacted go to the host log whether it succeeds,
// fails, or is canceled.
func (x *Indexer) Index(ctx context.Context, req IndexRequest) error {
	had := x.indexExists()
	// A wipe during the run took the host log too, and it stays gone.
	ctx, saveHosts := x.trackHosts(ctx, req.Source, func() bool { return !had || x.indexExists() })
	defer saveHosts()
	if req.Archive {
		if err := x.guardArchive(); err != nil {
			return err
		}
	}
	spec, ok := SourceByName(req.Source)
	if !ok {
		return fmt.Errorf("%w: %q (want %s)", ErrUnknownSource, req.Source, SourceNames())
	}
	stored := x.scrubStored(true)
	quiet := req.Source == "git" && !req.Full
	for range maxReads {
		err := x.indexOnce(ctx, req, spec, had, quiet)
		switch {
		case errors.Is(err, errMoved):
			fmt.Fprintf(x.log(), "%s: another run saved what it read first, so this one reads again from there\n", req.Source)
		case errors.Is(err, errNotHeld):
			fmt.Fprintf(x.log(), "%s: the index no longer holds what was read before, so this reads all of it\n", req.Source)
			req.Full = true
		default:
			if err == nil && !stored {
				// This version wrote all there is, so there is nothing to look over.
				if err := x.markScrubbed(); err != nil {
					x.scrubFailed(err)
				}
			}
			return err
		}
	}
	return ErrBusy
}

// maxReads is how often one run reads its source when other runs keep saving
// the same source first.
const maxReads = 4

// errMoved indicates another run moved the positions this run read from, so its
// records may already be in the index.
var errMoved = errors.New("the saved positions moved")

// errNotHeld indicates positions left from records the index no longer holds.
var errNotHeld = errors.New("the index does not hold what the positions say")

// indexOnce reads the source once and saves what it read. had says whether an
// index was there when the run began, and quiet whether finding nothing is fine.
func (x *Indexer) indexOnce(ctx context.Context, req IndexRequest, spec SourceSpec, had, quiet bool) error {
	scope := IndexScope(req.Source, ScopeInputs{
		JiraJQL: req.JiraJQL, JiraProjects: req.JiraProjects,
		ConfluenceCQL: req.ConfluenceCQL, ConfluenceSpaces: req.ConfluenceSpaces,
		GitHubRepos: req.Repos, GitHubOrg: req.GitHubOrg, IncludePrivate: req.IncludePrivate,
	})
	// An explicit --jira-jql or --confluence-cql is authoritative, so the
	// connector ignores the watermark and returns the full result. Folding
	// that would stack a copy every run, so such a source is never treated
	// as incremental: it replaces on every merge, as a full read does.
	canInc := incrementalCapable(req.Source) && !UsesExplicitQuery(req.Source, req.JiraJQL, req.ConfluenceCQL)
	from, err := x.startOf(&req, canInc, scope)
	if err != nil {
		return err
	}
	got, from, held, err := x.read(ctx, spec, &req, from, had)
	if err != nil {
		return err
	}
	recs, src := got.recs, got.src
	var out Outcome
	if g, isGit := src.(*connector.GitHistory); isGit {
		out.Repos = g.Repos()
	}
	out.Read, out.Skipped = unitCounts(src)
	out.InNoChannel = inNoChannel(src)
	// Every record carries the scope of the run that read it, the same key the
	// refresh record uses, so the index holds exactly the runs a refresh
	// replays. Without it a second file or repository replaced the first.
	rscope := RefreshScope(req.Source, scope, req.File, req.RepoPaths)
	for i := range recs {
		recs[i].Scope = rscope
	}
	run := &foldRun{
		check:  func() error { return x.checkStart(&req, scope, from, had) },
		held:   func(ix *index.Index) bool { return holdsStart(ix, req.Source, rscope, from) },
		unread: func(scopes map[string]bool) ([]string, error) { return x.unreadUnder(req.Source, scopes, src) },
		opening: func() error {
			// A replace drops what every other source held, so their positions go
			// first: were the run cut short in between, each is read in full.
			if !req.Merge {
				return x.forgetPositions()
			}
			return x.setPending(from.saved)
		},
		saved: func() error {
			if err := x.saveProgress(&req, scope, canInc, from, held, src); err != nil {
				return err
			}
			// Under the same lock too, or a wipe in between would leave a record
			// naming what was read.
			x.record(req.Source, rscope)
			return nil
		},
		// A repository with no commits in the window is quiet, not gone, unless
		// another one beside it could not be read.
		quiet: quiet && len(skipped(src)) == 0,
		// A repository read whole has its newest commits in it, while the index holds
		// every commit the refreshes before added, so half as many is no surprise. The
		// person asked for a refresh, not for this read, and has no flag to pass.
		complete: quiet && req.GitUntilDays == 0 && !from.incremental && readAll(src, from.saved),
	}
	ix, err := x.fold(ctx, recs, FoldParams{
		Source: req.Source, Scope: rscope, Supersede: x.supersede(spec, req.RepoPaths),
		Merge: req.Merge, Incremental: from.incremental, AllowShrink: req.AllowShrink, HalfLifeDays: req.HalfLifeDays,
		AliasesFile: req.AliasesFile, Embed: req.Embed, EmbedModel: req.EmbedModel, OllamaURL: req.OllamaURL,
		ChangesFile: req.ChangesFile, Episodes: got.eps, run: run,
	})
	if err != nil {
		return err
	}
	out.People, out.Channels = countRecords(ix, heldRecords(ix, req.Source, recs))
	// A source whose sign-in names its holder is asked once per run, after the
	// fold, so the answer resolves against the index the run just saved.
	if self, ok := src.(connector.SelfSource); ok && ctx.Err() == nil {
		x.tieSelf(ctx, req.Source, self, ix)
	}
	if x.Outcome != nil {
		x.Outcome(out)
	}
	return nil
}

// record saves how source was read under its refresh scope.
func (x *Indexer) record(source, scope string) {
	if x.Record == nil {
		return
	}
	if err := x.Record(source, scope); err != nil {
		fmt.Fprintf(x.log(), "warning: could not save refresh config: %v\n", err)
	}
}

// fetched is what one read of a source returned.
type fetched struct {
	// recs are the records.
	recs []connector.Record
	// eps are the conversations.
	eps []episode.Episode
	// src is the source, which knows where the read stopped.
	src connector.Source
}

// fetch reads the source once, starting where from says.
func (x *Indexer) fetch(ctx context.Context, spec SourceSpec, req *IndexRequest, from start) (fetched, error) {
	o := req.sourceOptions(x, from.positions, from.marks)
	o.Creds = x.resolveCreds(spec)
	recs, eps, src, err := FetchSource(ctx, spec, o)
	if err != nil {
		return fetched{}, err
	}
	// A connector may hand back what it read before a cancel with no error. Folding
	// that would store a partial read as complete.
	return fetched{recs: recs, eps: eps, src: src}, ctx.Err()
}

// read reads the source and settles whether what came back is an increment or
// takes the place of the older records. It returns what it read, the start that
// read really had, and what a full read missed that the index holds, when it
// was held back for that.
//
// A git repository whose history no longer contains the saved position, after a
// rebase, a squash merge, or a switch of branch, is read whole. Folded as an
// increment it would count the shared commits again, and one author's record
// covers every repository of the run, so all of them are read whole and take the
// place of the older records together.
//
// A full read that could not read something the index holds would drop it. That
// read is thrown away and the source read again from its saved positions
// instead, so what the others gained is added and nothing is lost. The full read
// stays due. See missedUnits for when it goes ahead anyway.
func (x *Indexer) read(
	ctx context.Context, spec SourceSpec, req *IndexRequest, from start, had bool,
) (fetched, start, []string, error) {
	fail := func(err error) (fetched, start, []string, error) { return fetched{}, start{}, nil, err }
	got, err := x.fetch(ctx, spec, req, from)
	if err != nil {
		return fail(err)
	}
	if whole := readWhole(got.src); from.incremental && len(whole) > 0 {
		alone := len(whole) == len(from.marks)
		from = start{saved: from.saved}
		if !alone {
			fmt.Fprintf(x.log(), "%s: reading every repository of this run in full to go with it\n", req.Source)
			if got, err = x.fetch(ctx, spec, req, from); err != nil {
				return fail(err)
			}
		}
	}
	if from.incremental || !had || req.AllowShrink {
		return got, from, nil, nil
	}
	missed := x.missedUnits(req.Source, from.saved, got.src)
	if len(missed) == 0 {
		return got, from, nil, nil
	}
	again, ok := resumeAnyway(req.Source, from)
	if !req.Merge || !ok {
		return fail(x.refuseFull(req.Source, from, missed))
	}
	fmt.Fprintf(x.log(), "%s: a full read that leaves out %s would drop what the index holds from there, "+
		"so this reads only what is new. The full read is tried again later\n", req.Source, strings.Join(missed, ", "))
	if got, err = x.fetch(ctx, spec, req, again); err != nil {
		return fail(err)
	}
	if len(readWhole(got.src)) > 0 {
		return fail(x.refuseFull(req.Source, from, missed))
	}
	return got, again, missed, nil
}

// refuseFull refuses a full read that missed names and cannot be made up for by
// an increment, and records when each was first missed.
func (x *Indexer) refuseFull(source string, from start, names []string) error {
	if err := x.holdFull(source, from.saved, names); err != nil {
		return err
	}
	return refuseUnread(source, names)
}

// skipped returns what src could not read, none for a source that does not say.
func skipped(src connector.Source) []string {
	if s, ok := src.(interface{ Skipped() []string }); ok {
		return s.Skipped()
	}
	return nil
}

// readWhole returns what a source read whole although it was given a position to
// resume from, because that position no longer holds.
func readWhole(src connector.Source) []string {
	if w, ok := src.(interface{ ReadWhole() []string }); ok {
		return w.ReadWhole()
	}
	return nil
}

// readAll reports whether src read every commit there was to read in every
// repository, false for a source that is not git. saved holds the positions of the
// read before, by state key.
func readAll(src connector.Source, saved map[string]state.Watermark) bool {
	g, ok := src.(*connector.GitHistory)
	if !ok || !g.Complete() {
		return false
	}
	for _, wm := range saved {
		if connector.CutShort(strings.TrimPrefix(wm.Scope, gitScopePrefix), wm.Mark) {
			return false
		}
	}
	return true
}

// checkStart reports whether what a run read can still be saved. It returns
// ErrCleared when the index it began from is gone, and errMoved when it is an
// increment and another run saved the same source since, so its records may
// already be counted.
func (x *Indexer) checkStart(req *IndexRequest, scope string, from start, had bool) error {
	if had && !x.indexExists() {
		return ErrCleared
	}
	if !from.incremental {
		return nil
	}
	saved, err := x.savedFor(req, scope)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(saved, from.saved) {
		return errMoved
	}
	return nil
}

// holdsStart reports whether ix holds records of what the positions in from say
// was read: under the run's own scope, or for git under any set of repositories
// that includes each one it resumes.
func holdsStart(ix *index.Index, source, scope string, from start) bool {
	if source != "git" {
		return ix.Replaces(source, map[string]bool{scope: true}) > 0
	}
	var lists []string
	for _, sc := range ix.Scopes("git") {
		if sc == "" {
			return true
		}
		lists = append(lists, ","+strings.TrimPrefix(sc, gitScopePrefix)+",")
	}
	// A scope can name the folder a repository is in.
	for path := range from.marks {
		if !slices.ContainsFunc(lists, func(list string) bool {
			return strings.Contains(list, ","+path+",") || strings.Contains(list, ","+filepath.Dir(path)+",")
		}) {
			return false
		}
	}
	return true
}

// unreadUnder names what src could not read that an earlier run read under one
// of scopes, by the saved positions of those scopes.
func (x *Indexer) unreadUnder(source string, scopes map[string]bool, src connector.Source) ([]string, error) {
	res, ok := src.(connector.Resumable)
	if !ok || len(res.Skipped()) == 0 {
		return nil, nil
	}
	st, err := x.loadState()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range res.Skipped() {
		for scope := range scopes {
			wm, _ := st.Get(source, scope)
			if _, ok := wm.Units[strings.ToLower(name)]; ok && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out, nil
}

// saveProgress saves the position the next incremental run resumes from, right
// after the index it belongs to and under the same lock. Anything that can fail
// comes later, so a run that fails there never has its work counted again. missed
// names what a full read could not read when it was held back for that.
func (x *Indexer) saveProgress(
	req *IndexRequest, scope string, canInc bool, from start, missed []string, src connector.Source,
) error {
	// Git's position is a commit, not a time, so it saves its own.
	if g, isGit := src.(*connector.GitHistory); isGit {
		// Marks that could not be saved are still pending, so the next run reads
		// in full and counts nothing twice.
		if err := x.saveGitMarks(g.Marks(), from.saved, from.incremental, g.Skipped()); err != nil {
			fmt.Fprintf(x.log(), "warning: could not save the git position: %v\n", err)
			return nil
		}
	} else if canInc {
		if err := x.savePositions(req.Source, scope, from.incremental, req.recordsEpisodes(), src); err != nil {
			return err
		}
	}
	if len(missed) == 0 {
		return nil
	}
	return x.holdFull(req.Source, from.saved, missed)
}

// recordsEpisodes reports whether the run records conversations. An archive
// implies it.
func (r *IndexRequest) recordsEpisodes() bool { return r.Episodes || r.Archive }

// sourceOptions turns the flags into the registry's plain source options. The
// credentials are resolved separately, for the chosen source only.
func (r *IndexRequest) sourceOptions(
	x *Indexer, resume map[string]connector.Position, gitStops map[string]string,
) SourceOptions {
	episodes := r.recordsEpisodes()
	return SourceOptions{
		File:                 r.File,
		Stdin:                x.Stdin,
		Log:                  x.log(),
		Resume:               resume,
		SaveCred:             x.SaveCred,
		AllowPrivateChannels: x.Policy.AllowPrivateChannels(),
		Slack: connector.SlackOptions{
			IncludePrivate: r.IncludePrivate, JoinPublic: r.SlackJoin,
			SinceDays: r.SinceDays, MaxMessages: r.MaxMessages,
			Episodes: episodes, MaxEpisodesPerChannel: r.MaxEpisodes,
			Archive: r.Archive, MaxArchiveMessages: r.MaxArchive,
		},
		Teams: connector.TeamsOptions{
			IncludePrivate: r.IncludePrivate, SinceDays: r.SinceDays, MaxMessages: r.MaxMessages,
			Episodes: episodes, MaxEpisodesPerChannel: r.MaxEpisodes,
			Archive: r.Archive, MaxArchiveMessages: r.MaxArchive,
		},
		SlackExport: connector.SlackExportOptions{
			IncludePrivate: r.IncludePrivate, SinceDays: r.SinceDays, MaxMessages: r.MaxMessages,
			Episodes: episodes, MaxEpisodesPerChannel: r.MaxEpisodes,
			Archive: r.Archive, MaxArchiveMessages: r.MaxArchive,
		},
		GitHub: connector.GitHubOptions{
			Repos: r.Repos, Org: r.GitHubOrg, MaxRepos: r.MaxRepos,
			ResolveEmails: r.GitHubEmails, Episodes: episodes,
		},
		JiraURL: r.JiraURL,
		Jira: connector.JiraOptions{
			Projects: r.JiraProjects, JQL: r.JiraJQL, MaxIssues: r.MaxIssues,
			Episodes: episodes, Server: r.JiraServer,
		},
		ConfluenceURL: r.ConfluenceURL,
		Confluence: connector.ConfluenceOptions{
			Spaces: r.ConfluenceSpaces, CQL: r.ConfluenceCQL, MaxPages: r.MaxPages,
			Server: r.ConfluenceServer,
		},
		PagerDuty: connector.PagerDutyOptions{Episodes: episodes},
		Git: connector.GitOptions{
			Paths: r.RepoPaths, SinceDays: r.GitSinceDays, UntilDays: r.GitUntilDays,
			MaxCommits: r.MaxCommits, Workers: r.GitWorkers, StopAt: gitStops,
		},
	}
}

// resolveCreds reads the credentials the source names, and only those, so
// indexing one source never touches another's keychain entry.
func (x *Indexer) resolveCreds(spec SourceSpec) map[string]string {
	creds := make(map[string]string, len(spec.Creds))
	for _, env := range spec.Creds {
		if x.Creds != nil {
			creds[env] = x.Creds(env)
		} else {
			creds[env] = ""
		}
	}
	return creds
}

// Fold folds recs into the on-disk index and reports what changed. It loads
// the previous graph for the diff, builds or merges, auto-joins handle
// identities, canonicalizes, optionally embeds, then saves atomically. The
// index and connect commands share it so ingest lives in one place.
func (x *Indexer) Fold(ctx context.Context, recs []connector.Record, p FoldParams) error {
	_, err := x.fold(ctx, recs, p)
	return err
}

// fold is Fold returning the index it saved.
func (x *Indexer) fold(ctx context.Context, recs []connector.Record, p FoldParams) (*index.Index, error) {
	run := p.run
	if run == nil {
		run = &foldRun{}
	}
	// Taking the lock makes the data directory, which a wipe may have removed.
	if err := call(run.check); err != nil {
		return nil, err
	}
	// The whole load-merge-save is one read-modify-write across four files:
	// the index, its sources sidecar, the positions, and the episodes beside
	// them. Two runs interleaving here, a Sunday 3am scheduled refresh over a
	// manual --merge, would each save over the other's records while both report
	// success, so the same cross-process lock the state file already takes
	// guards it.
	unlock, err := util.LockFile(x.Dir.Index() + util.LockSuffix)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := call(run.check); err != nil {
		return nil, err
	}
	if err := x.Dir.RemoveTemps(); err != nil {
		return nil, err
	}
	existing, err := x.existingIndex(p)
	if err != nil {
		return nil, err
	}

	var prev *model.Graph
	if existing != nil {
		prev = existing.Graph
	}

	// The exclusion list is read under the same lock and key as the index, so
	// a person forget listed is left out before any record of theirs is folded,
	// diffed into the change log, or embedded.
	excluded, err := x.loadExclusions()
	if err != nil {
		return nil, err
	}
	listed := excluded.Matcher()
	// A listed person still in the index, from a purge that stopped after
	// listing them, leaves with this fold, and the change log must not record
	// them leaving by name.
	prev = withoutExcluded(prev, listed)
	// What came back is counted before the exclusion list takes anyone out: a
	// person who asked to be left out is no sign of a truncated read.
	read := countBySource(recs)
	recs, left := index.ExcludeRecords(recs, listed)
	if left.Records > 0 {
		fmt.Fprintf(x.log(), "left out %d records of people on the exclusion list\n", left.Records)
	}

	ix, err := x.foldBase(existing, p)
	if err != nil {
		return nil, err
	}
	if p.Incremental && run.held != nil && !run.held(ix) {
		return nil, errNotHeld
	}
	if err := x.foldRecords(ix, existing, recs, read, p, run); err != nil {
		return nil, err
	}
	x.joinIdentities(ix)
	joined := maps.Clone(ix.Graph.People)
	purged := purgeExcluded(ix, listed)
	if p.Embed {
		if err := x.embed(ctx, ix, p); err != nil {
			return nil, err
		}
	}
	// Read the change log and the conversations before the index is written, so
	// one the codec cannot open, or that is damaged, fails the fold instead of
	// leaving a saved index behind an error.
	history, err := x.loadChanges()
	if err != nil {
		return nil, err
	}
	edited := 0
	if len(purged) > 0 {
		// Whoever a join just tied to a listed person was in the index before
		// under a name nobody listed, so every other store may name them too.
		gone := purgedPeople(purged, joined, prev)
		prev = withoutExcluded(prev, gone.holds)
		history, edited = ForgetChangeLabels(history, gone.logged)
		if err := x.purgeStores(gone); err != nil {
			return nil, err
		}
	}
	changes := index.Diff(prev, ix.Graph)
	// Conversations are kept by their own identifiers, so saving them ahead of
	// the index costs nothing when the index then cannot be saved.
	if err := x.saveEpisodes(ctx, ix, p, listed, purged); err != nil {
		return nil, err
	}
	if err := call(run.opening); err != nil {
		return nil, err
	}
	if err := x.saveIndex(ix); err != nil {
		return nil, err
	}
	if err := call(run.saved); err != nil {
		return nil, err
	}
	// A first build diffs against nothing, so everyone would read as joined.
	// That is no change anyone looks for, so only a fold over an index logs.
	if prev != nil && !changes.Empty() {
		history = append(history, ChangeEntry{At: x.savedAt().UTC(), Changes: changes})
		edited++
	}
	if edited > 0 {
		if err := x.saveChanges(history); err != nil {
			return nil, err
		}
	}
	x.reportFold(ix, changes)
	if p.ChangesFile != "" {
		if err := writeChangesFile(p.ChangesFile, changes); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

// call runs f when there is one.
func call(f func() error) error {
	if f == nil {
		return nil
	}
	return f()
}

// existingIndex loads the index a fold starts from, nil when there is none. A
// missing file is a first run. A run that replaces the index also starts over
// from one that is damaged or was written in another layout, since reading the
// sources again is how it is put right. Any other error, including an encrypted
// index with no key or the wrong one, aborts, so re-indexing never overwrites an
// index it could not read. So does a merge over a damaged index, which would
// lose every other source.
func (x *Indexer) existingIndex(p FoldParams) (*index.Index, error) {
	ix, err := x.loadIndex()
	switch {
	case err == nil:
		return ix, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case !p.Merge && (errors.Is(err, index.ErrDamaged) || errors.Is(err, index.ErrSchema)):
		fmt.Fprintf(x.log(), "the index could not be read, so this run builds a new one: %v\n", err)
		return nil, nil
	}
	return nil, err
}

// countBySource counts records by the source they name.
func countBySource(recs []connector.Record) map[string]int {
	n := make(map[string]int)
	for _, rec := range recs {
		n[rec.Source]++
	}
	return n
}

// foldBase returns the index a fold writes into: the existing one with every
// source's records restored for a merge, or a fresh one, with the half-life
// and alias file applied.
func (x *Indexer) foldBase(existing *index.Index, p FoldParams) (*index.Index, error) {
	ix := index.New(index.WithNow(x.Now))
	if p.Merge && existing != nil {
		// A merge rebuilds from every source, so the records for the sources
		// already indexed must come back from the sidecar first; without them
		// the rebuild would keep only the source being added.
		if err := x.loadSources(existing); err != nil {
			return nil, fmt.Errorf(
				"cannot merge: %w; run a full index once without --merge to rebuild the sources file", err)
		}
		ix = existing
	}
	ix.SetHalfLife(time.Duration(p.HalfLifeDays) * 24 * time.Hour)
	if p.AliasesFile != "" {
		if err := ix.LoadAliases(p.AliasesFile); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

// foldRecords adds recs to ix as an incremental merge, a merge, or a full
// replace, refusing a replace that would shrink or empty a good index. read is
// how many records of each source came back, exclusions included.
func (x *Indexer) foldRecords(
	ix, existing *index.Index, recs []connector.Record, read map[string]int, p FoldParams, run *foldRun,
) error {
	switch {
	case p.Incremental && existing != nil:
		ix.MergeIncremental(recs)
		return nil
	case !p.Merge:
		// A replacing run that read nothing would write an empty index over a
		// good one and report success. The usual cause is a token that expired
		// or lost a scope, which a connector can report as a skip rather than
		// as a failure, so the existing index is kept instead.
		if len(recs) == 0 {
			return fmt.Errorf(
				"%w: the existing index was left alone. Check the messages above: "+
					"the usual cause is a token that expired or lost a scope. "+
					"Use --merge to add to an index without replacing it", ErrNoRecords)
		}
		if existing != nil {
			if err := guardShrink(read, existing.SourceSize, p.AllowShrink); err != nil {
				return err
			}
		}
		ix.Build(recs)
		return nil
	case existing == nil:
		ix.Add(recs)
		return nil
	}
	// A full read merged into an index replaces its own scope and whichever
	// other scopes of its source the rule says it takes the place of.
	own := ownScopes(recs, p)
	dropped, err := supersededScopes(ix, own, p)
	if err != nil {
		return err
	}
	if len(read) == 0 && run.quiet && len(dropped) == 0 {
		if held := heldUnder(ix, p, own); held > 0 {
			fmt.Fprintf(x.log(), "%s: nothing in the window to read, so the index keeps what it had\n", p.Source)
			ix.MergeIncremental(nil)
			return nil
		}
	}
	if !p.AllowShrink {
		if err := guardReplace(x.log(), ix, read, own, dropped, p, run); err != nil {
			return err
		}
	}
	if len(dropped) > 0 {
		ix.DropScopes(p.Source, func(scope string) bool { return dropped[scope] })
	}
	if len(recs) == 0 {
		// Records replace the ones of the scope they carry, so a read that kept
		// none has to drop its own scope itself.
		for _, name := range sharedNames(ix, p) {
			ix.DropScopes(name, func(scope string) bool { return own[scope] || scope == "" && name == p.Source })
		}
	}
	ix.Add(recs)
	return nil
}

// ownScopes returns the scopes a full read replaces by being read again: the
// ones its records carry, and the one the run was asked for.
func ownScopes(recs []connector.Record, p FoldParams) map[string]bool {
	scopes := make(map[string]bool)
	for _, rec := range recs {
		if rec.Source == p.Source {
			scopes[rec.Scope] = true
		}
	}
	if p.Scope != "" || len(scopes) == 0 {
		scopes[p.Scope] = true
	}
	return scopes
}

// sharedNames returns the names ix holds records of p's own scope under. A file
// can name its records after another source, so a scope that says which file
// they came from counts under any name.
func sharedNames(ix *index.Index, p FoldParams) []string {
	if p.Scope == "" {
		return []string{p.Source}
	}
	names := []string{p.Source}
	for _, name := range ix.SourceNames() {
		if name != p.Source && slices.Contains(ix.Scopes(name), p.Scope) {
			names = append(names, name)
		}
	}
	return names
}

// guardReplace refuses a full merged read that would cost the index something.
// A read is measured against what its own scope held, so a person who picks a
// smaller file or a narrower scope gets it, while the same scope coming back
// much smaller is refused. A read of nothing is measured against everything it
// takes the place of: whatever was picked, nothing is no answer. And a scope is
// not dropped for one that could not read a part of it.
func guardReplace(
	log io.Writer, ix *index.Index, read map[string]int, own, dropped map[string]bool, p FoldParams, run *foldRun,
) error {
	if len(read) == 0 {
		scopes := maps.Clone(own)
		maps.Copy(scopes, dropped)
		if held := heldUnder(ix, p, scopes); held > 0 {
			return refuseShrunk(p.Source, 0, held)
		}
		return nil
	}
	had := func(name string) int { return ix.Replaces(name, own) }
	if err := guardShrink(read, had, false); err != nil {
		if !run.complete {
			return err
		}
		fmt.Fprintf(log, "%s: read %d records in full where the index held %d. The older ones were added by earlier "+
			"refreshes and are past what a full read takes\n", p.Source, read[p.Source], had(p.Source))
	}
	if len(dropped) == 0 || run.unread == nil {
		return nil
	}
	names, err := run.unread(dropped)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return refuseUnread(p.Source, names)
	}
	return nil
}

// heldUnder counts the records ix holds under scopes that a read of p would take
// the place of, and those saved before records carried a scope.
func heldUnder(ix *index.Index, p FoldParams, scopes map[string]bool) int {
	held := 0
	for _, name := range sharedNames(ix, p) {
		for _, rec := range ix.SourceRecords(name) {
			if scopes[rec.Scope] || rec.Scope == "" && name == p.Source {
				held++
			}
		}
	}
	return held
}

// purgeExcluded purges every person a join tied to an identifier on the
// exclusion list, whole, and returns the identifiers they were known by, which
// live only in memory for the rest of the fold. A new address that reached the
// index joined to a listed one is caught here, since the ingest filter only
// sees the listed identifiers themselves. The joins run again afterward without
// a report, so the people left are joined as on a build that never read the
// purged person. A nil listed purges nothing.
func purgeExcluded(ix *index.Index, listed func(string) bool) []model.ID {
	_, ids := ix.ForgetMatching(listed)
	if len(ids) == 0 {
		return nil
	}
	ix.AutoJoin()
	ix.Canonicalize()
	out := make([]model.ID, len(ids))
	for i, id := range ids {
		out[i] = model.ID(id)
	}
	return out
}

// purge is who one fold purged on its own, by every form another store may hold
// them in.
type purge struct {
	// ids are every identifier they were known by.
	ids []model.ID
	// labels are the forms a mark or a pin is keyed by.
	labels []string
	// logged are the forms the change log shows.
	logged []string
	// terms are the words a question names them by.
	terms map[string]bool
}

// holds reports whether id is one of the purged identifiers.
func (g purge) holds(id string) bool {
	return id != "" && slices.Contains(g.ids, model.ID(strings.ToLower(strings.TrimSpace(id))))
}

// purgedPeople describes the people ids belonged to, found in joined, everyone in
// the index before the purge, and in prev, the index as it was before the fold.
func purgedPeople(ids []model.ID, joined map[model.ID]*model.Person, prev *model.Graph) purge {
	out := purge{ids: ids, terms: map[string]bool{}}
	describe := func(people map[model.ID]*model.Person) {
		for _, p := range people {
			if !personListed(p, out.holds) {
				continue
			}
			known := append([]model.ID{p.ID}, p.Identities...)
			var names []string
			if text.HoldsName(p.Name, p.Name) {
				names = []string{p.Name}
			}
			labels := personLabels(p, known)
			out.labels = append(out.labels, labels...)
			out.logged = append(out.logged, changeLabels(labels, names, known)...)
			maps.Copy(out.terms, personTerms(p, names, known))
		}
	}
	describe(joined)
	if prev != nil {
		describe(prev.People)
	}
	return out
}

// purgeStores takes the people a fold purged out of everything kept beside the
// index and its conversations, as forget does: the recorded facts, the feedback
// votes, the record tied to the user, the marks, the pins and pages, and the
// kept questions. It runs before the index is saved, so a run cut short finds
// them again.
func (x *Indexer) purgeStores(gone purge) error {
	st, err := x.store()
	if err != nil {
		return err
	}
	if _, err := st.ForgetFacts(gone.ids); err != nil {
		return err
	}
	if _, err := st.ForgetVotes(gone.ids); err != nil {
		return err
	}
	if _, err := st.ForgetSelf(gone.ids); err != nil {
		return err
	}
	if _, err := st.ForgetStale(gone.labels); err != nil {
		return err
	}
	if _, err := st.ForgetSaved(gone.labels, gone.terms); err != nil {
		return err
	}
	_, err = st.ForgetHistory(gone.terms)
	return err
}

// withoutExcluded returns g with every person holding an identifier listed
// claims left out, sharing everything else with g. A nil g or listed returns g.
func withoutExcluded(g *model.Graph, listed func(string) bool) *model.Graph {
	if g == nil || listed == nil {
		return g
	}
	out := *g
	out.People = make(map[model.ID]*model.Person, len(g.People))
	for id, p := range g.People {
		if !personListed(p, listed) {
			out.People[id] = p
		}
	}
	return &out
}

// personListed reports whether listed claims the person's id, email, or any
// joined identity.
func personListed(p *model.Person, listed func(string) bool) bool {
	if listed(string(p.ID)) || listed(p.Email) {
		return true
	}
	return slices.ContainsFunc(p.Identities, func(id model.ID) bool { return listed(string(id)) })
}

// joinIdentities auto-joins handle identities, reports the joins and the
// ambiguous handles, and canonicalizes the graph.
func (x *Indexer) joinIdentities(ix *index.Index) {
	res := ix.AutoJoin()
	if res.Joined > 0 {
		fmt.Fprintf(x.log(), "auto-joined %d handle identities\n", res.Joined)
	}
	if len(res.Ambiguous) > 0 {
		fmt.Fprintf(x.log(),
			"%d handle(s) share a name with more than one person and were left unresolved; add them to the alias file: %s\n",
			len(res.Ambiguous), text.EscapeControls(strings.Join(res.Ambiguous, ", ")))
	}
	ix.Canonicalize()
}

// embed computes vectors for every person and channel through Ollama, behind
// the egress policy guard.
func (x *Indexer) embed(ctx context.Context, ix *index.Index, p FoldParams) error {
	if err := GuardLLMHost(x.Policy, p.OllamaURL); err != nil {
		return err
	}
	total := len(ix.Graph.People) + len(ix.Graph.Channels)
	fmt.Fprintf(x.log(),
		"embedding %d people and %d channels via Ollama...\n",
		len(ix.Graph.People), len(ix.Graph.Channels))
	ix.SetEmbedProgress(util.ProgressWriter(x.log(), "embedded", embedProgressEvery(total)))
	if err := ix.Embed(ctx, NewDocOllama(p.EmbedModel, p.OllamaURL)); err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	return nil
}

// reportFold writes what the saved index holds, warns when it is plaintext,
// and lists the changes since the last run.
func (x *Indexer) reportFold(ix *index.Index, changes index.Changes) {
	out := x.log()
	// Subjects and words are counted apart on purpose. A subject is something
	// the organization has and somebody holds: a label, a component, a
	// directory. A word is something mined from prose so a question phrased in
	// somebody's own vocabulary still matches. On a real issue tracker the mined
	// words outnumber the subjects four hundred to one, and reporting the total
	// as "topics" made the index look like it understood four hundred times
	// more than it does.
	words := 0
	for _, t := range ix.Graph.Topics {
		if !t.Salient() {
			words++
		}
	}
	fmt.Fprintf(out,
		"indexed %d people, %d channels, %d teams, %d subjects and %d words from text into %s\n",
		model.PeopleCount(ix.Graph.People), len(ix.Graph.Channels), len(ix.Graph.Teams),
		resolve.SubjectCount(ix), words, x.Dir.Index())
	if c, _ := x.codec(); c == nil && len(ix.Graph.People) > 0 {
		fmt.Fprintln(out,
			"note: this index holds names, emails, and titles in plaintext, protected only by file "+
				"permissions. Set WHOTOASK_INDEX_KEY or WHOTOASK_INDEX_PASSPHRASE to encrypt it at rest.")
	}
	reportChanges(out, changes)
}

// guardArchive refuses to retain conversation content unless the
// organization's own policy allows it and an encryption key is set. Both
// checks are local: the policy is a file the organization controls, and the
// key never leaves this machine.
func (x *Indexer) guardArchive() error {
	if !x.Policy.AllowArchive() {
		return fmt.Errorf("%w: keeping conversation content is disabled by policy", ErrBadArgs)
	}
	// An archive is the only store that holds readable conversation text, so it
	// must be encrypted at rest. Refuse to write it in plaintext rather than
	// leave full conversations on disk behind a file mode alone.
	codec, err := x.codec()
	if err != nil {
		return err
	}
	if codec == nil {
		return fmt.Errorf(
			"%w: an archive retains the full text of conversations, so it must be encrypted at rest. "+
				"Set WHOTOASK_INDEX_KEY (base64 of 32 random bytes) or WHOTOASK_INDEX_PASSPHRASE and retry, "+
				"or drop --archive to keep only links", ErrBadArgs)
	}
	fmt.Fprintln(x.log(), "archive: keeping the words of each conversation, encrypted at rest")
	return nil
}

// saveEpisodes merges newly observed conversations into the episode store.
// Episodes always merge, even when the index itself is rebuilt: a source stops
// serving old messages long before they stop being worth remembering, so
// dropping them would throw away history whotoask may be the last to hold.
//
// A conversation naming a person on the exclusion list, or one purge named
// after joining, is dropped or edited as forget drops or edits it, and so is a
// stored one that names somebody purge named, when the run observed none too.
func (x *Indexer) saveEpisodes(
	ctx context.Context, ix *index.Index, p FoldParams, listed func(string) bool, purged []model.ID,
) error {
	eps := p.Episodes
	if len(eps) == 0 && len(purged) == 0 {
		return nil
	}
	// Participants arrive as each source names them. Resolving them against
	// the graph is what makes one person's work findable across every tool.
	ix.CanonicalizeEpisodes(eps)
	// Note authors arrive source-native too, and only participants are
	// canonicalized above. Left as they came, a purge matching authors against
	// canonical identifiers misses them, so the two are resolved by the same
	// rule.
	for i := range eps {
		for j, n := range eps[i].Archive {
			if n.Author != "" {
				eps[i].Archive[j].Author = ix.CanonicalID(n.Author)
			}
		}
	}
	store, err := x.loadEpisodes()
	if err != nil {
		return err
	}
	// A conversation can only be embedded while its text is in hand: the store
	// keeps terms, not messages, so an episode indexed without embeddings can
	// never gain them later.
	var embedder *llm.Ollama
	if p.Embed && len(eps) > 0 {
		embedder = NewDocOllama(p.EmbedModel, p.OllamaURL)
		fmt.Fprintf(x.log(), "embedding %d conversations via Ollama...\n", len(eps))
	}
	// Who is excluded is known before anything is embedded, so a conversation
	// about to be dropped or edited never has its words sent for a vector.
	gone := excludedParticipants(eps, listed, purged)
	before := store.Len()
	embedFailed := false
	for _, ep := range eps {
		// Include any retained archive text so semantic recall can match the
		// solution's meaning, not just the problem statement in the body. Keyword
		// postings already index the archive; the vector must too or an
		// archive is searchable by meaning only for the title and opener.
		// It is scrubbed first, as the store scrubs what it keeps: a vector must
		// not be made of a credential, nor one sent to the model that makes it.
		body, _ := text.Scrub(strings.TrimSpace(ep.Body + " " + ep.Text() + " " + ep.ArchiveText()))
		store.Add(ep)
		if embedder == nil || body == "" || embedFailed || names(ep, gone) {
			continue
		}
		vec, err := embedder.Embed(ctx, body)
		if err != nil {
			// A failed embedding must not discard the conversations already
			// fetched, which would waste the whole read. The conversations are
			// kept without vectors, so keyword recall works and a later
			// re-index can add the vectors.
			fmt.Fprintf(x.log(),
				"embedding stopped (%v); keeping conversations without semantic vectors, "+
					"re-index with a working model to add them\n", err)
			embedFailed = true
			continue
		}
		store.SetVector(ep.ID, vec)
	}
	dropped, edited := store.ForgetPerson(gone)
	if len(eps) == 0 && dropped+edited == 0 {
		return nil
	}
	st, err := x.store()
	if err != nil {
		return err
	}
	if err := st.SaveEpisodes(store); err != nil {
		return err
	}
	if len(eps) == 0 {
		return nil
	}
	fmt.Fprintf(x.log(),
		"recorded %d conversations (%d new) into %s\n",
		len(eps), store.Len()-before, x.Dir.Episodes())
	return nil
}

// excludedParticipants returns the people named on eps, as participants,
// askers, or note authors, whom listed claims, together with purged. A nil
// listed and no purged return nothing.
func excludedParticipants(eps []episode.Episode, listed func(string) bool, purged []model.ID) []model.ID {
	ids := slices.Clone(purged)
	if listed == nil {
		return ids
	}
	check := func(id model.ID) {
		if id != "" && listed(string(id)) {
			ids = append(ids, id)
		}
	}
	for _, ep := range eps {
		for _, id := range ep.Participants {
			check(id)
		}
		check(ep.Asked)
		for _, n := range ep.Archive {
			check(n.Author)
		}
	}
	return ids
}

// names reports whether ep names any of ids as a participant, the asker, or a
// note author.
func names(ep episode.Episode, ids []model.ID) bool {
	if len(ids) == 0 {
		return false
	}
	if slices.Contains(ids, ep.Asked) || slices.ContainsFunc(ep.Participants, func(id model.ID) bool {
		return slices.Contains(ids, id)
	}) {
		return true
	}
	return slices.ContainsFunc(ep.Archive, func(n episode.Note) bool { return slices.Contains(ids, n.Author) })
}

// loadExclusions reads the exclusion list, calling Unlock when it is sealed
// under a key the store does not have.
func (x *Indexer) loadExclusions() (*Exclusions, error) {
	st, err := x.store()
	if err != nil {
		return nil, err
	}
	e, err := st.LoadExclusions()
	if !errors.Is(err, vault.ErrEncrypted) || x.Unlock == nil {
		return e, err
	}
	c, err := x.Unlock(IndexPassphrase, func(c vault.Codec) error {
		var lerr error
		e, lerr = st.WithCodec(c).LoadExclusions()
		return lerr
	})
	if err != nil {
		return nil, err
	}
	x.unlocked = c
	return e, nil
}

// codec returns the codec an Unlock produced, else the configured one.
func (x *Indexer) codec() (vault.Codec, error) {
	if x.unlocked != nil {
		return x.unlocked, nil
	}
	if x.Codec == nil {
		return nil, nil
	}
	return x.Codec()
}

// store returns the store over the data directory under the current codec.
func (x *Indexer) store() (*Store, error) {
	c, err := x.codec()
	if err != nil {
		return nil, err
	}
	return NewStore(x.Dir, c).WithNow(x.Now), nil
}

// loadIndex reads the index, calling Unlock when it is sealed under a key the
// store does not have.
func (x *Indexer) loadIndex() (*index.Index, error) {
	st, err := x.store()
	if err != nil {
		return nil, err
	}
	ix, err := st.LoadIndex()
	if !errors.Is(err, vault.ErrEncrypted) || x.Unlock == nil {
		return ix, err
	}
	c, err := x.Unlock(IndexPassphrase, func(c vault.Codec) error {
		var lerr error
		ix, lerr = st.WithCodec(c).LoadIndex()
		return lerr
	})
	if err != nil {
		return nil, err
	}
	x.unlocked = c
	return ix, nil
}

// loadSources reads the sources sidecar into ix with the same key as the
// index.
func (x *Indexer) loadSources(ix *index.Index) error {
	st, err := x.store()
	if err != nil {
		return err
	}
	return st.LoadSources(ix)
}

// saveIndex writes the index under the current codec.
func (x *Indexer) saveIndex(ix *index.Index) error {
	st, err := x.store()
	if err != nil {
		return err
	}
	return st.SaveIndex(ix)
}

// loadChanges reads the change log under the current codec.
func (x *Indexer) loadChanges() ([]ChangeEntry, error) {
	st, err := x.store()
	if err != nil {
		return nil, err
	}
	return st.LoadChanges()
}

// saveChanges writes the change log under the current codec.
func (x *Indexer) saveChanges(entries []ChangeEntry) error {
	st, err := x.store()
	if err != nil {
		return err
	}
	return st.SaveChanges(entries)
}

// loadEpisodes reads the episode store, calling Unlock when it is sealed under
// a key the store does not have.
func (x *Indexer) loadEpisodes() (*episode.Store, error) {
	st, err := x.store()
	if err != nil {
		return nil, err
	}
	store, err := st.LoadEpisodes()
	if !errors.Is(err, vault.ErrEncrypted) || x.Unlock == nil {
		return store, err
	}
	c, err := x.Unlock(EpisodesPassphrase, func(c vault.Codec) error {
		var lerr error
		store, lerr = st.WithCodec(c).LoadEpisodes()
		return lerr
	})
	if err != nil {
		return nil, err
	}
	x.unlocked = c
	return store, nil
}

// indexExists reports whether an on-disk index is already present.
func (x *Indexer) indexExists() bool {
	_, err := os.Stat(x.Dir.Index())
	return err == nil
}

// log returns the progress writer, discarding when none is set.
func (x *Indexer) log() io.Writer {
	if x.Log == nil {
		return io.Discard
	}
	return x.Log
}

// now returns the current time on the indexer's clock.
func (x *Indexer) now() time.Time {
	if x.Now != nil {
		return x.Now()
	}
	return time.Now()
}

// savedAt returns the time a change log entry saved now is stamped with.
func (x *Indexer) savedAt() time.Time {
	if x.SavedAt != nil {
		return x.SavedAt()
	}
	return x.now()
}

// embedProgressEvery picks how often to report embedding progress: about
// twenty updates across the whole run, and at least every entity for a small
// graph, so the line moves without flooding.
func embedProgressEvery(total int) int {
	if total <= 20 {
		return 1
	}
	return total / 20
}

// GuardShrink refuses to replace a source's contribution with a far smaller
// one. A rate limit or a scope a token quietly lost makes a connector keep
// what it managed to read and return no error, so without this a run that saw
// a fraction of a source would shrink the index while reporting success.
func GuardShrink(existing *index.Index, recs []connector.Record, allow bool) error {
	if existing == nil {
		return nil
	}
	return guardShrink(countBySource(recs), existing.SourceSize, allow)
}

// guardShrink is GuardShrink over the count of records read by source, with the
// count a source's read takes the place of supplied by had, so a read of one
// scope is measured against that scope and not against everything the source
// holds.
func guardShrink(read map[string]int, had func(source string) int, allow bool) error {
	if allow {
		return nil
	}
	for name, got := range read {
		if name == "" {
			continue
		}
		if before := had(name); before > 0 && got*2 < before {
			return refuseShrunk(name, got, before)
		}
	}
	return nil
}

// supersededScopes returns the other scopes of the source being read that this
// full read takes the place of, asking the fold's rule about each scope the
// source holds. The read's own scope, and records with no scope, are left to
// the index, which replaces those in any case.
func supersededScopes(ix *index.Index, own map[string]bool, p FoldParams) (map[string]bool, error) {
	if p.Supersede == nil || p.Source == "" {
		return nil, nil
	}
	dropped := make(map[string]bool)
	for _, held := range ix.Scopes(p.Source) {
		if held == "" || own[held] {
			continue
		}
		drop, err := p.Supersede(held)
		if err != nil {
			return nil, err
		}
		if drop {
			dropped[held] = true
		}
	}
	return dropped, nil
}

// supersede returns the rule for which other scopes of a source a full read of
// it replaces. A source that reads a file keeps every file beside the others.
// Git keeps a set of repositories beside the others unless the run reads every
// repository of that set again, and refuses a run that reads only some of
// them. Every other source holds one scope at a time, as does any source under
// a host that keeps one scope per source.
func (x *Indexer) supersede(spec SourceSpec, repoPaths []string) func(held string) (bool, error) {
	switch {
	case x.SingleScope:
		return func(string) (bool, error) { return true, nil }
	case spec.Name == "git":
		return gitSupersede(repoPaths)
	case spec.FileKeyed:
		return func(string) (bool, error) { return false, nil }
	default:
		return func(string) (bool, error) { return true, nil }
	}
}

// gitSupersede returns the git rule for a run over paths. A held set of
// repositories is replaced when the run reads all of it again and kept when the
// run reads none of it. A run that reads only part of it is refused: replacing
// the set would lose the repositories left out, and keeping it would count the
// ones read twice.
func gitSupersede(paths []string) func(held string) (bool, error) {
	return func(held string) (bool, error) {
		heldPaths := strings.Split(strings.TrimPrefix(held, gitScopePrefix), ",")
		var outside []string
		for _, path := range heldPaths {
			if !slices.Contains(paths, path) {
				outside = append(outside, path)
			}
		}
		switch len(outside) {
		case 0:
			return true, nil
		case len(heldPaths):
			return false, nil
		}
		return false, fmt.Errorf(
			"%w: an earlier run read %s together, and this run leaves out %s. "+
				"Read them all in one run again, or run without --merge to start over",
			ErrScopeOverlap, strings.Join(heldPaths, ", "), strings.Join(outside, ", "))
	}
}
